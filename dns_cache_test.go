package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestDNSCacheControl(t *testing.T) {
	p := &ProxyServer{}
	p.initDNS()
	req := func(method string, trusted bool, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1:9000/api/dns-cache", nil)
		r.RemoteAddr = "127.0.0.1:5555"
		if trusted {
			r.Header.Set("X-SmartProxy-Observe", "1")
		}
		w := httptest.NewRecorder()
		p.handleDNSCache(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code, w.Body)
		}
		return strings.TrimSpace(w.Body.String())
	}
	started, finish := make(chan struct{}), make(chan struct{})
	server := testDNSServer(t, func(q *dnsmessage.Message) *dnsmessage.Message {
		if q.Questions[0].Name.String() == "pending.test." {
			close(started)
			select {
			case <-finish:
			case <-time.After(6 * time.Second):
				t.Error("timed out waiting for clear")
			}
		}
		return testDNSAnswer(q, [4]byte{192, 0, 2, 30}, 60)
	})
	p.dns.newClient = func(string, []string, interfaceInfo) *http.Client { return server.Client() }
	tr := dialTrace{route: "WiFi"}
	lookup := func(host string) error {
		_, err := p.dns.lookup(tr.dnsContext(context.Background(), "Interface"), host, outboundRoute{dns: server.URL + "/private-token"}, interfaceInfo{index: 3, ip: "192.0.2.10"})
		return err
	}
	if err := lookup("one.test"); err != nil {
		t.Fatal(err)
	}
	p.fixedDNS.cache[dnsCacheKey{host: "two.test"}] = dnsCacheEntry{source: "Supplemental DoH · 192.0.2.5", expires: time.Now().Add(time.Minute), ips: []string{"192.0.2.2"}}
	p.fixedDNS.cache[dnsCacheKey{host: "expired.test"}] = dnsCacheEntry{expires: time.Now().Add(-time.Minute)}
	req("GET", false, 403)
	req("DELETE", false, 403)
	req("POST", true, 405)
	body := req("GET", true, 200)
	for _, s := range []string{"one.test", "two.test", "Configured DoH", "Supplemental DoH", "WiFi · 192.0.2.10", "192.0.2.30", "expiresAt"} {
		if !strings.Contains(body, s) {
			t.Fatal(body)
		}
	}
	if strings.Contains(body, "private-token") || strings.Contains(body, "expired.test") {
		t.Fatal(body)
	}
	done := make(chan error, 1)
	go func() { done <- lookup("pending.test") }()
	select {
	case <-started:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		close(finish)
		t.Fatal("pending query timeout")
	}
	result := req("DELETE", true, 200)
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if result != "[]" || req("GET", true, 200) != "[]" || len(p.fixedDNS.cache) != 0 {
		t.Fatal("stale answers survived clear")
	}
	if err := lookup("one.test"); err != nil || !strings.Contains(req("GET", true, 200), "one.test") {
		t.Fatal("new lookup did not populate cache", err)
	}
}
