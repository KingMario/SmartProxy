package main

import (
	"net/netip"
	"sort"
	"strings"
)

var sharedVPNRange = netip.MustParsePrefix("100.64.0.0/10")

func publicVPNAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.Is4() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !sharedVPNRange.Contains(ip) && ip.As4()[0] != 0
}

func chooseVPNExit(candidates []string) string {
	if len(candidates) == 1 {
		return candidates[0]
	}
	return ""
}

type routeEntry struct {
	name   string
	prefix netip.Prefix
}
type routeTopology struct {
	public      []string
	alternative string
	hosts       map[string]string
	split       []netip.Prefix
}

func macRoutes(table string) []routeEntry {
	var routes []routeEntry
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || !strings.Contains(f[2], "U") || strings.ContainsAny(f[2], "WLBR") {
			continue
		}
		dst := f[0]
		if dst == "default" {
			dst = "0.0.0.0/0"
		}
		addr, bits, ok := strings.Cut(dst, "/")
		if !ok {
			if !strings.Contains(f[2], "H") {
				continue
			}
			bits = "32"
		}
		for strings.Count(addr, ".") < 3 {
			addr += ".0"
		}
		if prefix, err := netip.ParsePrefix(addr + "/" + bits); err == nil && prefix.Addr().Is4() {
			routes = append(routes, routeEntry{f[3], prefix.Masked()})
		}
	}
	return routes
}

// A default or both half-defaults prove coverage. Adapter labels never
// authorize a path. Keep more specific routes under OS control.
func discoverPaths(physical string, routes []routeEntry) routeTopology {
	t := routeTopology{hosts: map[string]string{}}
	coverage := map[string]int{}
	for _, r := range routes {
		ip := r.prefix.Addr()
		switch r.prefix.Bits() {
		case 0:
			coverage[r.name] = 3
		case 1:
			coverage[r.name] |= 1 << (ip.As4()[0] >> 7)
		case 32:
			if publicVPNAddress(ip) {
				key := ip.String()
				if old, ok := t.hosts[key]; ok && old != r.name {
					t.hosts[key] = "System"
				} else {
					t.hosts[key] = r.name
				}
			}
		default:
			if r.name != physical && !ip.IsMulticast() {
				t.split = append(t.split, r.prefix)
			}
		}
	}
	for name, mask := range coverage {
		if mask != 3 || name == physical || name == "" {
			continue
		}
		t.public = append(t.public, name)
	}
	sort.Strings(t.public)
	if len(t.public) == 1 {
		t.alternative = t.public[0]
	}
	return t
}

func (t routeTopology) specific(s string) bool {
	if t.hosts[s] != "" {
		return true
	}
	ip, err := netip.ParseAddr(s)
	if err != nil {
		return false
	}
	for _, prefix := range t.split {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}
