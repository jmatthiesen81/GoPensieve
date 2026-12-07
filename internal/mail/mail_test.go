package mail

import (
	"net/mail"
	"strings"
	"testing"
	"time"
)

func TestBuildEncodesAndRejectsInjection(t *testing.T) {
	from, _ := mail.ParseAddress("GoPensieve <noreply@example.org>")
	b, err := Build(from, Message{To: "jo@example.org", Subject: "Bestätige deine Adresse", Text: "Hallo Jö,\nLink: https://x/y"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"Subject: =?utf-8?q?Best=C3=A4tige", "Content-Type: text/plain; charset=utf-8", "Hallo J=C3=B6,\r\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if _, err := Build(from, Message{To: "a@example.org\r\nBcc: evil@example.org", Subject: "x"}, time.Now()); err == nil {
		t.Fatal("header injection in recipient accepted")
	}
	if _, err := Build(from, Message{To: "a@example.org", Subject: "x\r\nBcc: evil@example.org"}, time.Now()); err == nil {
		t.Fatal("header injection in subject accepted")
	}
}

func TestUnconfigured(t *testing.T) {
	s, err := NewSMTP(Config{})
	if err != nil || s.Configured() {
		t.Fatal("empty config must yield an unconfigured sender")
	}
	if err := s.Send(t.Context(), Message{To: "a@example.org"}); err != ErrNotConfigured {
		t.Fatalf("got %v", err)
	}
}
