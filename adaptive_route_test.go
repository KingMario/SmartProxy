package main

import (
	"errors"
	"golang.org/x/net/dns/dnsmessage"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAutomaticPolicyBoundaries(t *testing.T) {
	p := &ProxyServer{Config: Config{DefaultIface: "a", CompanyDomains: []string{"corp.test"}, BypassDomains: []string{"skip.test"}, ExtraGFWDomains: []string{"vpn.test"}}}
	if p.selectRoute("public.test").alternative != "" {
		t.Fatal("not opt-in")
	}
	p.Config.AutoAlternative = "b"
	for _, host := range []string{"corp.test", "sub.corp.test", "skip.test", "vpn.test", "192.0.2.10", "localhost", "local.localhost", "intranet", "::1"} {
		if p.selectRoute(host).alternative != "" {
			t.Error(host)
		}
	}
	if p.selectRoute("public.test").alternative != "b" {
		t.Fatal("missing alternative")
	}
}

func TestAutomaticChoiceAndFallback(t *testing.T) {
	p := &ProxyServer{Config: Config{DefaultIface: "a", AutoAlternative: "b", DefaultDNS: "system"}}
	h := newRouteHistory("")
	p.quality.history = h
	e := &networkEpoch{id: "env", profiles: []adapterProfile{{"a", "Wi-Fi"}, {"b", "Ethernet"}}}
	h.current.Store(e)
	const host = "public.test"
	const target = host + ":443"
	route := p.selectRoute(host)
	now := time.Now()
	for _, name := range []string{"a", "b"} {
		elapsed := 100 * time.Millisecond
		if name == "b" {
			elapsed = 20 * time.Millisecond
		}
		for i := 0; i < 5; i++ {
			h.learn(e, qualitySample{key: qualityKey{target, "HTTP", "Default", name}, at: now, elapsed: elapsed})
		}
	}
	run := func(entry, fail string, change bool) string {
		var calls []string
		start := time.Now()
		trace := dialTrace{epoch: h.epoch()}
		_, _, auto := p.adaptiveDial(entry, host, target, route, &trace, &start, func(_, _ string, r outboundRoute, d *dialTrace) (net.Conn, error) {
			calls = append(calls, r.iface)
			if r.dns != "system" {
				t.Fatal("lost DNS policy")
			}
			d.route = r.iface
			if change {
				h.invalidate()
			}
			if fail == r.iface {
				return nil, errors.New("test failure")
			}
			return nil, nil
		})
		if auto != (calls[len(calls)-1] == "b") {
			t.Fatal("wrong decision label")
		}
		return strings.Join(calls, "")
	}
	if got := run("HTTP", "", false); got != "b" {
		t.Fatal(got)
	}
	if got := run("SOCKS5", "a", false); got != "ab" {
		t.Fatal(got)
	}
	if got := run("HTTP", "b", false); got != "ba" {
		t.Fatal(got)
	}
	if got := run("HTTP", "", false); got != "a" {
		t.Fatal(got)
	}
	if got := run("HTTP", "a", true); got != "a" {
		t.Fatal(got)
	}
	if got := run("HTTP", "a", false); got != "a" {
		t.Fatal(got)
	}
}

func TestAutomaticHTTPFallbackForwardsOnce(t *testing.T) {
	var served atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		// Consume the entire POST before closing the connection. An unread
		// body can cause a TCP reset before the client receives the 204.
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || string(body) != "only once" {
			t.Errorf("unexpected request: %s %q (%v)", r.Method, body, err)
		}
		w.WriteHeader(204)
	}))
	defer origin.Close()
	resolver := testDNSServer(t, func(q *dnsmessage.Message) *dnsmessage.Message { return testDNSAnswer(q, [4]byte{127, 0, 0, 1}, 60) })
	loop := loopbackInfo(t)
	p := &ProxyServer{Config: Config{DefaultIface: "missing", AutoAlternative: "backup", DefaultDNS: resolver.URL}}
	p.interfaceCache = newInterfaceCache(func(name string) (int, string, error) {
		if name == "backup" {
			return loop.index, loop.ip, nil
		}
		return 0, "", errors.New("offline")
	})
	p.dnsResolver().newClient = func(_ string, _ []string, info interfaceInfo) *http.Client {
		if info != loop {
			t.Errorf("unexpected DNS binding %v", info)
		}
		return resolver.Client()
	}
	h := newRouteHistory("")
	p.quality.history = h
	h.current.Store(&networkEpoch{id: "test", profiles: []adapterProfile{{"backup", "Ethernet"}}})
	proxy, _ := url.Parse(testHTTPProxy(t, p, false))
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}, Timeout: 4 * time.Second}
	res, err := client.Post(strings.Replace(origin.URL, "127.0.0.1", "service.test", 1), "text/plain", strings.NewReader("only once"))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 204 || served.Load() != 1 {
		t.Fatal(res.StatusCode, served.Load())
	}
	rows := h.view(time.Now(), "").Rows
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	for _, r := range rows {
		if r.Attempts != 1 || (r.Route == "backup") != (r.Success == 1) {
			t.Fatal(r)
		}
	}
}
