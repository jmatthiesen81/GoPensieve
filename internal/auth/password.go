// Package auth contains password hashing and, later, sessions and MFA
// (docs/en/security.md).
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters (RFC 9106, second recommended option: 64 MiB, t=3).
// Stored with every hash, so they can be raised later without breaking
// existing passwords; NeedsRehash reports outdated hashes.
type Params struct {
	Memory  uint32 // KiB
	Time    uint32
	Threads uint8
	KeyLen  uint32
	SaltLen int
}

// DefaultParams are used for new hashes.
var DefaultParams = Params{Memory: 64 * 1024, Time: 3, Threads: 2, KeyLen: 32, SaltLen: 16}

// hashSlots bounds the Argon2id computations running at the same time.
// Each needs Params.Memory (64 MiB by default), so parallel sign-in or
// registration requests can never exhaust the memory of the server; further
// requests wait for a free slot.
var hashSlots = make(chan struct{}, 4)

func idKey(pw, salt []byte, p Params) []byte {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey(pw, salt, p.Time, p.Memory, p.Threads, p.KeyLen)
}

// MinPasswordLength for new passwords (docs/en/security.md, NIST SP 800-63B).
const MinPasswordLength = 12

// MaxPasswordLength limits hashing cost of hostile input.
const MaxPasswordLength = 1024

var ErrMismatch = errors.New("password does not match")

// CheckPolicy validates a new password.
func CheckPolicy(pw string) error {
	n := utf8.RuneCountInString(pw)
	if n < MinPasswordLength {
		return fmt.Errorf("the password must have at least %d characters", MinPasswordLength)
	}
	if len(pw) > MaxPasswordLength {
		return fmt.Errorf("the password is too long")
	}
	return nil
}

// Hash returns a PHC string: $argon2id$v=19$m=65536,t=3,p=2$salt$hash
func Hash(pw string, p Params) (string, error) {
	if len(pw) > MaxPasswordLength {
		return "", errors.New("password too long")
	}
	salt := make([]byte, p.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := idKey([]byte(pw), salt, p)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.Memory, p.Time, p.Threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

func decode(encoded string) (Params, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return Params{}, nil, nil, errors.New("unsupported hash format")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return Params{}, nil, nil, errors.New("unsupported argon2 version")
	}
	var p Params
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Time, &p.Threads); err != nil {
		return Params{}, nil, nil, errors.New("malformed argon2 parameters")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return Params{}, nil, nil, err
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return Params{}, nil, nil, err
	}
	p.KeyLen, p.SaltLen = uint32(len(key)), len(salt)
	return p, salt, key, nil
}

// Verify compares pw with an encoded hash in constant time.
func Verify(pw, encoded string) error {
	if len(pw) > MaxPasswordLength {
		return ErrMismatch
	}
	p, salt, key, err := decode(encoded)
	if err != nil {
		return err
	}
	got := idKey([]byte(pw), salt, p)
	if subtle.ConstantTimeCompare(got, key) != 1 {
		return ErrMismatch
	}
	return nil
}

// NeedsRehash reports whether a hash uses weaker parameters than p.
func NeedsRehash(encoded string, p Params) bool {
	q, _, _, err := decode(encoded)
	return err != nil || q.Memory < p.Memory || q.Time < p.Time || q.KeyLen < p.KeyLen
}

// dummyHash is verified against when a user does not exist, so that the
// response time does not reveal which accounts exist (docs/en/security.md).
var dummyHash, _ = Hash("not-a-real-password-just-timing", DefaultParams)

// VerifyDummy spends the same time as Verify.
func VerifyDummy(pw string) { _ = Verify(pw, dummyHash) }
