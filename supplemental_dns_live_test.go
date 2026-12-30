package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// Exercise the physical exit even when a VPN wins the normal hybrid race.
func TestPhysicalDNSLive(t *testing.T) {
	target := os.Getenv("SMARTPROXY_TEST_URL")
	if target == "" {
		t.Skip("set SMARTPROXY_TEST_URL to a public HTTPS URL")
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" || u.User != nil || !publicDNSName(u.Hostname()) {
		t.Fatal("expected public HTTPS hostname")
	}
	p := &ProxyServer{zeroConfig: true}
	p.quality.history = newRouteHistory("")
	p.refreshEnvironment()
	e := p.quality.history.epoch()
	if e == nil || e.physical == "" {
		t.Fatal("no physical exit")
	}
	// As in TestHybridLive, this isolated fixture has no portal worker.
	e.portal = nil
	info, err := p.resolveInterface(e.physical, true)
	if err != nil {
		t.Fatal(err)
	}
	p.Config.InterfaceRules = []InterfaceRule{{Domain: u.Hostname(), Interface: "@physical"}}
	route := p.routeWithRules(u.Hostname(), e)
	if !route.autoPhysical || route.iface != e.physical || route.fallback {
		t.Fatal("expected strict Auto physical")
	}
	// Simulate a system resolver using the same physical DNS even if a
	// connected tunnel normally overrides it. All answers and dials are real.
	p.dnsResolver().systemLookup = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		ips, err := p.lookupFixedDNS(ctx, host, info, Config{})
		t.Logf("physical DNS=%v err=%v", ips, err)
		var out []net.IPAddr
		for _, ip := range ips {
			out = append(out, net.IPAddr{IP: net.ParseIP(ip)})
		}
		return out, err
	}
	transport := &http.Transport{DisableKeepAlives: true, ForceAttemptHTTP2: true, DialContext: func(parent context.Context, network, address string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		tr := &dialTrace{epoch: e}
		c, err := p.dialResolved(ctx, address, route, info, false, tr)
		if c != nil {
			t.Logf("route=%s %s -> %s DNS=%v TCP=%v", tr.route, c.LocalAddr(), c.RemoteAddr(), tr.dns, tr.tcp)
		}
		return c, err
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 25 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || req.URL.Scheme != "https" || req.URL.Host != u.Host {
			return http.ErrUseLastResponse
		}
		t.Logf("redirect %d -> %s", req.Response.StatusCode, req.URL.Path)
		return nil
	}}
	for i := range 2 {
		start := time.Now()
		resp, err := client.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
		resp.Body.Close()
		t.Logf("request=%d HTTP=%d TLS=%v elapsed=%v", i, resp.StatusCode, resp.TLS != nil, time.Since(start))
		if readErr != nil || resp.TLS == nil || resp.StatusCode >= 400 || len(body) == 0 {
			t.Fatalf("unexpected response: status=%d bytes=%d err=%v", resp.StatusCode, len(body), readErr)
		}
		if marker := os.Getenv("SMARTPROXY_TEST_MARKER"); marker != "" && !strings.Contains(strings.ToLower(string(body)), strings.ToLower(marker)) {
			t.Fatal("expected page marker missing")
		}
	}
}
