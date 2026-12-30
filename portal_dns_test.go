package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPortalDNSRecovery(t *testing.T) {
	p, e := hybridFixture()
	s := &portalState{state: portalOnline, privateNames: e.privateNames}
	e.portal = s
	const host = "news.example.com"
	const gw = "10.77.4.20"
	const pub = "192.0.2.45"
	const internal = "10.55.3.6"
	r := p.dnsResolver()
	answer := []string{gw}
	r.systemLookup = func(context.Context, string) ([]net.IPAddr, error) {
		var a []net.IPAddr
		for _, ip := range answer {
			a = append(a, net.IPAddr{IP: net.ParseIP(ip)})
		}
		return a, nil
	}
	calls := 0
	fresh := []string{pub}
	r.portalLookup = func(ctx context.Context, name, iface string) ([]string, error) {
		calls++
		if iface != e.physical || name != host {
			t.Fatal(name, iface)
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("unbounded check")
		}
		return fresh, nil
	}
	start := time.Now()
	// A private answer can arrive before the portal has been recognized.
	tr := dialTrace{epoch: e}
	if ips, err := r.checkPrivate(t.Context(), host, &tr); err != nil || !slices.Equal(ips, answer) || calls != 0 {
		t.Fatal(ips, err)
	}
	e.rememberPrivate("intranet.example.com", []string{gw, internal})
	if !e.privateNames.known(host, false) {
		t.Fatal("missing initial private classification")
	}
	s.apply(portalResult{state: portalRequired, host: "login.example.com", peer: gw}, start)
	if e.privateNames.known(host, false) || !e.privateNames.known("intranet.example.com", false) {
		t.Fatal("wrong private name invalidation")
	}
	if !e.protects("login.example.com") {
		t.Fatal("lost sign-in route")
	}
	s.apply(portalResult{state: portalOnline}, start)
	p.Config.InterfaceRules = []InterfaceRule{{Domain: host, Interface: "@physical"}}
	route := p.routeWithRules(host, e)
	if !route.autoPhysical || route.iface != e.physical {
		t.Fatal(route)
	}
	tr = dialTrace{epoch: e, route: e.physical, recorder: newRouteRecorder(start)}
	got, err := p.lookupAutomaticDNS(t.Context(), host, interfaceInfo{}, &tr)
	if err != nil || !slices.Equal(got, fresh) || calls != 1 || e.privateNames.known(host, false) {
		t.Fatal(got, err, calls)
	}
	if len(tr.recorder.steps) != 2 || tr.recorder.steps[1].Kind != "Portal DNS" {
		t.Fatal(tr.recorder.steps)
	}
	// A real private answer must still win, without disclosing it to another resolver.
	answer = []string{gw, internal}
	got, err = r.lookupSystem(t.Context(), host, interfaceInfo{}, &tr)
	if err != nil || !slices.Equal(got, []string{internal}) || calls != 1 {
		t.Fatal(got, err)
	}
	answer = []string{gw}
	for _, local := range []string{"printer", "dev.local", "intranet.example.com", gw} {
		got, err = r.lookupSystem(t.Context(), local, interfaceInfo{}, &tr)
		if err != nil || !slices.Equal(got, answer) || calls != 1 {
			t.Fatal(local, got, err)
		}
	}
	fresh = []string{gw}
	got, err = r.lookupSystem(t.Context(), host, interfaceInfo{}, &tr)
	if err != nil || !slices.Equal(got, fresh) {
		t.Fatal("live gateway alias lost", got, err)
	}
	r.portalLookup = func(context.Context, string, string) ([]string, error) { return nil, context.DeadlineExceeded }
	tr = dialTrace{epoch: e}
	if _, err = r.resolveAutomatic(t.Context(), host, &tr, func() ([]string, error) { t.Fatal("unexpected alternate resolver"); return nil, nil }); !errors.Is(err, errPortalDNS) {
		t.Fatal(err)
	}
	s.apply(portalResult{state: portalOnline}, start.Add(time.Minute))
	if _, hit := s.withoutGateways(answer, start.Add(portalTTL)); hit {
		t.Fatal("online checks prolonged stale protection")
	}
	tr = dialTrace{epoch: &networkEpoch{physical: e.physical, portal: &portalState{state: portalOnline}}}
	if got, err = r.lookupSystem(t.Context(), host, interfaceInfo{}, &tr); err != nil || !slices.Equal(got, answer) {
		t.Fatal("cross-network evidence", got, err)
	}
}

func TestPortalDNSPassiveEvidence(t *testing.T) {
	p, e := portalFixture()
	const gateway = "172.23.44.21"
	m := &transferMeter{portal: e.portal, portalPeer: gateway}
	redirect := &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://login.example.com/"}}}
	p.observeHTTPResponse(m, "first.org", redirect)
	if _, hit := e.portal.withoutGateways([]string{gateway}, time.Now()); hit {
		t.Fatal("one redirect is insufficient")
	}
	p.observeHTTPResponse(m, "second.net", redirect)
	if _, hit := e.portal.withoutGateways([]string{gateway}, time.Now()); !hit {
		t.Fatal("did not learn private portal peer")
	}
	r := p.dnsResolver()
	r.systemLookup = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP(gateway)}}, nil
	}
	r.portalLookup = func(context.Context, string, string) ([]string, error) { return []string{"198.51.100.2"}, nil }
	tr := dialTrace{epoch: e}
	got, err := r.lookupSystem(t.Context(), "first.org", interfaceInfo{}, &tr)
	if err != nil || !slices.Equal(got, []string{"198.51.100.2"}) {
		t.Fatal("passive recovery", got, err)
	}
	got, err = r.lookupSystem(t.Context(), "login.example.com", interfaceInfo{}, &tr)
	if err != nil || !slices.Equal(got, []string{gateway}) {
		t.Fatal("portal lost", got, err)
	}
}

// Exercise the production dial paths with only the two resolver responses
// substituted. The destination is a real loopback HTTP listener.
func TestPortalDNSDial(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer origin.Close()
	ip, port, _ := net.SplitHostPort(origin.Listener.Addr().String())
	for _, entry := range []string{"HTTP", "SOCKS5"} {
		t.Run(entry, func(t *testing.T) {
			p, e := hybridFixture()
			const host = "shop.example.org"
			const gw = "192.168.44.7"
			e.portal = &portalState{privateNames: e.privateNames}
			e.portal.apply(portalResult{state: portalRequired, host: gw}, time.Now())
			e.portal.apply(portalResult{state: portalOnline}, time.Now())
			r := p.dnsResolver()
			r.systemLookup = func(context.Context, string) ([]net.IPAddr, error) { return []net.IPAddr{{IP: net.ParseIP(gw)}}, nil }
			r.portalLookup = func(context.Context, string, string) ([]string, error) { return []string{ip}, nil }
			client, peer := net.Pipe()
			defer client.Close()
			defer peer.Close()
			conn, m, err := p.proxyDial(client, entry)(host, net.JoinHostPort(host, port))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if conn.RemoteAddr().String() != origin.Listener.Addr().String() {
				t.Fatal(conn.RemoteAddr())
			}
			conn.SetDeadline(time.Now().Add(3 * time.Second))
			if _, err = io.WriteString(conn, "GET / HTTP/1.0\r\nHost: "+host+"\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(conn)
			if err != nil || !strings.Contains(string(b), "204 No Content") {
				t.Fatal(err, string(b))
			}
			m.publishHTTP()
			reports := p.quality.reports(time.Now())
			if len(reports) != 1 || reports[0].IP != ip || reports[0].Route != "System" {
				t.Fatal(reports)
			}
		})
	}
}
