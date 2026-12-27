package main

import (
	"encoding/base64"
	"testing"
	"time"
)

func TestGFWDomainCoverage(t *testing.T) {
	raw := `[AutoProxy 0.2.9]
||ZONE^
@@||skip.zone^
||skip.zone
||site.test
@@||assets.site.test
@@||app.site.test/path
||other.test/path
||*.images.test
||bad..test
||192.0.2.1
||junk/path
unanchored
`
	for _, input := range []string{raw, base64.StdEncoding.EncodeToString([]byte(raw))} {
		p := &ProxyServer{GFWDomains: parseDomains([]byte(input))}
		for _, host := range []string{"a.zone", "A.b.ZONE.", "site.test", "app.site.test", "other.test", "img.images.test"} {
			if !p.isGFWDomain(host) {
				t.Errorf("missed %s", host)
			}
		}
		for _, host := range []string{"a.notzone", "site.test.fake", "badsite.test", "cdn.skip.zone", "assets.site.test", "x.unanchored", "bad..test", "192.0.2.1", "a.junk"} {
			if p.isGFWDomain(host) {
				t.Errorf("unexpected match %s", host)
			}
		}
		if _, except := listCoverage(p.GFWDomains, "cdn.skip.zone"); !except {
			t.Fatal("missing exception")
		}
	}
	if len(parseDomains([]byte("||site.test\n@@||site.test"))) != 0 {
		t.Fatal("exception-only update")
	}
}

func TestDiagnosticCoverageBothWindows(t *testing.T) {
	now := time.Now().Truncate(time.Hour).Add(time.Minute)
	p := &ProxyServer{zeroConfig: true, GFWDomains: parseDomains([]byte("||zone\n@@||skip.zone"))}
	p.Config.InterfaceRules = []InterfaceRule{{Domain: "manual.test", Interface: "@physical"}}
	h := testHistory(t)
	e := &networkEpoch{id: "aaaaaaaaaaaaaaaa"}
	h.current.Store(e)
	p.quality.history = h
	for _, tc := range []struct{ host, rule, route string }{
		{"a.zone", "GFW", "Tunnel"}, {"skip.zone", "Default", "Wi-Fi"}, {"file.test", "Default", "Wi-Fi"},
		{"sub.manual.test", "Default", "Wi-Fi"}, {"internal.test", "Default", "System"},
		{"fallback.zone", "GFW", "System"}, {"old.test", "GFW", "Tunnel"},
	} {
		s := historySample(now)
		s.meter = &transferMeter{}
		s.key.Target = tc.host + ":443"
		s.key.Rule, s.key.Route = tc.rule, tc.route
		s.environment = e.id
		if tc.host == "file.test" {
			s.failure = "TCP"
		}
		p.quality.samples = append(p.quality.samples, s)
		h.learn(e, s)
	}
	for _, w := range []*diagnosticWindow{nil, {First: now.Unix() / 3600, Last: now.Unix() / 3600}} {
		snap, err := p.diagnosticSnapshot(now, w)
		if err != nil || len(snap.Observations) != 7 || snap.Coverage["skip.zone"] != "exception" || snap.Coverage["file.test"] != "unlisted" || snap.Coverage["a.zone"] != "listed" {
			t.Fatal(err, snap)
		}
		for _, o := range snap.Observations {
			if o.Policy != map[string]string{"a.zone": "vpn", "file.test": "candidate"}[o.Domain] {
				t.Error(o)
			}
		}
	}
}
