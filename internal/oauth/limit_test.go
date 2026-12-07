package oauth

import (
	"net"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	l := newLimiter(3, time.Minute)
	now := time.Now()
	for i := 0; i < 3; i++ {
		if ok, _ := l.allow("a", now); !ok {
			t.Fatalf("request %d refused", i)
		}
	}
	if ok, wait := l.allow("a", now); ok || wait <= 0 {
		t.Fatal("fourth request allowed")
	}
	if ok, _ := l.allow("b", now); !ok {
		t.Fatal("other address limited")
	}
	if ok, _ := l.allow("a", now.Add(21*time.Second)); !ok {
		t.Fatal("token not refilled")
	}
}

func TestPublicIPBlocksSpecialRanges(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "10.1.2.3", "100.64.1.1", "0.1.2.3", "198.18.0.1", "240.0.0.1", "169.254.1.1",
		"::1", "fd00::1", "fe80::1", "64:ff9b::a00:1", "2002:a00:1::", "::ffff:10.0.0.1", "2001:db8::1"} {
		if publicIP(net.ParseIP(ip)) {
			t.Errorf("%s treated as public", ip)
		}
	}
	for _, ip := range []string{"93.184.216.34", "2606:4700:4700::1111", "1.1.1.1"} {
		if !publicIP(net.ParseIP(ip)) {
			t.Errorf("%s treated as private", ip)
		}
	}
}
