package app

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"gopensieve/internal/adminsock"
	"gopensieve/internal/service"
)

var exportLinkRe = regexp.MustCompile(`href="/exports/([0-9a-f-]{36})"`)
var ideaLinkRe = regexp.MustCompile(`href="/w/[0-9a-f-]{36}/ideas/([0-9a-f-]{36})/"`)

func (h *harness) upload(path, csrf, name string, content []byte, snapshot bool) (int, string) {
	h.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("csrf", csrf)
	if snapshot {
		_ = mw.WriteField("snapshot", "1")
	}
	fw, _ := mw.CreateFormFile("file", name)
	_, _ = fw.Write(content)
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", h.srv.URL)
	resp, err := h.c.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// Export, download and import through the web interface, and the
// deletion of the own account (docs/en/operations.md, AC-10, AC-24, AC-32).
func TestExportImportAndDeletionThroughWeb(t *testing.T) {
	h := start(t, "DELETION_GRACE_DAYS", "0")
	ctx := context.Background()
	if _, err := h.app.AdminCommand(ctx, adminsock.Request{Command: "admin-create",
		Args: map[string]string{"email": "admin@example.org", "name": "Ada Admin", "password": "correct horse battery"}}); err != nil {
		t.Fatal(err)
	}
	user, err := h.app.Svc.CreateAccount(ctx, service.NewAccount{Email: "bo@example.org", Name: "Bo", Password: "correct horse battery"})
	if err != nil {
		t.Fatal(err)
	}
	ws, _ := h.app.Store.PersonalWorkspace(ctx, h.app.DB.R, user.ID)
	p := mcpPrincipal(user.ID, ws.ID)
	res, err := h.app.Svc.CreateIdea(ctx, p, service.CreateIdeaRequest{WorkspaceID: ws.ID, Title: "Pensieve", Summary: "Export me"})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _ := h.post("/login", url.Values{"email": {"bo@example.org"}, "password": {"correct horse battery"}}); code != 303 {
		t.Fatalf("login: %d", code)
	}
	wsPath := "/w/" + ws.ID
	ideaPath := wsPath + "/ideas/" + res.IdeaID + "/"

	// Export an idea as bundle; the worker runs in the test.
	csrf := h.csrf(ideaPath)
	if code, _, hdr := h.post(ideaPath+"export", url.Values{"csrf": {csrf}, "format": {"bundle"}}); code != 303 ||
		!strings.HasPrefix(hdr.Get("Location"), "/account/exports") {
		t.Fatalf("request export: %d %s", code, hdr.Get("Location"))
	}
	_, body, _ := h.get("/account/exports")
	if !strings.Contains(body, `data-poll`) {
		t.Fatal("pending export list does not poll")
	}
	h.app.Svc.RunExportsOnce(ctx)
	_, body, _ = h.get("/account/exports")
	m := exportLinkRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no download link: %s", body)
	}
	code, bundle, hdr := h.get("/exports/" + m[1])
	if code != 200 || !strings.HasPrefix(bundle, "# v2 git bundle") || !strings.Contains(hdr.Get("Content-Disposition"), ".bundle") {
		t.Fatalf("download: %d %q", code, hdr.Get("Content-Disposition"))
	}

	// Import the bundle again: a new idea with a new ID.
	csrf = h.csrf(wsPath + "/import")
	code, body = h.upload(wsPath+"/import", csrf, "pensieve.bundle", []byte(bundle), false)
	if code != 200 {
		t.Fatalf("import: %d %s", code, body)
	}
	im := ideaLinkRe.FindStringSubmatch(body)
	if im == nil || im[1] == res.IdeaID {
		t.Fatalf("imported idea link: %v", im)
	}
	code, body, _ = h.get(wsPath + "/ideas/" + im[1] + "/history")
	if code != 200 || !strings.Contains(body, ">imported</span>") {
		t.Fatalf("imported idea history: %d, imported commits marked: %v", code, strings.Contains(body, ">imported</span>"))
	}
	if _, body, _ = h.get(ideaPath + "history"); strings.Contains(body, ">imported</span>") {
		t.Fatal("commits written by this instance are marked as imported")
	}
	code, body = h.upload(wsPath+"/import", csrf, "x.txt", []byte("not a bundle"), false)
	if code != 400 || !strings.Contains(body, "unsupported file") {
		t.Fatalf("invalid upload: %d", code)
	}
	if code, _ = h.upload(wsPath+"/import", "wrong", "pensieve.bundle", []byte(bundle), false); code != http.StatusForbidden {
		t.Fatalf("import without CSRF token: %d", code)
	}

	// Another user cannot download the export.
	h.newBrowser()
	if code, _, _ := h.post("/login", url.Values{"email": {"admin@example.org"}, "password": {"correct horse battery"}}); code != 303 {
		t.Fatal("admin login")
	}
	if code, _, _ := h.get("/exports/" + m[1]); code != 404 {
		t.Fatalf("foreign download: %d", code)
	}

	// Delete the account through the web.
	h.newBrowser()
	h.post("/login", url.Values{"email": {"bo@example.org"}, "password": {"correct horse battery"}})
	csrf = h.csrf("/account/delete")
	if code, body, _ := h.post("/account/delete", url.Values{"csrf": {csrf}, "password": {"wrong password!"}, "confirm": {"yes"}}); code != 400 ||
		!strings.Contains(body, "not correct") {
		t.Fatalf("wrong password: %d", code)
	}
	if code, body, _ := h.post("/account/delete", url.Values{"csrf": {csrf}, "password": {"correct horse battery"}, "confirm": {"yes"}}); code != 200 ||
		!strings.Contains(body, "being deleted") {
		t.Fatalf("delete: %d", code)
	}
	if code, _, hdr := h.get("/account"); code != 303 || !strings.HasPrefix(hdr.Get("Location"), "/login") {
		t.Fatalf("session after deletion: %d", code)
	}
	if n, err := h.app.Svc.RunDeletions(ctx); err != nil || n != 2 {
		t.Fatalf("purge: %d %v", n, err)
	}
	if code, _, _ := h.post("/login", url.Values{"email": {"bo@example.org"}, "password": {"correct horse battery"}}); code != 401 {
		t.Fatalf("login after deletion: %d", code)
	}
}
