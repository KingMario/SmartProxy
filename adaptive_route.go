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
		if p.Name == route.alternative && (epoch.paths.alternative == p.Name || p.Kind != "Virtual") {
			allowed = true
		}
	}
	if !allowed {
		return false, false
	}
	var latestPrimary, latestOther historyStats
	var recent []historyBucket
	var primaryTLS, alternativeTLS tlsEvidence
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
				if name == route.alternative && stats.LastSeen.After(latestOther.LastSeen) {
					latestOther = stats
				}
				if name == route.iface && stats.LastSeen.After(latestPrimary.LastSeen) {
					latestPrimary = stats
				}
				if name == route.alternative {
					alternativeTLS.merge(stats.tlsEvidence)
				} else {
					primaryTLS.merge(stats.tlsEvidence)
				}
				recent = append(recent, historyBucket{idx, stats})
			}
		}
	}
	h.mu.Unlock()
	// A repeated handshake failure can justify trying the other path even
	// without prior TCP samples there. Never replay the current tunnel.
	if alternativeTLS.degraded(now) {
		return true, false
	}
	if primaryTLS.degraded(now) {
		return true, true
	}
	// Give a successful fallback a short head start before there are
	// enough samples for the long-term latency comparison.
	if epoch.paths.alternative == route.alternative && latestPrimary.LastFailed && now.Sub(latestPrimary.LastSeen) < 5*time.Minute && !latestOther.LastFailed && latestOther.Success > 0 && latestOther.LastSeen.After(latestPrimary.LastSeen) {
		return true, true
	}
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
	trace.shortAttempt = p.zeroConfig && allowed
	conn, err := dial(host, target, route, trace)
	if !allowed || err == nil || err == errProxyLoop || trace.route == "System" || h.epoch() != epoch {
		return conn, err, route.iface == route.alternative
	}
	p.quality.record(*start, key, *trace, nil, err)
	*trace = dialTrace{recorder: trace.recorder, epoch: epoch, systemDNSErr: trace.systemDNSErr}
	*start = time.Now()
	route.iface = other
	conn, err = dial(host, target, route, trace)
	return conn, err, other == route.alternative
}
