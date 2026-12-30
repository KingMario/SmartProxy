package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRouteTraceCorrelation(t *testing.T) {
	p, e := hybridFixture()
	start := time.Now()
	rec := newRouteRecorder(start)
	tr := dialTrace{recorder: rec, epoch: e, route: "wifi"}
	k := qualityKey{Target: "site.test:443", Entry: "HTTP", Rule: "Default"}
	dns := newRoutedDNSResolver()
	dns.systemLookup = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.2")}}, nil
	}
	ctx := context.Background()
	ips, err := dns.lookup(tr.dnsContext(ctx, "System"), "site.test", outboundRoute{}, interfaceInfo{})
	if err != nil {
		t.Fatal(err)
	}
	p.quality.record(start, k, tr, nil, context.DeadlineExceeded)
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	more := func(c context.Context) []string {
		next := []string{"192.0.2.1"}
		noteDNS(tr.dnsContext(c, "Interface"), time.Now(), "Interface TCP · 192.0.2.3", next, nil, true)
		return next
	}
	conn, err := tr.racePublic(ctx, k.Target, ips, []moreAddresses{more}, func(_ context.Context, ip string) (net.Conn, error) {
		if ip == "192.0.2.2" {
			return nil, context.DeadlineExceeded
		}
		return publicPeer{a}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tr.final = true
	m := p.quality.record(start, k, tr, conn, nil)
	m.reportTLS(tlsLikely)
	rows := p.quality.reports(time.Now())
	if len(rows) != 1 || rows[0].ID != m.requestID || m.requestID == "" || rows[0].IP != "192.0.2.1" || rows[0].TLS != "Likely established" {
		t.Fatalf("%+v", rows)
	}
	steps := rows[0].Steps
	if len(steps) != 5 || steps[0].Source != "System" || steps[1].Result != "Timeout" || !steps[2].Cached || steps[3].Kind != "Fallback" || steps[4].Result != "OK" {
		t.Fatalf("%+v", steps)
	}
	payload, _ := json.Marshal(traceEvidence(rows, map[string]bool{"site.test": true}, func(string) string { return "R1" }))
	for _, s := range []string{"192.0.2.", rec.id, "wifi"} {
		if strings.Contains(string(payload), s) {
			t.Fatal(string(payload))
		}
	}
	if !strings.Contains(string(payload), "IP2") || len(traceEvidence(rows, nil, nil)) != 0 {
		t.Fatal(string(payload))
	}
	if len(p.quality.reports(time.Now().Add(qualityWindow+time.Second))) != 0 {
		t.Fatal("expired")
	}
}

func TestTraceObservationAndBounds(t *testing.T) {
	p := &ProxyServer{}
	start := time.Now()
	rec := newRouteRecorder(start)
	tr := dialTrace{recorder: rec, final: true, stage: "DNS"}
	k := qualityKey{Target: "site.test:443", Entry: "SOCKS5", Rule: "Captive portal"}
	p.quality.record(start, k, tr, nil, context.DeadlineExceeded)
	if len(p.quality.reports(time.Now())) != 0 {
		t.Fatal("portal trace retained")
	}
	k.Rule = "Default"
	p.quality.record(start, k, tr, nil, context.DeadlineExceeded)
	var wg sync.WaitGroup
	for i := 0; i < stepLimit+2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); rec.tcp(start, "wifi", "192.0.2.1", context.Canceled) }()
		_ = p.quality.reports(time.Now())
	}
	wg.Wait()
	request := func(method string, trusted bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:9000/api/route-traces", nil)
		r.RemoteAddr = "127.0.0.1:55123"
		if trusted {
			r.Header.Set("X-SmartProxy-Observe", "1")
		}
		w := httptest.NewRecorder()
		if method == "DELETE" {
			p.handleQuality(w, r)
		} else {
			p.handleTraces(w, r)
		}
		return w
	}
	if request("GET", false).Code != 403 || request("POST", true).Code != 405 {
		t.Fatal("access")
	}
	w := request("GET", true)
	var rows []routeReport
	if w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &rows) != nil || len(rows) != 1 || !rows[0].Truncated || len(rows[0].Steps) != stepLimit || rows[0].Failure != "DNS timeout" || rows[0].Steps[0].Result != "Canceled" {
		t.Fatal(w.Body)
	}
	if request("DELETE", true).Code != 200 || len(p.quality.reports(time.Now())) != 0 {
		t.Fatal("clear")
	}
}
