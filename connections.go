package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"time"
)

type socketPair struct{ local, remote netip.AddrPort }
type proxySession struct {
	entry, rule, target string
	outbound            socketPair
	meter               *transferMeter
}

func tcpPair(local, remote net.Addr) (socketPair, bool) {
	l, lok := local.(*net.TCPAddr)
	r, rok := remote.(*net.TCPAddr)
	if !lok || !rok {
		return socketPair{}, false
	}
	endpoint := func(a *net.TCPAddr) netip.AddrPort {
		return netip.AddrPortFrom(a.AddrPort().Addr().Unmap(), uint16(a.Port))
	}
	return socketPair{endpoint(l), endpoint(r)}, true
}

// Keep the decision made at dial time, even if the user edits rules later.
// Session mapping lasts only for the tunnel. Quality samples have a separate lifetime.
func (p *ProxyServer) proxyDial(client net.Conn, entry string) httpProxyDial {
	return func(host, target string) (net.Conn, *transferMeter, error) {
		start := time.Now()
		var trace dialTrace
		var remote net.Conn
		var err error
		rule := "Fixed"
		automatic := false
		if p.proxyPorts().self(target) {
			return nil, nil, errProxyLoop
		}
		var rec *routeRecorder
		if net.ParseIP(host) == nil && diagnosticHost(qualityTarget(target)) != "" {
			rec = newRouteRecorder(start)
		}
		deadline := start.Add(15 * time.Second)
		for attempt := 0; ; attempt++ {
			trace = dialTrace{recorder: rec, epoch: p.quality.history.epoch()}
			if p.zeroConfig && !usesSystemRoute(host) && trace.epoch == nil {
				trace.epoch = p.quality.history.readyEpoch(deadline)
				if attempt > 0 && trace.epoch == nil {
					return nil, nil, errors.New("network unavailable after exit change")
				}
			}
			rule, automatic = "Fixed", false
			if trace.epoch.protects(host) && !localHost(host) {
				rule = "Captive portal"
				remote, err = p.dialBound(host, target, &trace, Config{HTTPProxyIface: trace.epoch.physical}, rule)
			} else if usesSystemRoute(host) {
				// Literal RFC 1918 destinations need no interface enumeration,
				// DNS or candidate selection. Keep both loop checks and the
				// shared quality/session accounting around the dial.
				rule = "Private IP · system"
				remote, err = dialPrivateIPv4(target, &trace)
			} else if entry == "Fixed HTTP" {
				remote, err = p.dialDirectHTTP(host, target, &trace)
			} else {
				var route outboundRoute
				if p.zeroConfig {
					route = p.routeWithRules(host, trace.epoch)
				} else {
					route = p.selectRoute(host)
				}
				rule = route.rule
				if route.upstream != "" {
					rule += " via upstream"
				}
				if route.exits != nil || route.fallback {
					remote, err = p.dialHybrid(entry, host, target, route, &trace, start)
					if route.upstream != "" && trace.route != "Upstream" {
						rule = route.rule
					}
					automatic = true
				} else if route.alternative == "" {
					remote, err = p.dialRoute(host, target, route, &trace)
				} else {
					remote, err, automatic = p.adaptiveDial(entry, host, target, route, &trace, &start, p.dialRoute)
				}
			}
			// Never replay application data. Only retry a stale selection before
			// handing the connected socket to HTTP or SOCKS.
			if !automatic || !p.zeroConfig || errors.Is(err, errProxyLoop) || p.quality.history.epoch() == trace.epoch {
				break
			}
			if remote != nil {
				remote.Close()
				remote = nil
			}
			rec.add(time.Now(), routeStep{Kind: "Retry", Route: trace.route, Result: "Network changed"})
			if attempt >= 1 || time.Now().After(deadline) {
				return nil, nil, errors.New("network changed during exit selection")
			}
		}
		if err == nil {
			err = p.rejectLoop(remote)
		}
		if err == errProxyLoop || err == errFallbackPaused {
			return nil, nil, err
		}
		trace.final = true
		meter := p.quality.record(start, qualityKey{Target: target, Entry: entry, Rule: rule}, trace, remote, err)
		if err == nil && meter != nil && trace.epoch != nil && trace.epoch.portal != nil && client != nil && p.portalPath(&trace, host, remote) {
			if pair, ok := tcpPair(client.RemoteAddr(), client.LocalAddr()); ok && pair.local.Addr().IsLoopback() {
				meter.portal = trace.epoch.portal
				meter.portalPeer, _, _ = net.SplitHostPort(remote.RemoteAddr().String())
				if rule == "Captive portal" {
					s := meter.portal
					s.mu.Lock()
					if s.current(time.Now()) == portalRequired && s.hosts[portalHost(host)] {
						s.learnGateway(meter.portalPeer)
					}
					s.mu.Unlock()
				}
			}
		}
		if err == nil && connectionMonitorSupported {
			if automatic && trace.route != "System" {
				rule += " · Auto"
			}
			in, clientOK := tcpPair(client.RemoteAddr(), client.LocalAddr())
			out, remoteOK := tcpPair(remote.LocalAddr(), remote.RemoteAddr())
			if clientOK && remoteOK {
				p.sessions.Store(in, proxySession{entry, rule, target, out, meter})
			}
		}
		if rec != nil && rule != "Captive portal" && !trace.epoch.quarantine(trace.route) {
			p.mu.RLock()
			verbose := p.Config.VerboseLog
			p.mu.RUnlock()
			if verbose || err != nil {
				result := "Connected"
				if err != nil {
					result = "Failed"
					if trace.stage != "" {
						result += " at " + trace.stage
					}
				}
				p.addLog(fmt.Sprintf("[%s] %s %s via %s (%s) %s", rec.id, entry, target, trace.route, rule, result))
			}
		}
		return remote, meter, err
	}
}

func (p *ProxyServer) forgetSession(client net.Conn) {
	if connectionMonitorSupported {
		if pair, ok := tcpPair(client.RemoteAddr(), client.LocalAddr()); ok {
			p.sessions.Delete(pair)
		}
	}
}

type tcpOwner struct {
	pair socketPair
	pid  uint32
}

type observedConnection struct {
	RequestID string `json:"requestId,omitempty"`
	*TrafficBytes
	*TrafficRate
	TrafficIssue string `json:"trafficIssue,omitempty"`
	Excluded     bool   `json:"excluded,omitempty"`

	App       string `json:"app"`
	PID       uint32 `json:"pid"`
	Local     string `json:"local"`
	Remote    string `json:"remote"`
	Adapter   string `json:"adapter"`
	Entry     string `json:"entry,omitempty"`
	Rule      string `json:"rule,omitempty"`
	Target    string `json:"target,omitempty"`
	OutLocal  string `json:"outLocal,omitempty"`
	OutRemote string `json:"outRemote,omitempty"`
}

func (p *ProxyServer) describeConnections(sockets []tcpOwner, names map[uint32]string, adapters map[netip.Addr]string) []observedConnection {
	rows := make([]observedConnection, 0, len(sockets))
	sessions := map[socketPair]proxySession{}
	excluded := map[socketPair]bool{}
	p.sessions.Range(func(k, v any) bool {
		in, out := k.(socketPair), v.(proxySession).outbound
		sessions[in] = v.(proxySession)
		excluded[socketPair{in.remote, in.local}] = true
		excluded[out] = true
		excluded[socketPair{out.remote, out.local}] = true
		return true
	})
	for _, s := range sockets {
		pair := s.pair
		row := observedConnection{App: names[s.pid], PID: s.pid, Local: pair.local.String(), Remote: pair.remote.String()}
		row.Excluded = excluded[pair]
		if !row.Excluded {
			excluded[pair] = true
			// A local connection can be visible from both ends.
			excluded[socketPair{pair.remote, pair.local}] = true
		}
		addr := pair.local.Addr()
		if session, ok := sessions[pair]; ok {
			if session.meter != nil {
				row.RequestID = session.meter.requestID
			}
			row.Entry, row.Rule, row.Target = session.entry, session.rule, session.target
			row.OutLocal, row.OutRemote = session.outbound.local.String(), session.outbound.remote.String()
			addr = session.outbound.local.Addr()
			row.TrafficBytes = &TrafficBytes{session.meter.uploaded.Load(), session.meter.downloaded.Load()}
		}
		row.Adapter = adapters[addr]
		if addr.IsLoopback() {
			row.Adapter = "Loopback"
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if (a.Entry == "") != (b.Entry == "") {
			return a.Entry != ""
		}
		if a.App != b.App {
			return a.App < b.App
		}
		if a.PID != b.PID {
			return a.PID < b.PID
		}
		if a.Remote != b.Remote {
			return a.Remote < b.Remote
		}
		return a.Local < b.Local
	})
	return rows
}

func allowObservation(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	host, _, _ := net.SplitHostPort(r.Host)
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !net.ParseIP(peer).IsLoopback() || !(net.ParseIP(host).IsLoopback() || host == "localhost") || r.Header.Get("X-SmartProxy-Observe") != "1" {
		http.Error(w, "Local console only", http.StatusForbidden)
		return false
	}
	return true
}

func (p *ProxyServer) handleConnections(w http.ResponseWriter, r *http.Request) {
	if !allowObservation(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if !connectionMonitorSupported {
		http.Error(w, "Connection monitoring unavailable on this platform", http.StatusNotImplemented)
		return
	}
	rows, err := p.connectionSnapshot()
	if err != nil {
		http.Error(w, "Unable to read TCP connections", http.StatusServiceUnavailable)
		return
	}
	console, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if p.serviceMode {
		// Browser ↔ tray and tray ↔ daemon are both management traffic.
		excludeConsole(rows, r.Header.Get("X-Tray-Console"))
	}
	p.traffic.sample(r.Context(), rows, console)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(rows)
}
