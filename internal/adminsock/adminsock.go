// Package adminsock lets CLI commands reach the running server through a
// Unix socket in the data directory. A second process cannot open the data
// directory while the server holds the instance lock (docs/en/storage.md), so
// `docker compose exec gopensieve /gopensieve admin create` talks to the
// server instead. The socket is only accessible to the container user.
package adminsock

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"time"
)

// FileName of the socket inside the data directory.
const FileName = "admin.sock"

// Request is one CLI command.
type Request struct {
	Command string            `json:"command"`
	Args    map[string]string `json:"args"`
}

// Response is the outcome of a command.
type Response struct {
	OK     bool   `json:"ok"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Handler executes a command.
type Handler func(ctx context.Context, req Request) (string, error)

// ErrUnavailable means no server is listening.
var ErrUnavailable = errors.New("no running server")

// Serve listens on the socket until ctx ends.
func Serve(ctx context.Context, dataDir string, h Handler, log *slog.Logger) error {
	path := filepath.Join(dataDir, FileName)
	_ = os.Remove(path) // stale socket; the instance lock guarantees we are alone
	old := umask(0o177)
	l, err := net.Listen("unix", path)
	umask(old)
	if err != nil {
		return fmt.Errorf("admin socket: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return err
	}
	go func() {
		<-ctx.Done()
		l.Close()
		os.Remove(path)
	}()
	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go handle(ctx, conn, h, log)
	}
}

func handle(ctx context.Context, conn net.Conn, h Handler, log *slog.Logger) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Hour)) // backups of large instances
	var req Request
	if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&req); err != nil {
		_ = json.NewEncoder(conn).Encode(Response{Error: "malformed request"})
		return
	}
	log.Info("admin command", "command", req.Command)
	out, err := h(ctx, req)
	resp := Response{OK: err == nil, Output: out}
	if err != nil {
		resp.Error = err.Error()
	}
	_ = json.NewEncoder(conn).Encode(resp)
}

// Call sends a command to the running server.
func Call(dataDir string, req Request) (Response, error) {
	conn, err := net.DialTimeout("unix", filepath.Join(dataDir, FileName), 2*time.Second)
	if err != nil {
		return Response{}, ErrUnavailable
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Hour)) // backups of large instances
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Response{}, err
	}
	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return Response{}, err
	}
	return resp, nil
}
