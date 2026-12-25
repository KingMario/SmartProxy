package main

import (
	"testing"
	"time"
)

func TestAdapterAndTunnelHints(t *testing.T) {
	for _, tc := range []struct {
		name, desc string
		typ        uint32
		want       string
	}{
		{"office", "TAP-Windows Adapter", 6, "VPN / tunnel"},
		{"office", "Sangfor aTrust VNIC", 6, "VPN / tunnel"},
		{"en0", "", 0, "LAN / Wi-Fi"}, {"utun4", "", 0, "VPN / tunnel"},
		{"vEthernet", "Hyper-V", 6, "Virtual"}, {"w", "", 71, "Wi-Fi"},
		{"lan", "", 6, "Ethernet"}, {"x", "", 0, "Other"},
	} {
		if got := classifyAdapter(tc.name, tc.desc, tc.typ); got.Kind != tc.want {
			t.Error(got)
		}
	}
	rows := []observedConnection{
		{App: "aTrustXtunnel.exe", Remote: "192.0.2.1:441", Adapter: "office"},
		{App: "aTrustXtunnel.exe", Remote: "192.0.2.1:441", Adapter: "w"},
		{App: "aTrustXtunnel.exe", Remote: "127.0.0.1:441", Adapter: "office"},
		{App: "ordinary.exe", Remote: "192.0.2.2:441", Adapter: "office"},
		{App: "aTrustXtunnel.exe", Remote: "10.0.0.2:441", Adapter: "office"},
	}
	paths := tunnelPaths(append(rows, rows[0]), []adapterProfile{{"office", "VPN / tunnel"}, {"w", "Wi-Fi"}}, routeTopology{alternative: "office", hosts: map[string]string{"192.0.2.1": "w"}})
	if len(paths) != 2 || !paths[0].Nested || paths[0].Count != 2 || paths[1].Nested {
		t.Fatal(paths)
	}
}

func TestCurrentNetworkAdvice(t *testing.T) {
	now := time.Now().UTC()
	h := newRouteHistory("")
	profiles := []adapterProfile{{"lan", "Ethernet"}, {"wifi", "Wi-Fi"}, {"third", "Wi-Fi"}}
	h.current.Store(&networkEpoch{id: "local", profiles: profiles})
	sample := func(route string, ms int) historyBucket {
		key := qualityKey{Target: "example.test:443", Entry: "HTTP", Rule: "Default", Route: route}
		return historyBucket{historyIndex{historyKey{"local", key}, now.Unix() / 3600}, historyStats{Attempts: 10, Success: 10, SetupTotal: time.Duration(10*ms) * time.Millisecond, LastSeen: now}}
	}
	a, b := sample("lan", 25), sample("wifi", 100)
	h.buckets[a.historyIndex] = a.historyStats
	h.buckets[b.historyIndex] = b.historyStats
	old := sample("wifi", 1)
	old.Environment = "elsewhere"
	h.buckets[old.historyIndex] = old.historyStats
	if h.view(now, "elsewhere").Insights != nil {
		t.Fatal("cross-network advice")
	}
	v := h.view(now, "").Insights
	if v == nil || v.Comparable != 1 || len(v.Advice) != 1 || v.Advice[0].Best.Route != "lan" || v.Advice[0].Reason != "Faster setup" {
		t.Fatal(v)
	}
	if len(h.view(now.Add(25*time.Hour), "").Insights.Advice) != 0 {
		t.Fatal("stale recommendation")
	}
	for _, change := range []func(*historyBucket){
		func(c *historyBucket) { c.Hour -= 25 },
		func(c *historyBucket) { c.Attempts = 4; c.Success = 4 },
		func(c *historyBucket) { c.Route = "offline" },
		func(c *historyBucket) { c.Rule = "Company" },
		func(c *historyBucket) { c.Entry = "Fixed HTTP" },
		func(c *historyBucket) { c.Entry = "SOCKS5" },
		func(c *historyBucket) { c.Target = "example.test:80" },
		func(c *historyBucket) { c.SetupTotal = 300 * time.Millisecond },
	} {
		c := b
		change(&c)
		if len(analyzeRoutes(now, profiles, []historyBucket{a, c}).Advice) > 0 {
			t.Fatal(c)
		}
	}
	third := sample("third", 20)
	third.Success = 19
	third.Attempts = 20
	third.SetupTotal = 380 * time.Millisecond
	if len(analyzeRoutes(now, profiles, []historyBucket{a, b, third}).Advice) > 0 {
		t.Fatal("ignored fast third candidate")
	}
	a.Success = 9
	advice := analyzeRoutes(now, profiles, []historyBucket{a, b}).Advice
	if len(advice) != 1 || advice[0].Best.Route != "wifi" || advice[0].Reason != "Higher success rate" {
		t.Fatal(advice)
	}
	b.Success = 8
	a.Success = 7
	if len(analyzeRoutes(now, profiles, []historyBucket{a, b}).Advice) > 0 {
		t.Fatal("low reliability")
	}
	h.invalidate()
	if h.view(now, "local").Insights != nil {
		t.Fatal("network change")
	}
}
