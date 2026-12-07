package app

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"gopensieve/internal/service"
)

// Every web page and action of a foreign workspace answers 404 without
// content, for a signed-in user of another tenant and for an instance
// admin without membership (AC-18, AC-26).
func TestWebIsolation(t *testing.T) {
	h := start(t)
	ctx := context.Background()
	alice, _ := h.app.Svc.CreateAccount(ctx, service.NewAccount{Email: "alice@example.org", Name: "Alice", Password: "correct horse battery"})
	if _, err := h.app.Svc.CreateAccount(ctx, service.NewAccount{Email: "bob@example.org", Name: "Bob", Password: "correct horse battery"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.app.Svc.BootstrapAdmin(ctx, service.NewAccount{Email: "root@example.org", Name: "Root", Password: "correct horse battery"}); err != nil {
		t.Fatal(err)
	}
	ws, _ := h.app.Store.PersonalWorkspace(ctx, h.app.DB.R, alice.ID)
	p := mcpPrincipal(alice.ID, ws.ID)
	idea, err := h.app.Svc.CreateIdea(ctx, p, service.CreateIdeaRequest{WorkspaceID: ws.ID, Title: "Quokkaplan", Summary: "streng geheim"})
	if err != nil {
		t.Fatal(err)
	}
	// Alice requests an export, so a job ID exists.
	job, err := h.app.Svc.RequestExport(ctx, alice.ID, "idea_bundle", ws.ID, idea.IdeaID)
	if err != nil {
		t.Fatal(err)
	}
	h.app.Svc.RunExportsOnce(ctx)

	w := "/w/" + ws.ID
	i := w + "/ideas/" + idea.IdeaID
	gets := []string{w + "/", w + "/ideas", w + "/ideas?q=quokkaplan", w + "/settings", w + "/import", w + "/delete",
		i + "/", i + "/doc/README.md", i + "/raw/README.md", i + "/doc/idea.yaml?source=1", i + "/history", i + "/commits/" + idea.Commit,
		i + "/entries/decisions", i + "/access", "/exports/" + job.ID}
	posts := []string{i + "/export", w + "/export", w + "/delete", w + "/invitations", w + "/members/role", w + "/members/remove",
		w + "/transfer", i + "/access", w + "/invitations/revoke"}

	for _, user := range []string{"bob@example.org", "root@example.org"} {
		h.newBrowser()
		if code, _, _ := h.post("/login", url.Values{"email": {user}, "password": {"correct horse battery"}}); code != 303 {
			t.Fatalf("%s login: %d", user, code)
		}
		if user == "root@example.org" {
			// The admin must set up MFA first (MFA_REQUIRED=none in tests).
			if code, body, _ := h.get("/admin"); code != 200 || strings.Contains(body, "Quokkaplan") {
				t.Errorf("admin page: %d, content visible: %v", code, strings.Contains(body, "Quokkaplan"))
			}
		}
		for _, path := range gets {
			code, body, _ := h.get(path)
			if code != 404 {
				t.Errorf("%s GET %s: %d, want 404", user, path, code)
			}
			if strings.Contains(body, "Quokkaplan") || strings.Contains(body, "streng geheim") {
				t.Errorf("%s GET %s leaks content", user, path)
			}
		}
		csrf := h.csrf("/account")
		for _, path := range posts {
			code, body, hdr := h.post(path, url.Values{"csrf": {csrf}, "format": {"zip"}, "user": {alice.ID}, "role": {"viewer"},
				"email": {"x@example.org"}, "password": {"correct horse battery"}, "confirm": {"yes"}})
			loc := hdr.Get("Location")
			ok := code == 404 || (code == 303 && strings.Contains(loc, "error="))
			if !ok {
				t.Errorf("%s POST %s: %d %s", user, path, code, loc)
			}
			if strings.Contains(body, "Quokkaplan") {
				t.Errorf("%s POST %s leaks content", user, path)
			}
		}
	}
	// Nothing changed for Alice.
	if d, err := h.app.Svc.Idea(ctx, service.Session(alice.ID), ws.ID, idea.IdeaID); err != nil || d.Head != idea.Commit {
		t.Fatalf("alice's idea changed: %v", err)
	}
	if jobs, _ := h.app.Svc.UserExports(ctx, alice.ID); len(jobs) != 1 {
		t.Fatalf("foreign users queued exports for alice: %d", len(jobs))
	}
}
