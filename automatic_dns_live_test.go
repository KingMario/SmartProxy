package main

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise real HTTP CONNECT, interface DNS and certificate validation on an
// isolated listener. Only the system preflight is fault-injected.
func TestAutomaticDNSLive(t *testing.T) {
	target := os.Getenv("SMARTPROXY_TEST_URL")
	if target == "" {
		t.Skip("set SMARTPROXY_TEST_URL to a public HTTPS URL")
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || net.ParseIP(u.Hostname()) != nil {
		t.Fatal("expected HTTPS hostname")
	}
	for _, mode := range []string{"fixed", "normal", "notfound", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			p := &ProxyServer{zeroConfig: true}
			p.quality.history = newRouteHistory("")
			p.refreshEnvironment()
			e := p.quality.history.epoch()
			if e == nil || e.physical == "" {
				t.Fatal("no physical exit")
			}
			e.portal = nil
			var calls atomic.Int32
			inject := mode == "notfound" || mode == "timeout"
			if inject {
				if len(e.paths.split) == 0 && len(e.paths.hosts) == 0 {
					e.paths.split = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
				}
				p.dnsResolver().systemLookup = func(ctx context.Context, host string) ([]net.IPAddr, error) {
					calls.Add(1)
					if mode == "timeout" {
						<-ctx.Done()
						return nil, ctx.Err()
					}
					return nil, &net.DNSError{Name: host, Err: "no such host", IsNotFound: true}
				}
			}
			proxy, _ := url.Parse(testHTTPProxy(t, p, mode == "fixed"))
			transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
			defer transport.CloseIdleConnections()
			// Subsequent connections can use TLS evidence from earlier attempts.
			// Never retry a request inside the proxy after CONNECT succeeds.
			attempts := 1
			if mode != "fixed" && os.Getenv("SMARTPROXY_TEST_REPEAT") == "1" {
				attempts = 3
			}
			for i := 1; i <= attempts; i++ {
				before := calls.Load()
				start := time.Now()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
				if err != nil {
					t.Fatal(err)
				}
				res, err := (&http.Client{Transport: transport, Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
				for _, row := range p.quality.snapshot(time.Now()) {
					t.Logf("request=%d route=%s source=%s TCP=%d/%d TLS failures=%d DNS=%.0fms", i, row.Route, row.LastSource, row.Success, row.Attempts, row.TLSFailed, row.DNSMs)
				}
				if inject && calls.Load()-before != 1 {
					t.Fatal("expected one failed system lookup per request")
				}
				if err != nil {
					t.Logf("request=%d elapsed=%v error=%v", i, time.Since(start), err)
					if i == attempts {
						t.Fatal(err)
					}
					continue
				}
				res.Body.Close()
				t.Logf("request=%d HTTP=%d TLS=%v preflight faults=%d elapsed=%v", i, res.StatusCode, res.TLS != nil, calls.Load()-before, time.Since(start))
				if res.TLS == nil || res.StatusCode >= 500 {
					t.Fatal("incomplete test")
				}
			}
		})
	}
}
