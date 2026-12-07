package mcpserver_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"gopensieve/internal/service"
)

func (e *env) clientFor(t *testing.T, workspaces ...string) *mcp.ClientSession {
	t.Helper()
	h, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName: "Isolation", RedirectURIs: []string{"http://127.0.0.1:33419/callback"},
			GrantTypes: []string{"authorization_code", "refresh_token"}, TokenEndpointAuthMethod: "none",
		}},
		AuthorizationCodeFetcher: e.browser(t, workspaces...),
		Client:                   e.srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return e.connect(t, h)
}

// toolCalls are calls of every tool against one idea.
func toolCalls(ws, idea, commit string) map[string]map[string]any {
	ref := map[string]any{"workspace_id": ws, "idea_id": idea}
	with := func(extra map[string]any) map[string]any {
		m := map[string]any{}
		for k, v := range ref {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	return map[string]map[string]any{
		"idea_search":      {"workspace_id": ws, "query": "Geheimprojekt"},
		"idea_get":         ref,
		"context_get":      with(map[string]any{"depth": "full"}),
		"document_read":    with(map[string]any{"paths": []string{"README.md"}}),
		"history_list":     ref,
		"diff_get":         with(map[string]any{"to": commit}),
		"idea_create":      {"workspace_id": ws, "title": "Intruder", "summary": "x", "idempotency_key": "k1"},
		"idea_update":      with(map[string]any{"base_commit": commit, "message": "x", "meta": map[string]any{"title": "Hijacked"}}),
		"changeset_apply":  with(map[string]any{"base_commit": commit, "message": "x", "changes": []map[string]any{{"path": "x.md", "operation": "create", "content": "x"}}}),
		"entry_record":     with(map[string]any{"base_commit": commit, "type": "question", "title": "Q", "body": "Why?"}),
		"revision_restore": with(map[string]any{"base_commit": commit, "commit": commit, "message": "x"}),
	}
}

func callCode(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, string) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "PROTOCOL", err.Error()
	}
	b, _ := json.Marshal(res)
	if !res.IsError {
		return "", string(b)
	}
	sc, _ := res.StructuredContent.(map[string]any)
	if e, ok := sc["error"].(map[string]any); ok {
		code, _ := e["code"].(string)
		return code, string(b)
	}
	return "ERROR", string(b)
}

// Every MCP tool respects the grant, the workspace role and tenant
// boundaries end to end over HTTP with real OAuth tokens (AC-08, AC-18, AC-20).
func TestEveryToolRespectsIsolation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, _ := e.svc.Workspaces(ctx, service.Session(e.admin))
	// Content of other tenants: the team (alex is viewer) and the admin's
	// personal workspace (alex has no membership).
	members, _ := e.svc.Members(ctx, service.Session(e.user), e.wsB)
	var samID string
	for _, m := range members {
		if m.Role == "owner" {
			samID = m.User.ID
		}
	}
	sam := service.Principal{UserID: samID, ClientID: "c", Grant: &service.Grant{Workspaces: []string{e.wsB}, Scopes: []string{"ideas:write", "documents:write"}}}
	teamIdea, err := e.svc.CreateIdea(ctx, sam, service.CreateIdeaRequest{WorkspaceID: e.wsB, Title: "Geheimprojekt Team", Summary: "team only"})
	if err != nil {
		t.Fatal(err)
	}
	adm := service.Principal{UserID: e.admin, ClientID: "c", Grant: &service.Grant{Workspaces: []string{owner[0].ID}, Scopes: []string{"ideas:write"}}}
	foreign, err := e.svc.CreateIdea(ctx, adm, service.CreateIdeaRequest{WorkspaceID: owner[0].ID, Title: "Geheimprojekt Admin", Summary: "admin only"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. A client authorized for the personal workspace only.
	cs := e.clientFor(t, e.wsA)
	for _, target := range []struct{ ws, idea, commit string }{
		{e.wsB, teamIdea.IdeaID, teamIdea.Commit}, {owner[0].ID, foreign.IdeaID, foreign.Commit},
	} {
		for name, args := range toolCalls(target.ws, target.idea, target.commit) {
			code, body := callCode(t, cs, name, args)
			if name == "document_read" && code == "" && strings.Contains(body, `"error":"NOT_FOUND"`) {
				code = "NOT_FOUND" // reported per document
			}
			if code != "NOT_FOUND" {
				t.Errorf("grant A, %s on %s: code %q %s", name, target.ws, code, body)
			}
			if strings.Contains(body, "Geheimprojekt") || strings.Contains(body, "only") {
				t.Errorf("grant A, %s leaks content: %s", name, body)
			}
		}
	}

	// 2. A client authorized for the team where alex is viewer: reads work,
	// every write is FORBIDDEN.
	cv := e.clientFor(t, e.wsB)
	for name, args := range toolCalls(e.wsB, teamIdea.IdeaID, teamIdea.Commit) {
		code, body := callCode(t, cv, name, args)
		write := map[string]bool{"idea_create": true, "idea_update": true, "changeset_apply": true, "entry_record": true, "revision_restore": true}[name]
		switch {
		case write && code != "FORBIDDEN":
			t.Errorf("viewer %s: code %q, want FORBIDDEN: %s", name, code, body)
		case !write && code != "":
			t.Errorf("viewer %s: code %q, want success", name, code)
		}
	}
}

// AC-20, docs/en/security.md: after removal and re-invitation, an existing token
// does not reach the workspace again.
func TestGrantLosesWorkspaceOnRemoval(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	cs := e.clientFor(t, e.wsA, e.wsB)
	if got := listWorkspaces(t, cs); len(got) != 2 {
		t.Fatalf("before: %v", got)
	}
	members, _ := e.svc.Members(ctx, service.Session(e.user), e.wsB)
	var owner string
	for _, m := range members {
		if m.Role == "owner" {
			owner = m.User.ID
		}
	}
	if err := e.svc.RemoveMember(ctx, service.Session(owner), e.wsB, e.user); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, service.Session(owner), e.wsB, "alex@example.org", "viewer"); err != nil {
		t.Fatal(err)
	}
	if got := listWorkspaces(t, cs); len(got) != 1 || got[0] != e.wsA {
		t.Fatalf("old token reaches the workspace again: %v", got)
	}
}

// AC-02: a second, independently registered client finds an idea created
// by the first through the full-text search and gets the same context.
func TestSecondClientFindsIdeaAndContext(t *testing.T) {
	e := newEnv(t)
	first := e.clientFor(t, e.wsA)
	second := e.clientFor(t, e.wsA)
	call := func(cs *mcp.ClientSession, name string, args map[string]any) map[string]any {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", name, err, res)
		}
		b, _ := json.Marshal(res.StructuredContent)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return m
	}
	created := call(first, "idea_create", map[string]any{"workspace_id": e.wsA, "title": "Zugriffsverwaltung für Teams",
		"summary": "Rollen und Rechte", "readme": "# Zugriffsverwaltung\n\nRollenmodell mit Ownern und Lesern.\n"})
	id, commit := created["idea_id"].(string), created["commit"].(string)
	found := call(second, "idea_search", map[string]any{"workspace_id": e.wsA, "query": "zugriff rollenmodell"})
	items, _ := found["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["idea_id"] != id {
		t.Fatalf("second client search: %+v", found)
	}
	ctx1 := call(first, "context_get", map[string]any{"workspace_id": e.wsA, "idea_id": id})
	ctx2 := call(second, "context_get", map[string]any{"workspace_id": e.wsA, "idea_id": id})
	if ctx1["commit"] != commit || ctx2["commit"] != commit {
		t.Fatalf("context commits: %v %v, want %s", ctx1["commit"], ctx2["commit"], commit)
	}
	b1, _ := json.Marshal(ctx1)
	b2, _ := json.Marshal(ctx2)
	if string(b1) != string(b2) {
		t.Fatal("the two clients get different context")
	}
}
