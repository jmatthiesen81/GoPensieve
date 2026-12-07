package service

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestLoginThrottlingDoesNotLockOutTheRealUser(t *testing.T) {
	e := newEnv(t)
	e.user("alex@example.org")
	clock := time.Unix(1_900_000_000, 0)
	e.svc.now = func() time.Time { return clock }
	for i := 0; i < pairMaxFailures; i++ {
		if _, _, err := e.svc.Login(ctx, "alex@example.org", "wrong password!!", "198.51.100.1", "ua"); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	// The attacker's address is blocked, even with the right password …
	if _, _, err := e.svc.Login(ctx, "alex@example.org", "correct horse battery", "198.51.100.1", "ua"); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("attacker address not blocked: %v", err)
	}
	// … but the real user signs in from their own address.
	if _, _, err := e.svc.Login(ctx, "alex@example.org", "correct horse battery", "203.0.113.7", "ua"); err != nil {
		t.Fatalf("real user locked out: %v", err)
	}
	// The block survives a restart (stored in the database).
	e.open()
	e.svc.now = func() time.Time { return clock }
	if _, _, err := e.svc.Login(ctx, "alex@example.org", "correct horse battery", "198.51.100.1", "ua"); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("block lost after restart: %v", err)
	}
	clock = clock.Add(throttleWindow + time.Second)
	if _, _, err := e.svc.Login(ctx, "alex@example.org", "correct horse battery", "198.51.100.1", "ua"); err != nil {
		t.Fatalf("block did not expire: %v", err)
	}
}

func TestDistributedAttackSlowsDownInsteadOfLocking(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.svc.CreateAccount(ctx, NewAccount{Email: "root@example.org", Name: "Root", Password: "correct horse battery", Admin: true})
	e.user("alex@example.org")
	clock := time.Unix(1_900_000_000, 0)
	e.svc.now = func() time.Time { return clock }
	for i := 0; i < accountSoftLimit; i++ {
		ip := fmt.Sprintf("198.51.100.%d", i+1)
		e.svc.Login(ctx, "alex@example.org", "wrong password!!", ip, "ua")
	}
	if _, _, err := e.svc.Login(ctx, "alex@example.org", "correct horse battery", "203.0.113.7", "ua"); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("no delay after %d failures from many addresses: %v", accountSoftLimit, err)
	}
	clock = clock.Add(accountDelay(accountSoftLimit) + time.Millisecond)
	if _, _, err := e.svc.Login(ctx, "alex@example.org", "correct horse battery", "203.0.113.7", "ua"); err != nil {
		t.Fatalf("account still blocked after the delay: %v", err)
	}
	o, err := e.svc.AdminOverview(ctx, admin.ID)
	if err != nil || len(o.Suspicious) != 1 || o.Suspicious[0].Account != "alex@example.org" || o.Suspicious[0].IPs != accountSoftLimit {
		t.Fatalf("admin notice: %+v %v", o, err)
	}
	if accountDelay(accountSoftLimit+20) != accountMaxDelay {
		t.Fatal("delay not capped")
	}
}

func TestIPFloodAndBoundedTracker(t *testing.T) {
	e := newEnv(t)
	e.user("alex@example.org")
	for i := 0; i < ipMaxFailures; i++ {
		e.svc.Login(ctx, fmt.Sprintf("guess%d@example.org", i), "wrong password!!", "192.0.2.66", "ua")
	}
	if _, _, err := e.svc.Login(ctx, "alex@example.org", "correct horse battery", "192.0.2.66", "ua"); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("flooding address not blocked: %v", err)
	}
	tr := newIPTracker()
	now := time.Now()
	for i := 0; i < ipTrackerMaxEntries+500; i++ {
		tr.fail(fmt.Sprintf("10.%d.%d.%d", i>>16&255, i>>8&255, i&255), now)
	}
	if n := tr.size(); n > ipTrackerMaxEntries {
		t.Fatalf("tracker grew to %d entries", n)
	}
}

func TestIPKeyGroupsIPv6Networks(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.7":                  "192.0.2.7",
		"::ffff:192.0.2.7":           "192.0.2.7",
		"2001:db8:1:2:aaaa::1":       "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff:ffff::99": "2001:db8:1:2::/64",
		"not-an-ip":                  "not-an-ip",
	} {
		if got := ipKey(in); got != want {
			t.Errorf("ipKey(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestRegistrationLimitPerAddress(t *testing.T) {
	e, _ := withAccounts(t, "public", "admins")
	for i := 0; i < 5; i++ {
		if _, err := e.svc.Register(ctx, RegisterRequest{Email: fmt.Sprintf("u%d@example.org", i), Name: "U", Password: "correct horse battery",
			IP: fmt.Sprintf("2001:db8:1:2::%d", i)}); err != nil {
			t.Fatalf("registration %d: %v", i, err)
		}
	}
	// A sixth one from the same /64 network is refused, another network works.
	if _, err := e.svc.Register(ctx, RegisterRequest{Email: "u6@example.org", Name: "U", Password: "correct horse battery", IP: "2001:db8:1:2::ff"}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("sixth registration: %v", err)
	}
	if _, err := e.svc.Register(ctx, RegisterRequest{Email: "u7@example.org", Name: "U", Password: "correct horse battery", IP: "198.51.100.9"}); err != nil {
		t.Fatalf("other address: %v", err)
	}
}
