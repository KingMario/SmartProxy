package main

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Opt-in smoke tests. Use ephemeral ports and an isolated subscription cache.
func TestHybridLive(t *testing.T) {
	target := os.Getenv("SMARTPROXY_TEST_URL")
	if target == "" {
		t.Skip("set SMARTPROXY_TEST_URL to a public HTTPS URL")
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || net.ParseIP(u.Hostname()) != nil {
		t.Fatal("expected HTTPS hostname")
	}
	p := &ProxyServer{zeroConfig: true}
	p.quality.history = newRouteHistory("")
	p.refreshEnvironment()
	e := p.quality.history.epoch()
	if e == nil {
		t.Fatal("network unavailable")
	}
	e.portal = nil
	if err := p.installDomains(parseDomains(bundledList)); err != nil {
		t.Fatal(err)
	}
	r := p.routeWithRules(u.Hostname(), e)
	t.Logf("rule=%s exits=%v", r.rule, r.exits)
	for _, name := range r.exits {
		t.Run("DNS-"+name, func(t *testing.T) {
			info, err := p.resolveInterface(name, true)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			start := time.Now()
			ips, err := p.lookupFixedDNS(ctx, u.Hostname(), info, Config{})
			t.Logf("DNS %v %v %v", ips, time.Since(start), err)
		})
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go p.handleConnection(conn)
		}
	}()
	for _, addr := range []string{testHTTPProxy(t, p, false), "socks5://" + listener.Addr().String()} {
		proxy, _ := url.Parse(addr)
		transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		for i := range 3 {
			start := time.Now()
			resp, err := client.Get(target)
			if err != nil {
				t.Errorf("%s request %d: %v", proxy.Scheme, i, err)
				break
			}
			resp.Body.Close()
			if resp.TLS == nil || resp.StatusCode >= 500 {
				t.Error("unexpected response", resp.StatusCode)
			}
			t.Logf("%s request %d HTTP=%d TLS=%v elapsed=%v", proxy.Scheme, i, resp.StatusCode, resp.TLS != nil, time.Since(start))
		}
	}
	for _, s := range p.quality.snapshot(time.Now()) {
		t.Logf("%s via %s setup DNS=%.1fms successes=%d/%d", s.Entry, s.Route, s.DNSMs, s.Success, s.Attempts)
	}
}
func TestHybridSubscriptionLive(t *testing.T) {
	if os.Getenv("SMARTPROXY_TEST_SUBSCRIPTION") != "1" {
		t.Skip("opt-in official subscription test")
	}
	p := &ProxyServer{zeroConfig: true, Config: Config{GFWIface: "retired-adapter"}}
	p.quality.history = newRouteHistory("")
	p.refreshEnvironment()
	if e := p.quality.history.epoch(); e != nil {
		e.portal = nil
	}
	path := filepath.Join(t.TempDir(), "test.txt")
	if err := p.refreshHybridList(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	t.Log("domains", len(p.GFWDomains))
}
