package auth

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"
)

// RFC 6238 appendix B test vectors (SHA-1, 8 digits).
func TestTOTPRFCVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for unix, want := range map[int64]string{
		59: "94287082", 1111111109: "07081804", 1111111111: "14050471",
		1234567890: "89005924", 2000000000: "69279037", 20000000000: "65353130",
	} {
		if got := hotp(secret, uint64(unix/30), 8); got != want {
			t.Errorf("T=%d: got %s want %s", unix, got, want)
		}
	}
}

func TestVerifyTOTPWindow(t *testing.T) {
	secret := NewTOTPSecret()
	now := time.Unix(1_800_000_000, 0)
	code := TOTPCode(secret, TOTPStep(now)-1)
	step, ok := VerifyTOTP(secret, code, now)
	if !ok || step != TOTPStep(now)-1 {
		t.Fatal("code of the previous step rejected")
	}
	if _, ok := VerifyTOTP(secret, TOTPCode(secret, TOTPStep(now)-3), now); ok {
		t.Fatal("old code accepted")
	}
	if _, ok := VerifyTOTP(secret, "12345", now); ok {
		t.Fatal("short code accepted")
	}
}

func TestSecretBox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "secret.key")
	k1, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := LoadOrCreateKey(path)
	if err != nil || !bytes.Equal(k1, k2) {
		t.Fatal("key not persisted")
	}
	box, _ := NewSecretBox(k1)
	sealed := box.Seal([]byte("totp-secret"), "user-1")
	if got, err := box.Open(sealed, "user-1"); err != nil || string(got) != "totp-secret" {
		t.Fatal("round trip failed")
	}
	if _, err := box.Open(sealed, "user-2"); err == nil {
		t.Fatal("secret of another user decrypted")
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes := NewRecoveryCodes(10)
	if len(codes) != 10 || len(codes[0]) != 14 || codes[0] == codes[1] {
		t.Fatalf("codes: %v", codes)
	}
	if NormalizeRecoveryCode(" "+stringsUpper(codes[0])+" ") != codes[0] {
		t.Fatal("normalization")
	}
}

func stringsUpper(s string) string { return string(bytes.ToUpper([]byte(s))) }
