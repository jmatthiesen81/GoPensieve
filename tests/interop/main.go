// Command interop runs the real OAuth authorization server and MCP endpoint
// with a fixed test user, to verify interoperability with real MCP clients
// (docs/en/roadmap.md, phase 0). It is not part of the product and not in the image:
// there is no login, everybody using the browser is the test user.
//
//	go run ./tests/interop -addr 127.0.0.1:8090
//	claude mcp add --transport http gp-interop http://127.0.0.1:8090/mcp
//	claude mcp login gp-interop
package main

import (
	"context"
	"flag"
	"fmt"
	"html/template"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"gopensieve/internal/mcpserver"
	"gopensieve/internal/oauth"
	"gopensieve/internal/service"
	"gopensieve/internal/storage/gitrepo"
	"gopensieve/internal/storage/sqlitedb"
	"gopensieve/internal/store"
)

// fixedUser signs everybody in as the interop test user.
type fixedUser struct{ id string }

func (u fixedUser) User(*http.Request) (string, bool)             { return u.id, true }
func (fixedUser) RequireLogin(http.ResponseWriter, *http.Request) {}

var page = template.Must(template.New("c").Parse(`<!doctype html><html><head><meta charset="utf-8"><title>Authorize {{.Client.Name}}</title>
<style>body{font:16px system-ui;background:#041733;color:#e8ebf7;display:grid;place-items:center;min-height:100vh;margin:0}
form{background:#0b1430;padding:2rem;border-radius:16px;width:420px;border-top:4px solid #fc60bc}
button{background:linear-gradient(90deg,#10f3f9,#c9a7f5,#fc60bc);border:0;padding:.7rem 1.4rem;border-radius:10px;font-weight:700;color:#041733}
label{display:block;margin:.3rem 0}</style></head><body>
<form method="post" action="{{.Action}}">
<h1>Authorize {{.Client.Name}}</h1>
<p>Interop harness · test user</p>
<input type="hidden" name="consent_token" value="{{.Token}}">
<h3>Workspaces</h3>
{{range .Workspaces}}<label><input type="checkbox" name="workspace" value="{{.ID}}" checked> {{.Name}} ({{.Role}})</label>{{end}}
<h3>Permissions</h3>
{{range .Scopes}}<label><input type="checkbox" name="scope" value="{{.}}" checked> {{.}}</label>{{end}}
<p><button id="allow" name="decision" value="allow">Allow</button> <button name="decision" value="deny">Deny</button></p>
</form></body></html>`))

type ui struct{}

func (ui) RenderConsent(w http.ResponseWriter, r *http.Request, v oauth.ConsentView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, v)
}
func (ui) RenderError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	http.Error(w, msg, status)
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8090", "listen address")
	data := flag.String("data", filepath.Join(os.TempDir(), "gopensieve-interop"), "data directory")
	flag.Parse()
	base := "http://" + *addr
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx := context.Background()
	db, err := sqlitedb.Open(ctx, filepath.Join(*data, "database.sqlite"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	repos, err := gitrepo.New(filepath.Join(*data, "workspaces"), filepath.Join(*data, "tmp"))
	if err != nil {
		log.Fatal(err)
	}
	st := store.New(db)
	svc := service.New(st, repos, service.Options{WorkspaceCreationEnabled: true, Logger: logger})
	if _, err := svc.Recover(ctx); err != nil {
		log.Fatal(err)
	}
	user, err := st.UserByEmail(ctx, db.R, "interop@example.org")
	if err != nil {
		if user, err = svc.CreateAccount(ctx, service.NewAccount{Email: "interop@example.org", Name: "Interop User", Password: "interop-test-password"}); err != nil {
			log.Fatal(err)
		}
		if _, err := svc.CreateTeamWorkspace(ctx, service.Session(user.ID), "Platform Team"); err != nil {
			log.Fatal(err)
		}
	}
	as, err := oauth.New(oauth.Config{Issuer: base, Resource: base + mcpserver.Path, Logger: logger}, db,
		service.OAuthDirectory{S: svc}, fixedUser{id: user.ID}, ui{})
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	as.Register(mux)
	mcpserver.Register(mux, mcpserver.Options{BaseURL: base, Version: "interop", Verifier: as.Verifier, Scopes: oauth.Scopes, Service: svc, Logger: logger})
	logged := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logger.Info("request", "method", r.Method, "path", r.URL.Path)
		mux.ServeHTTP(w, r)
	})
	fmt.Println("interop harness on", base)
	log.Fatal(http.ListenAndServe(*addr, logged))
}
