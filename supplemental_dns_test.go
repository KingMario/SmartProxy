package main

import (
	"context"
	"net"
	"net/http"
	"slices"
	"testing"
	"time"
)

func TestSupplementalDNSAfterExhaustion(t *testing.T) {
	p, e := hybridFixture()
	info := interfaceInfo{index: 5, ip: "192.168.1.2"}
	primary := []string{"192.0.2.1"}
	route := outboundRoute{rule: "Default", iface: "wifi"}
	tr := &dialTrace{epoch: e, route: "wifi", systemAnswers: primary}
	p.initDNS()
	// Seed the real per-provider caches. Neither an already attempted address
	// nor a protected answer can win the collection window.
	const host = "cdn.example.com"
	for provider, ip := range map[string]string{"8.8.8.8": primary[0], "1.1.1.1": "203.0.113.4", "223.5.5.5": "192.0.2.9"} {
		binding := dnsBinding{endpoint: "https://" + provider + "/dns-query", bootstrap: provider, info: info}
		p.fixedDNS.cache[dnsCacheKey{binding: binding, host: host}] = dnsCacheEntry{ips: []string{ip}, expires: time.Now().Add(time.Minute)}
	}
	p.fixedDNS.newClient = func(string, []string, interfaceInfo) *http.Client {
		t.Error("unexpected uncached resolver")
		return &http.Client{Transport: diagnosisTransport(func(*http.Request) (*http.Response, error) { return nil, context.Canceled })}
	}
	var calls []string
	dial := func(ctx context.Context, ip string) (net.Conn, error) {
		calls = append(calls, ip)
		if ip != "192.0.2.9" {
			return nil, context.DeadlineExceeded
		}
		a, b := net.Pipe()
		b.Close()
		return a, nil
	}
	for _, want := range [][]string{{primary[0], "192.0.2.9"}, {"192.0.2.9"}} {
		calls = nil
		c, err := tr.racePublic(t.Context(), host+":443", primary, p.addressSources(host, route, tr, info, primary), dial)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		if !slices.Equal(calls, want) {
			t.Fatal(calls)
		}
	}
	tr.systemAnswers = []string{"192.0.2.9"}
	sources := p.addressSources(host, route, tr, info, primary)
	sources[0](t.Context())
	if got := sources[1](t.Context()); len(got) != 0 {
		t.Fatal("retried system answer", got)
	}

	// A strict parent rule must prefer a physically resolved answer.
	// An address independently confirmed by physical DoH remains eligible.
	p.Config.InterfaceRules = []InterfaceRule{{Domain: "example.com", Interface: "@physical"}}
	physical := p.routeWithRules(host, e)
	if !physical.autoPhysical || physical.iface != e.physical || physical.fallback || physical.exits != nil || physical.alternative != "" {
		t.Fatal(physical)
	}
	tr.systemAnswers = []string{"192.0.2.8", "192.0.2.9"}
	calls = nil
	c, err := tr.racePublic(t.Context(), host+":80", primary, p.addressSources(host, physical, tr, info, primary), dial)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if !slices.Equal(calls, []string{primary[0], "192.0.2.9"}) {
		t.Fatal("wrong physical candidate order", calls)
	}
	calls = nil
	c, err = tr.racePublic(t.Context(), host+":8443", primary, p.addressSources(host, physical, tr, info, primary), func(ctx context.Context, ip string) (net.Conn, error) {
		calls = append(calls, ip)
		if ip != "192.0.2.8" {
			return nil, context.DeadlineExceeded
		}
		a, b := net.Pipe()
		b.Close()
		return a, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if !slices.Equal(calls, []string{primary[0], "192.0.2.9", "192.0.2.8"}) {
		t.Fatal("system reserve", calls)
	}
	p.Config.InterfaceRules[0].Interface = e.physical
	if p.addressSources(host, p.routeWithRules(host, e), tr, info, primary) != nil {
		t.Fatal("named pin inherited Auto physical policy")
	}
	tr.systemAnswers = []string{"10.0.0.1"}
	sources = p.addressSources(host, physical, tr, info, primary)
	if len(sources[0](t.Context())) != 0 || len(sources[1](t.Context())) != 0 || !e.privateNames.known(host, false) {
		t.Fatal("private answer must suppress public queries")
	}
}

func TestSupplementalDNSGuards(t *testing.T) {
	p, e := hybridFixture()
	info := interfaceInfo{index: 5, ip: "192.168.1.2"}
	route := outboundRoute{rule: "Default", iface: "wifi"}
	ips := []string{"192.0.2.1"}
	tr := &dialTrace{epoch: e, route: "wifi", systemAnswers: ips}
	const host = "cdn.example.com"
	for _, name := range []string{"intranet", "server.local", "corp.internal", "10.0.0.1", "1.in-addr.arpa", "foo..com", "bad name.com"} {
		if publicDNSName(name) {
			t.Error(name)
		}
	}
	for _, answers := range [][]string{nil, {"10.0.0.1"}, {"203.0.113.4"}} {
		if len(p.addressSources(host, route, tr, info, answers)) > 1 {
			t.Error("unconfirmed or protected", answers)
		}
	}
	e.portal = &portalState{state: portalChecking}
	if len(p.addressSources(host, route, tr, info, ips)) != 0 {
		t.Fatal("portal")
	}
	e.portal = nil
	for _, tc := range []string{"cancel", "portal", "private", "system error"} {
		e.portal = nil
		e.privateNames = &privateDNSNames{}
		tr.systemAnswers = ips
		if tc == "system error" {
			tr.systemAnswers = nil
			p.dnsResolver().systemLookup = func(context.Context, string) ([]net.IPAddr, error) { return nil, context.DeadlineExceeded }
		}
		sources := p.addressSources(host, route, tr, info, ips)
		ctx, cancel := context.WithCancel(t.Context())
		sources[0](ctx)
		switch tc {
		case "cancel":
			cancel()
		case "portal":
			e.portal = &portalState{state: portalChecking}
		case "private":
			e.privateNames.known(host, true)
		}
		tr.hasDNS = false
		got := sources[1](ctx)
		cancel()
		if len(got) != 0 || tr.hasDNS {
			t.Fatal(tc, got)
		}
	}
}
