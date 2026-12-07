package auth

import (
	"strings"
	"testing"
)

var fast = Params{Memory: 1024, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}

func TestHashAndVerify(t *testing.T) {
	h, err := Hash("correct horse battery staple", fast)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=1024,t=1,p=1$") {
		t.Fatalf("unexpected format %s", h)
	}
	if err := Verify("correct horse battery staple", h); err != nil {
		t.Fatal(err)
	}
	if err := Verify("Correct horse battery staple", h); err != ErrMismatch {
		t.Fatalf("wrong password: %v", err)
	}
	h2, _ := Hash("correct horse battery staple", fast)
	if h == h2 {
		t.Fatal("salt is not random")
	}
	if !NeedsRehash(h, DefaultParams) || NeedsRehash(h, fast) {
		t.Fatal("NeedsRehash wrong")
	}
}

func TestPolicy(t *testing.T) {
	if CheckPolicy("short") == nil || CheckPolicy(strings.Repeat("x", 2000)) == nil {
		t.Fatal("policy too weak")
	}
	if err := CheckPolicy("äöüäöüäöüäöü"); err != nil {
		t.Fatalf("12 umlauts must count as 12 characters: %v", err)
	}
}
