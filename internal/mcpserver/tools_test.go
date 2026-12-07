package mcpserver_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

type result struct {
	isError bool
	code    string
	data    map[string]any
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) result {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	b, _ := json.Marshal(res.StructuredContent)
	r := result{isError: res.IsError, data: map[string]any{}}
	json.Unmarshal(b, &r.data)
	if e, ok := r.data["error"].(map[string]any); ok {
		r.code, _ = e["code"].(string)
	}
	return r
}

func ok(t *testing.T, r result, what string) map[string]any {
	t.Helper()
	if r.isError {
		t.Fatalf("%s failed: %v", what, r.data)
	}
	return r.data
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

func list(m map[string]any, k string) []any { l, _ := m[k].([]any); return l }

func (e *env) client(t *testing.T) *mcp.ClientSession {
	h, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName: "Tools E2E", RedirectURIs: []string{"http://127.0.0.1:33418/callback"},
			GrantTypes: []string{"authorization_code", "refresh_token"}, TokenEndpointAuthMethod: "none",
		}},
		AuthorizationCodeFetcher: e.browser(t, e.wsA), Client: e.srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return e.connect(t, h)
}

// The complete agent workflow through all tools (docs/en/mcp.md, AC-01..AC-03,
// AC-07, AC-14, AC-34, AC-35).
func TestAllToolsEndToEnd(t *testing.T) {
	e := newEnv(t)
	cs := e.client(t)
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != 12 {
		t.Fatalf("expected 12 tools, got %d (%v)", len(tools.Tools), err)
	}
	for _, tl := range tools.Tools {
		if tl.Annotations == nil || (tl.Annotations.DestructiveHint != nil && *tl.Annotations.DestructiveHint) {
			t.Errorf("%s: missing annotations or destructive", tl.Name)
		}
	}
	ws := e.wsA
	if n := len(list(ok(t, call(t, cs, "idea_search", map[string]any{"workspace_id": ws}), "search"), "items")); n != 0 {
		t.Fatalf("empty workspace lists %d ideas", n)
	}
	created := ok(t, call(t, cs, "idea_create", map[string]any{"workspace_id": ws, "title": "SSH Access Gateway",
		"summary": "Central SSH access with short-lived certificates.", "tags": []string{"SSH", "security"}}), "create")
	id, c1 := str(created, "idea_id"), str(created, "commit")
	ref := func(extra map[string]any) map[string]any {
		m := map[string]any{"workspace_id": ws, "idea_id": id}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	c2 := str(ok(t, call(t, cs, "changeset_apply", ref(map[string]any{"base_commit": c1, "message": "Add requirements",
		"changes": []map[string]any{
			{"path": "requirements.md", "operation": "create", "content": "# Requirements\n\n## R-0001 Login\n\nZugriffsverwaltung per SSO.\n\n## R-0002 Audit\n\nEvery session is logged.\n"},
			{"path": "README.md", "operation": "append", "content": "\nSee requirements.md.\n"},
		}})), "changeset"), "commit")
	conflict := call(t, cs, "changeset_apply", ref(map[string]any{"base_commit": c1, "message": "stale",
		"changes": []map[string]any{{"path": "x.md", "operation": "create", "content": "x"}}}))
	if !conflict.isError || conflict.code != "REVISION_CONFLICT" || str(conflict.data["error"].(map[string]any), "head") != c2 {
		t.Fatalf("stale base: %+v", conflict)
	}
	if r := call(t, cs, "idea_search", map[string]any{"workspace_id": ws, "query": "zugriff"}); len(list(r.data, "items")) != 1 {
		t.Fatalf("search for a compound part: %v", r.data)
	}

	// AC-34: no accepted decision without decided_by.
	bad := call(t, cs, "entry_record", ref(map[string]any{"base_commit": c2, "type": "decision", "title": "Use certificates",
		"status": "accepted", "body": "## Context\nKeys do not expire."}))
	if !bad.isError || bad.code != "INVALID_INPUT" || !strings.Contains(str(bad.data["error"].(map[string]any), "message"), "decided_by") {
		t.Fatalf("accepted without decided_by: %+v", bad)
	}
	dec := ok(t, call(t, cs, "entry_record", ref(map[string]any{"base_commit": c2, "type": "decision", "title": "Use SSH certificates",
		"body": "## Context\nKeys do not expire.\n\n## Decision\nIssue certificates with 8 h TTL."})), "propose")
	if str(dec, "entry_id") != "D-0001" || !strings.HasPrefix(str(dec, "path"), "decisions/0001-use-ssh-certificates") {
		t.Fatalf("decision: %v", dec)
	}
	acc := ok(t, call(t, cs, "entry_record", ref(map[string]any{"base_commit": str(dec, "commit"), "type": "decision", "id": "D-0001",
		"status": "accepted", "decided_by": "Alex in chat on 2026-12-06"})), "accept")
	final := call(t, cs, "changeset_apply", ref(map[string]any{"base_commit": str(acc, "commit"), "message": "edit decision",
		"changes": []map[string]any{{"path": str(dec, "path"), "operation": "append", "content": "\nChanged my mind.\n"}}}))
	if !final.isError || final.code != "INVALID_INPUT" {
		t.Fatalf("accepted decision edited: %+v", final)
	}
	q := ok(t, call(t, cs, "entry_record", ref(map[string]any{"base_commit": str(acc, "commit"), "type": "question",
		"title": "Which SSO provider first?", "body": "Keycloak or Entra ID?"})), "question")
	qa := ok(t, call(t, cs, "entry_record", ref(map[string]any{"base_commit": str(q, "commit"), "type": "question", "id": str(q, "entry_id"),
		"status": "answered", "resolution": "Keycloak first."})), "answer")
	q2 := ok(t, call(t, cs, "entry_record", ref(map[string]any{"base_commit": str(qa, "commit"), "type": "question",
		"title": "Retention of recordings?", "body": "Legal requirements differ."})), "question 2")
	prog := ok(t, call(t, cs, "entry_record", ref(map[string]any{"base_commit": str(q2, "commit"), "type": "progress",
		"summary": "CA prototype works", "requirements": []string{"R-0001"},
		"evidence": []map[string]any{{"type": "verified", "ref": "https://ci.example.test/1", "note": "37 tests"}}})), "progress")
	head := str(prog, "commit")

	// AC-35: progressive context loading.
	ov := ok(t, call(t, cs, "context_get", ref(map[string]any{"depth": "overview"})), "overview")
	if str(ov, "commit") != head || ov["truncated"] != true || ov["chars"].(float64) > 8192 || len(list(ov, "next")) == 0 {
		t.Fatalf("overview: %v", ov)
	}
	for _, d := range list(ov, "documents") {
		if d.(map[string]any)["content"] != nil {
			t.Fatal("overview contains document contents")
		}
	}
	std := ok(t, call(t, cs, "context_get", ref(nil)), "standard")
	accepted := list(std, "accepted_decisions")
	if len(accepted) != 1 || !strings.Contains(str(accepted[0].(map[string]any), "body"), "8 h TTL") ||
		len(list(std, "open_questions")) != 1 || std["latest_progress"] == nil {
		t.Fatalf("standard context: %v", std)
	}
	since := ok(t, call(t, cs, "context_get", ref(map[string]any{"since_commit": c1, "depth": "overview"})), "since")
	if len(list(since, "changed_since")) < 3 {
		t.Fatalf("changed_since: %v", since["changed_since"])
	}
	tiny := ok(t, call(t, cs, "context_get", ref(map[string]any{"depth": "full", "max_chars": 300})), "tiny budget")
	if tiny["truncated"] != true || tiny["chars"].(float64) > 300 {
		t.Fatalf("budget not respected: chars %v", tiny["chars"])
	}

	rd := ok(t, call(t, cs, "document_read", ref(map[string]any{"paths": []string{"requirements.md", "missing.md"}, "section": "R-0001 Login"})), "read")
	docs := list(rd, "documents")
	if len(docs) != 2 || !strings.Contains(str(docs[0].(map[string]any), "content"), "SSO") || strings.Contains(str(docs[0].(map[string]any), "content"), "Audit") ||
		str(docs[1].(map[string]any), "error") != "NOT_FOUND" {
		t.Fatalf("document_read: %v", rd)
	}
	hist := ok(t, call(t, cs, "history_list", ref(nil)), "history")
	if len(list(hist, "commits")) != 8 {
		t.Fatalf("history has %d commits", len(list(hist, "commits")))
	}
	if n := len(list(ok(t, call(t, cs, "history_list", ref(map[string]any{"path": "requirements.md"})), "path history"), "commits")); n != 1 {
		t.Fatalf("path history: %d", n)
	}
	diff := ok(t, call(t, cs, "diff_get", ref(map[string]any{"to": c2})), "diff")
	if len(list(diff, "files")) != 2 || !strings.Contains(str(list(diff, "files")[1].(map[string]any), "diff"), "+## R-0001 Login") {
		t.Fatalf("diff: %v", diff)
	}
	rest := ok(t, call(t, cs, "revision_restore", ref(map[string]any{"base_commit": head, "commit": c1, "paths": []string{"README.md"}})), "restore")
	readme := ok(t, call(t, cs, "document_read", ref(map[string]any{"paths": []string{"README.md"}})), "read readme")
	if strings.Contains(str(list(readme, "documents")[0].(map[string]any), "content"), "requirements.md") {
		t.Fatal("restore did not bring back the old README")
	}
	upd := ok(t, call(t, cs, "idea_update", ref(map[string]any{"base_commit": str(rest, "commit"), "meta": map[string]any{"status": "concept", "tags": []string{"ssh", "access"}}})), "update")
	got := ok(t, call(t, cs, "idea_get", ref(nil)), "get")
	if str(got, "status") != "concept" || str(got, "head") != str(upd, "commit") || got["can_write"] != true || len(list(got, "decisions")) != 1 {
		t.Fatalf("idea_get: %v", got)
	}
	// Viewers in the team workspace cannot create ideas; workspaces outside
	// the grant are invisible.
	if r := call(t, cs, "idea_create", map[string]any{"workspace_id": e.wsB, "title": "x", "summary": "y"}); r.code != "NOT_FOUND" {
		t.Fatalf("write to a workspace outside the grant: %+v", r)
	}
}
