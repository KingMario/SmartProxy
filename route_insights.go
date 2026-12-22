package main

import (
	"net/netip"
	"sort"
	"strings"
	"time"
)

type adapterProfile struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// Labels are hints for the console only. A TAP device may report Ethernet.
func classifyAdapter(name, description string, ifType uint32) adapterProfile {
	n := strings.ToLower(name)
	text := n + " " + strings.ToLower(description)
	has := func(tokens ...string) bool {
		for _, t := range tokens {
			if strings.Contains(text, t) {
				return true
			}
		}
		return false
	}
	kind := "Other"
	switch {
	case has("atrust", "anyconnect", "globalprotect", "forticlient", "pulse secure", "zscaler"):
		kind = "Enterprise tunnel"
	case has("vpn", "wireguard", "wintun", "tailscale", "tap-windows", "zerotier", "tunnel") || strings.HasPrefix(n, "utun") || strings.HasPrefix(n, "tun") || ifType == 131 || ifType == 23:
		kind = "VPN / tunnel"
	case has("virtual", "vmware", "vethernet", "hyper-v", "docker", "bridge", "vbox", "vmnet"):
		kind = "Virtual"
	case ifType == 71 || has("wi-fi", "wlan", "wireless"):
		kind = "Wi-Fi"
	case ifType == 6 || has("ethernet"):
		kind = "Ethernet"
	case strings.HasPrefix(n, "en"):
		kind = "LAN / Wi-Fi"
	}
	return adapterProfile{name, kind}
}

type routeInsights struct {
	Comparable  int              `json:"comparable"`
	Adapters    []adapterProfile `json:"adapters"`
	Advice      []routeAdvice    `json:"advice,omitempty"`
	Tunnels     []tunnelPath     `json:"tunnels,omitempty"`
	Unavailable bool             `json:"unavailable,omitempty"`
}

type tunnelPath struct {
	App     string `json:"app"`
	Remote  string `json:"remote"`
	Adapter string `json:"adapter"`
	Nested  bool   `json:"nested"`
	Count   int    `json:"count"`
}

// A process and its local source address are observable. The inner request
// carried by a multiplexed tunnel is not, so don't attach this to a target.
func tunnelPaths(rows []observedConnection, profiles []adapterProfile) []tunnelPath {
	kinds := map[string]string{}
	for _, p := range profiles {
		kinds[p.Name] = p.Kind
	}
	type key struct{ app, remote, adapter string }
	groups := map[key]int{}
	for _, r := range rows {
		if r.Entry != "" || kinds[r.Adapter] == "" {
			continue
		}
		remote, err := netip.ParseAddrPort(r.Remote)
		if err != nil || !remote.Addr().Unmap().IsGlobalUnicast() || remote.Addr().Unmap().IsPrivate() {
			continue
		}
		app := strings.TrimSuffix(strings.ToLower(r.App), ".exe")
		switch app {
		case "atrustxtunnel", "openvpn", "wireguard", "tailscaled", "vpnagent", "pangps", "fortisslvpn", "zerotier-one_x64":
			groups[key{r.App, r.Remote, r.Adapter}]++
		}
	}
	var paths []tunnelPath
	for k, count := range groups {
		kind := kinds[k.adapter]
		paths = append(paths, tunnelPath{k.app, k.remote, k.adapter, kind == "VPN / tunnel" || kind == "Enterprise tunnel", count})
	}
	sort.Slice(paths, func(i, j int) bool {
		a, b := paths[i], paths[j]
		if a.Nested != b.Nested {
			return a.Nested
		}
		if a.App != b.App {
			return a.App < b.App
		}
		if a.Remote != b.Remote {
			return a.Remote < b.Remote
		}
		return a.Adapter < b.Adapter
	})
	return paths
}

type routeCandidate struct {
	Route    string        `json:"route"`
	Attempts uint64        `json:"attempts"`
	Success  uint64        `json:"success"`
	Mean     time.Duration `json:"meanNs"`
}

func (c routeCandidate) rate() float64 { return float64(c.Success) / float64(c.Attempts) }

type routeAdvice struct {
	Target string         `json:"target"`
	Entry  string         `json:"entry"`
	Rule   string         `json:"rule"`
	Best   routeCandidate `json:"best"`
	Next   routeCandidate `json:"next"`
	Reason string         `json:"reason"`
}

// Caller selects the current environment. Only compare recent
// hourly buckets and like-for-like policies. Never probe or change a route.
func analyzeRoutes(now time.Time, profiles []adapterProfile, buckets []historyBucket) *routeInsights {
	out := &routeInsights{Adapters: profiles}
	active := map[string]bool{}
	for _, p := range profiles {
		active[p.Name] = p.Kind != "Virtual"
	}
	totals := map[qualityKey]historyStats{}
	for _, b := range buckets {
		k := b.qualityKey
		if b.Hour*3600 < now.Add(-historyFresh).Unix() || !active[k.Route] || k.Route == "System" || k.Route == "Upstream" || k.Route == "Unconfigured" {
			continue
		}
		if (k.Entry != "HTTP" && k.Entry != "SOCKS5") || (k.Rule != "Default" && k.Rule != "GFW") {
			continue
		}
		a := totals[k]
		a.Attempts += b.Attempts
		a.Success += b.Success
		a.SetupTotal += b.SetupTotal
		totals[k] = a
	}
	groups := map[qualityKey][]routeCandidate{}
	for k, a := range totals {
		if a.Attempts < 5 {
			continue
		}
		c := routeCandidate{Route: k.Route, Attempts: a.Attempts, Success: a.Success}
		if a.Success > 0 {
			c.Mean = a.SetupTotal / time.Duration(a.Success)
		}
		k.Route = ""
		groups[k] = append(groups[k], c)
	}
	for k, list := range groups {
		if len(list) < 2 {
			continue
		}
		out.Comparable++
		sort.Slice(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if a.rate() != b.rate() {
				return a.rate() > b.rate()
			}
			if a.Mean != b.Mean {
				return a.Mean < b.Mean
			}
			return a.Route < b.Route
		})
		a, b := list[0], list[1]
		if a.rate() < 0.9 {
			continue
		}
		reason := "Higher success rate"
		// Require a clear advantage over every alternative with similar reliability.
		for _, other := range list[1:] {
			if a.rate()+1e-12 >= other.rate()+0.10 {
				continue
			}
			if other.Mean < b.Mean {
				b = other
			}
			reason = "Faster setup"
		}
		if reason == "Faster setup" && (b.Mean-a.Mean < 10*time.Millisecond || float64(a.Mean) > 0.8*float64(b.Mean)) {
			continue
		}
		out.Advice = append(out.Advice, routeAdvice{k.Target, k.Entry, k.Rule, a, b, reason})
	}
	sort.Slice(out.Advice, func(i, j int) bool {
		a, b := out.Advice[i], out.Advice[j]
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		if a.Entry != b.Entry {
			return a.Entry < b.Entry
		}
		return a.Rule < b.Rule
	})
	return out
}
