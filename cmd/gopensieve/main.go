// Command gopensieve is the GoPensieve server and administration CLI.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"gopensieve/internal/adminsock"
	"gopensieve/internal/app"
	"gopensieve/internal/config"
	"gopensieve/internal/demo"
	"gopensieve/internal/i18n"
	"gopensieve/internal/web"
)

// version is set at build time via -ldflags "-X main.version=…".
var version = "dev"

const usage = `GoPensieve – MCP-native idea and concept store

Usage:
  gopensieve <command>

Commands:
  run                       Start the server (configuration from environment variables)
  admin create              Create the first administrator (--email, --name; password from prompt or stdin)
  status                    Show the state of the instance
  reindex                   Rebuild the search index from the repositories
  backup <name>             Write a complete backup to <data>/backups/<name>.tar.gz (writes pause briefly)
  restore <file>            Restore a backup (server stopped; file in <data>/backups or absolute path)
  quota <workspace id>      Show the quota of a workspace; set it with --max-ideas N and
                            --max-storage-bytes N (or "default")
  demo                      Start the web interface with built-in sample data (no login, no storage)
  healthcheck               Exit 0 if the local server reports ready (container health check)
  version                   Print the version

Commands other than run, demo, restore and healthcheck talk to the running
server through its admin socket (docker compose exec gopensieve /gopensieve status)
or open the data directory themselves when no server is running. restore needs
the server stopped: docker compose stop gopensieve, then
docker compose run --rm gopensieve restore <file>.
`

func main() {
	cmd := "run"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "run":
		err = run()
	case "demo":
		err = runDemo()
	case "restore":
		err = runRestore(os.Args[2:])
	case "admin", "status", "reindex", "backup", "quota":
		err = runCLI(os.Args[1:])
	case "healthcheck":
		err = healthcheck()
	case "version", "--version", "-v":
		fmt.Println(version)
	case "help", "--help", "-h":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func newLogger(level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
}

func run() error {
	// Database, repositories and sockets contain secrets (password hashes,
	// token hashes): no access for other users on the host.
	syscall.Umask(0o027)
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	log := newLogger(cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	a, err := app.Open(ctx, cfg, version, log)
	if err != nil {
		return err
	}
	defer a.Close()
	a.Background(ctx)
	log.Info("starting", "version", version, "addr", cfg.ListenAddr, "base_url", cfg.BaseURL.String(),
		"registration", cfg.RegistrationMode, "mfa", cfg.MFARequired)
	return serve(ctx, cfg.ListenAddr, a.Handler(), log)
}

// runCLI executes an administrative command through the running server or,
// if none runs, directly on the data directory.
func runCLI(args []string) error {
	req, err := parseCLI(args)
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	resp, err := adminsock.Call(cfg.DataDir, req)
	if errors.Is(err, adminsock.ErrUnavailable) {
		a, err := app.Open(context.Background(), cfg, version, newLogger(slog.LevelWarn))
		if err != nil {
			return err
		}
		defer a.Close()
		out, err := a.AdminCommand(context.Background(), req)
		if err != nil {
			return err
		}
		fmt.Println(out)
		return nil
	}
	if err != nil {
		return err
	}
	if !resp.OK {
		return errors.New(resp.Error)
	}
	fmt.Println(resp.Output)
	return nil
}

func parseCLI(args []string) (adminsock.Request, error) {
	switch args[0] {
	case "status", "reindex":
		return adminsock.Request{Command: args[0]}, nil
	case "backup":
		if len(args) != 2 {
			return adminsock.Request{}, errors.New("usage: gopensieve backup <name>")
		}
		return adminsock.Request{Command: "backup", Args: map[string]string{"target": args[1]}}, nil
	case "quota":
		if len(args) < 2 || strings.HasPrefix(args[1], "-") {
			return adminsock.Request{}, errors.New("usage: gopensieve quota <workspace id> [--max-ideas N|default] [--max-storage-bytes N|default]")
		}
		fs := flag.NewFlagSet("quota", flag.ContinueOnError)
		ideas := fs.String("max-ideas", "", "maximum number of ideas, or default")
		storage := fs.String("max-storage-bytes", "", "maximum storage in bytes, or default")
		if err := fs.Parse(args[2:]); err != nil {
			return adminsock.Request{}, err
		}
		return adminsock.Request{Command: "quota", Args: map[string]string{"workspace": args[1], "max-ideas": *ideas, "max-storage-bytes": *storage}}, nil
	case "admin":
		if len(args) < 2 || args[1] != "create" {
			return adminsock.Request{}, errors.New("usage: gopensieve admin create --email <email> --name <name>")
		}
		fs := flag.NewFlagSet("admin create", flag.ContinueOnError)
		email := fs.String("email", "", "email address")
		name := fs.String("name", "", "display name")
		locale := fs.String("locale", "", "preferred language (en or de)")
		if err := fs.Parse(args[2:]); err != nil {
			return adminsock.Request{}, err
		}
		if *email == "" || *name == "" {
			return adminsock.Request{}, errors.New("--email and --name are required")
		}
		pw, err := readPassword()
		if err != nil {
			return adminsock.Request{}, err
		}
		return adminsock.Request{Command: "admin-create", Args: map[string]string{"email": *email, "name": *name, "password": pw, "locale": *locale}}, nil
	}
	return adminsock.Request{}, fmt.Errorf("unknown command %q", args[0])
}

// runRestore restores a backup while no server runs.
func runRestore(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: gopensieve restore <file>  (a name in <data>/backups or an absolute path)")
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	out, err := app.Restore(context.Background(), cfg, version, args[0], newLogger(slog.LevelWarn))
	if err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

// readPassword prompts twice on a terminal, or reads one line from stdin.
func readPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		fmt.Fprint(os.Stderr, "Password (at least 12 characters): ")
		a, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		fmt.Fprint(os.Stderr, "Repeat password: ")
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if string(a) != string(b) {
			return "", errors.New("the passwords do not match")
		}
		return string(a), nil
	}
	line, err := bufio.NewReader(io.LimitReader(os.Stdin, 4096)).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func runDemo() error {
	addr := envOr("APP_LISTEN_ADDR", "0.0.0.0:8080")
	locale := envOr("APP_DEFAULT_LOCALE", "en")
	if !config.IsSupportedLocale(locale) {
		return fmt.Errorf("APP_DEFAULT_LOCALE: %q is not supported", locale)
	}
	log := newLogger(slog.LevelInfo)
	bundle, err := i18n.Load(i18n.Reference)
	if err != nil {
		return err
	}
	srv, err := web.New(web.Options{
		Source: demo.New(time.Now(), version), Bundle: bundle, DefaultLocale: locale,
		Demo: true, Version: version, Logger: log,
	})
	if err != nil {
		return err
	}
	log.Info("starting demo with sample data", "version", version, "addr", addr)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return serve(ctx, addr, srv, log)
}

func serve(ctx context.Context, addr string, h http.Handler, log *slog.Logger) error {
	hs := &http.Server{
		Addr: addr, Handler: h,
		ReadHeaderTimeout: 10 * time.Second,
		// No Read/WriteTimeout: MCP Streamable HTTP keeps SSE streams open;
		// request bodies are limited in the handlers.
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 64 << 10,
		ErrorLog:       slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	return hs.Shutdown(shutdownCtx)
}

// healthcheck queries /readyz on the local listen address. The runtime image
// has no curl or wget, so the binary checks itself.
func healthcheck() error {
	addr := envOr("APP_LISTEN_ADDR", "0.0.0.0:8080")
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("APP_LISTEN_ADDR: %w", err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/readyz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("not ready: %s %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}
