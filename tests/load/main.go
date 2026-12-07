// Command load measures the capacity of one GoPensieve instance
// (docs/en/quality.md): self-registration, parallel commits of several tenants,
// contended commits on a shared idea, search and web page views. It runs
// the complete application in-process on a temporary data directory, so the
// numbers include Git, SQLite, Argon2id, the index and HTML rendering, but
// not the network or TLS.
//
//	go run ./tests/load -tenants 20 -duration 20s
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"gopensieve/internal/app"
	"gopensieve/internal/config"
	"gopensieve/internal/service"
	"gopensieve/internal/web"
)

type stats struct {
	mu   sync.Mutex
	lat  []time.Duration
	errs map[string]int
}

func newStats() *stats { return &stats{errs: map[string]int{}} }

func (s *stats) add(d time.Duration, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		var rc *service.RevisionConflict
		switch {
		case errors.As(err, &rc):
			s.errs["revision conflict"]++
		default:
			msg := err.Error()
			if i := strings.Index(msg, ":"); i > 0 {
				msg = msg[:i]
			}
			s.errs[msg]++
		}
		return
	}
	s.lat = append(s.lat, d)
}

func (s *stats) report(name string, elapsed time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sort.Slice(s.lat, func(i, j int) bool { return s.lat[i] < s.lat[j] })
	pct := func(p float64) time.Duration {
		if len(s.lat) == 0 {
			return 0
		}
		return s.lat[min(len(s.lat)-1, int(float64(len(s.lat))*p))]
	}
	fmt.Printf("| %-26s | %7d | %8.1f | %8s | %8s | %8s | %s |\n", name, len(s.lat), float64(len(s.lat))/elapsed.Seconds(),
		pct(.50).Round(100*time.Microsecond), pct(.95).Round(100*time.Microsecond), pct(.99).Round(100*time.Microsecond), errText(s.errs))
}

func errText(m map[string]int) string {
	if len(m) == 0 {
		return "–"
	}
	var parts []string
	for k, v := range m {
		parts = append(parts, fmt.Sprintf("%s: %d", k, v))
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

func main() {
	tenants := flag.Int("tenants", 20, "independent users, each with a personal workspace")
	writers := flag.Int("writers", 2, "parallel writers per tenant")
	duration := flag.Duration("duration", 20*time.Second, "duration of each timed phase")
	registrations := flag.Int("registrations", 40, "self-registrations in the registration phase")
	flag.Parse()

	dir, err := os.MkdirTemp("", "gopensieve-load-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	srv := httptest.NewUnstartedServer(nil)
	base := "http://" + srv.Listener.Addr().String()
	for k, v := range map[string]string{
		"DATA_DIR": dir, "APP_BASE_URL": base, "PRIVACY_URL": "http://localhost/privacy", "MFA_REQUIRED": "none",
		"REGISTRATION_MODE": "disabled", "RATE_LIMIT_WRITES_PER_MINUTE": "0", "RATE_LIMIT_REQUESTS_PER_MINUTE": "0",
		"WORKSPACE_DEFAULT_MAX_IDEAS": "100000", "WORKSPACE_DEFAULT_MAX_STORAGE_BYTES": "1073741824", "MIN_FREE_DISK_BYTES": "1",
	} {
		os.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	a, err := app.Open(context.Background(), cfg, "load", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		panic(err)
	}
	defer a.Close()
	srv.Config.Handler = a.Handler()
	srv.Start()
	defer srv.Close()
	ctx := context.Background()
	svc := a.Svc

	fmt.Printf("GoPensieve load test · %d CPUs · GOMAXPROCS %d · %d tenants × %d writers · %s per phase\n\n",
		runtime.NumCPU(), runtime.GOMAXPROCS(0), *tenants, *writers, *duration)
	fmt.Println("| Phase                      | Ops     | Ops/s    | p50      | p95      | p99      | Errors |")
	fmt.Println("| -------------------------- | ------- | -------- | -------- | -------- | -------- | ------ |")

	// 1. Account creation (Argon2id, 64 MiB, at most 4 at a time).
	st := newStats()
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < *registrations; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			t := time.Now()
			_, err := svc.CreateAccount(ctx, service.NewAccount{Email: fmt.Sprintf("reg%d@load.test", i), Name: "Reg", Password: "correct horse battery"})
			st.add(time.Since(t), err)
		}(i)
	}
	wg.Wait()
	st.report("account creation", time.Since(start))

	// Tenants with one idea each; a team workspace shared by all.
	type tenant struct {
		id, ws, idea, head, token string
		p                         service.Principal
		mu                        sync.Mutex
	}
	ts := make([]*tenant, *tenants)
	owner, _ := svc.CreateAccount(ctx, service.NewAccount{Email: "owner@load.test", Name: "Owner", Password: "correct horse battery"})
	team, _ := svc.CreateTeamWorkspace(ctx, service.Session(owner.ID), "Shared")
	for i := range ts {
		u, err := svc.CreateAccount(ctx, service.NewAccount{Email: fmt.Sprintf("t%d@load.test", i), Name: fmt.Sprintf("Tenant %d", i), Password: "correct horse battery"})
		if err != nil {
			panic(err)
		}
		if err := svc.AddMember(ctx, service.Session(owner.ID), team.ID, u.Email, "member"); err != nil {
			panic(err)
		}
		wss, _ := svc.Workspaces(ctx, service.Session(u.ID))
		t := &tenant{id: u.ID, ws: wss[0].ID}
		t.p = service.Principal{UserID: u.ID, ClientID: "load", Grant: &service.Grant{Workspaces: []string{t.ws, team.ID},
			Scopes: []string{"ideas:read", "ideas:write", "documents:read", "documents:write", "history:read"}}}
		res, err := svc.CreateIdea(ctx, t.p, service.CreateIdeaRequest{WorkspaceID: t.ws, Title: fmt.Sprintf("Plan %d", i),
			Summary: "Zugriffsverwaltung und Rollen für Mandant " + fmt.Sprint(i)})
		if err != nil {
			panic(err)
		}
		t.idea, t.head = res.IdeaID, res.Commit
		var notes []service.FileChange
		for n := 0; n < 20; n++ {
			notes = append(notes, service.FileChange{Path: fmt.Sprintf("notes/%d.md", n), Operation: "create", Content: "# Notiz\n"})
		}
		r2, err := svc.ApplyChangeset(ctx, t.p, service.ChangesetRequest{WorkspaceID: t.ws, IdeaID: t.idea, BaseCommit: t.head,
			Message: "Notes", Changes: notes})
		if err != nil {
			panic(err)
		}
		t.head = r2.Commit
		if t.token, _, err = svc.Login(ctx, u.Email, "correct horse battery", "127.0.0.1", "load"); err != nil {
			panic(err)
		}
		ts[i] = t
	}
	shared, _ := svc.CreateIdea(ctx, ts[0].p, service.CreateIdeaRequest{WorkspaceID: team.ID, Title: "Shared roadmap", Summary: "contended"})
	var sharedMu sync.Mutex
	r3, err := svc.ApplyChangeset(ctx, ts[0].p, service.ChangesetRequest{WorkspaceID: team.ID, IdeaID: shared.IdeaID, BaseCommit: shared.Commit,
		Message: "Roadmap", Changes: []service.FileChange{{Path: "roadmap.md", Operation: "create", Content: "# Roadmap\n"}}})
	if err != nil {
		panic(err)
	}
	sharedHead := r3.Commit

	timed := func(name string, workers int, op func(w int) error) {
		st := newStats()
		stop := time.Now().Add(*duration)
		start := time.Now()
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				for time.Now().Before(stop) {
					t := time.Now()
					err := op(w)
					st.add(time.Since(t), err)
				}
			}(w)
		}
		wg.Wait()
		st.report(name, time.Since(start))
	}

	// 2. Commits: every tenant writes to its own idea (no conflicts).
	timed("commits, own ideas", *tenants**writers, func(w int) error {
		t := ts[w%len(ts)]
		t.mu.Lock()
		defer t.mu.Unlock()
		res, err := svc.ApplyChangeset(ctx, t.p, service.ChangesetRequest{WorkspaceID: t.ws, IdeaID: t.idea, BaseCommit: t.head,
			Message: "Add notes", Changes: []service.FileChange{{Path: fmt.Sprintf("notes/%d.md", rand.IntN(20)), Operation: "update",
				Content: fmt.Sprintf("# Notiz %d\n\nZugriffsverwaltung, Rollen und Rechte. %d\n", w, rand.Int())}}})
		if err == nil {
			t.head = res.Commit
		}
		return err
	})

	// 3. Contended commits on one shared idea: optimistic concurrency.
	timed("commits, one shared idea", *tenants, func(w int) error {
		sharedMu.Lock()
		base := sharedHead
		sharedMu.Unlock()
		res, err := svc.ApplyChangeset(ctx, ts[w%len(ts)].p, service.ChangesetRequest{WorkspaceID: team.ID, IdeaID: shared.IdeaID,
			BaseCommit: base, Message: "Update roadmap", Changes: []service.FileChange{{Path: "roadmap.md", Operation: "update",
				Content: fmt.Sprintf("# Roadmap\n\nStand %d\n", rand.Int())}}})
		if err == nil {
			sharedMu.Lock()
			sharedHead = res.Commit
			sharedMu.Unlock()
		}
		return err
	})

	// 4. Search (word and part-of-word) across tenants.
	queries := []string{"zugriff", "rollen", "verwaltung", "notiz", "mandant", "rechte -rollen"}
	timed("search", *tenants*2, func(w int) error {
		t := ts[w%len(ts)]
		res, err := svc.ListIdeas(ctx, service.Session(t.id), t.ws, service.ListQuery{Text: queries[rand.IntN(len(queries))], Limit: 20})
		if err == nil && res.Total > 1 {
			return errors.New("isolation: foreign ideas in results")
		}
		return err
	})

	// 5. Web page views over HTTP (session, policy, Git, rendering).
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	timed("web pages", *tenants*2, func(w int) error {
		t := ts[w%len(ts)]
		paths := []string{"/w/" + t.ws + "/", "/w/" + t.ws + "/ideas", "/w/" + t.ws + "/ideas/" + t.idea + "/",
			"/w/" + t.ws + "/ideas/" + t.idea + "/history", "/w/" + t.ws + "/ideas/" + t.idea + "/doc/README.md"}
		req, _ := http.NewRequest(http.MethodGet, srv.URL+paths[rand.IntN(len(paths))], nil)
		req.AddCookie(&http.Cookie{Name: web.SessionCookie, Value: t.token})
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("status %d", resp.StatusCode)
		}
		return nil
	})

	var size int64
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			size += info.Size()
		}
		return nil
	})
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Printf("\nData directory: %.1f MiB · heap in use: %.1f MiB · peak system memory of the process: %.1f MiB\n",
		float64(size)/(1<<20), float64(ms.HeapInuse)/(1<<20), float64(ms.Sys)/(1<<20))
}
