package egress

import (
	"context"
	"net/http"
	"net/netip"
	"testing"
)

func TestGuardHardeningIPv6AllowlistAndTwoHopRedirectStrip(t *testing.T) {
	t.Parallel()

	// 1. IPv6 NAT64 / translation / tunnel / site-local / zone bypasses must all be rejected.
	blockedIPv6 := []string{
		"64:ff9b::169.254.169.254",
		"64:ff9b::10.0.0.1",
		"64:ff9b:1::127.0.0.1",
		"::ffff:0:127.0.0.1",
		"::127.0.0.1",
		"2002:7f00:1::",
		"2001::1",
		"2001:2::1",
		"2001:10::1",
		"2001:20::1",
		"fec0::1",
		"100::1",
		"2001:4860:4860::8888%lo0",
	}
	for _, s := range blockedIPv6 {
		addr := netip.MustParseAddr(s)
		if IsPublic(addr) {
			t.Errorf("IsPublic(%q) = true, want false", s)
		}
	}
	// Genuine global unicast IPv6 remains allowed.
	if !IsPublic(netip.MustParseAddr("2606:4700:4700::1111")) {
		t.Fatalf("expected 2606:4700:4700::1111 public")
	}

	// 2. Allowlist "." must be rejected by New.
	if _, err := New(Options{Allowed: []string{"."}}); err == nil {
		t.Fatalf("expected error for degenerate allowlist entry '.'")
	}
	if _, err := New(Options{Allowed: []string{".."}}); err == nil {
		t.Fatalf("expected error for degenerate allowlist entry '..'")
	}

	// 3. 2-hop redirect from https://example.com -> http://example.com/1 -> http://example.com/2
	// MUST strip Authorization/Cookie on hop 2 as well (comparing against via[0]).
	g := MustNew(Options{
		Resolver: stubResolver{ips: []netip.Addr{netip.MustParseAddr("93.184.216.34")}},
	})
	via0, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.com/", nil)
	via1, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://example.com/step1", nil)
	hop2, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://example.com/step2", nil)
	hop2.Header.Set("Authorization", "Bearer top-secret")
	hop2.Header.Set("Cookie", "sid=secret")
	hop2.Header.Set("Proxy-Authorization", "Basic abc")

	if err := g.CheckRedirect(hop2, []*http.Request{via0, via1}); err != nil {
		t.Fatalf("CheckRedirect hop2 err = %v", err)
	}
	for _, hdr := range []string{"Authorization", "Cookie", "Proxy-Authorization"} {
		if v := hop2.Header.Get(hdr); v != "" {
			t.Fatalf("2-hop downgrade leaked %s=%q", hdr, v)
		}
	}
}

type stubResolver struct{ ips []netip.Addr }

func (s stubResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return s.ips, nil
}
