package main

import (
	"net"
	"time"
)

// Look up at most two routes x 24 hourly slots. Never enumerate history
// or refresh the OS adapter table on a connection's critical path.
func (h *routeHistory) chooseAlternative(epoch *networkEpoch, now time.Time, key qualityKey, route outboundRoute) (allowed, preferred bool) {
	if epoch == nil || h == nil || key.Target == "Unknown" || route.rule != "Default" || route.upstream != "" || route.alternative == "" || route.alternative == route.iface || (key.Entry != "HTTP" && key.Entry != "SOCKS5") {
		return false, false
	}
	for _, p := range epoch.profiles {
		if p.Name == route.alternative && p.Kind != "Virtual" {
			allowed = true
		}
	}
	if !allowed {
		return false, false
	}
	var recent []historyBucket
	h.mu.Lock()
	if h.current.Load() != epoch {
		h.mu.Unlock()
		return false, false
	}
	hour := now.Unix() / 3600
	for _, name := range []string{route.alternative, route.iface} {
		key.Route = name
		idx := historyIndex{historyKey{epoch.id, key}, hour}
		for ; idx.Hour > hour-24; idx.Hour-- {
			if stats, ok := h.buckets[idx]; ok {
				if name == route.alternative && idx.Hour == hour && stats.Success < stats.Attempts {
					h.mu.Unlock()
					return true, false
				}
				recent = append(recent, historyBucket{idx, stats})
			}
		}
	}
	h.mu.Unlock()
	advice := analyzeRoutes(now, epoch.profiles, recent).Advice
	return true, len(advice) == 1 && advice[0].Best.Route == route.alternative
}

type routeDial func(string, string, outboundRoute, *dialTrace) (net.Conn, error)

// Retry only a failed setup. No application data or CONNECT request has
// been sent on either socket. Each attempt trains its own interface.
func (p *ProxyServer) adaptiveDial(entry, host, target string, route outboundRoute, trace *dialTrace, start *time.Time, dial routeDial) (net.Conn, error, bool) {
	h := p.quality.history
	epoch := trace.epoch
	key := qualityKey{Target: qualityTarget(target), Entry: entry, Rule: route.rule}
	allowed, prefer := h.chooseAlternative(epoch, *start, key, route)
	other := route.alternative
	if prefer && h.epoch() == epoch {
		route.iface, other = other, route.iface
	}
	conn, err := dial(host, target, route, trace)
	if !allowed || err == nil || err == errProxyLoop || trace.route == "System" || h.epoch() != epoch {
		return conn, err, route.iface == route.alternative
	}
	p.quality.record(*start, key, *trace, nil, err)
	*trace = dialTrace{epoch: epoch}
	*start = time.Now()
	route.iface = other
	conn, err = dial(host, target, route, trace)
	return conn, err, other == route.alternative
}
