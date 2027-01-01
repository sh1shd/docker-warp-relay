package session

import (
	"net/netip"
	"testing"
)

func TestNormalizeAddrPort(t *testing.T) {
	v4 := netip.MustParseAddrPort("192.0.2.1:4500")
	v4in6 := netip.MustParseAddrPort("[::ffff:192.0.2.1]:4500")
	v6 := netip.MustParseAddrPort("[2001:db8::1]:4500")

	if got := NormalizeAddrPort(v4in6); got != v4 {
		t.Fatalf("NormalizeAddrPort(%v) = %v, want %v", v4in6, got, v4)
	}
	if got := NormalizeAddrPort(v4); got != v4 {
		t.Fatalf("NormalizeAddrPort(%v) = %v, want %v", v4, got, v4)
	}
	if got := NormalizeAddrPort(v6); got != v6 {
		t.Fatalf("NormalizeAddrPort(%v) = %v, want %v", v6, got, v6)
	}
}
