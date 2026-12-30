package main

import (
	"context"
	"errors"
	"net"
	"time"
)

// A DNS interception can send a public HTTP host through the private
// system path. Accept passive signals only if that socket used the physical NIC.
func (p *ProxyServer) portalPath(tr *dialTrace, host string, conn net.Conn) bool {
	if tr.route == tr.epoch.physical {
		return true
	}
	if tr.route != "System" || !publicDNSName(host) {
		return false
	}
	peer, ok := conn.RemoteAddr().(*net.TCPAddr)
	if !ok || !peer.IP.IsPrivate() {
		return false
	}
	local, ok := conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return false
	}
	info, err := p.resolveInterface(tr.epoch.physical, false)
	return err == nil && local.IP.Equal(net.ParseIP(info.ip))
}

// Only learn private IPv4 addresses from confirmed portal signals. Never
// infer a portal from an ordinary intranet answer or the default gateway.
func (s *portalState) learnGateway(addr string) {
	ip := net.ParseIP(addr).To4()
	if ip == nil || !ip.IsPrivate() || len(s.gateways) >= 24 {
		return
	}
	if s.gateways == nil {
		s.gateways = map[string]bool{}
	}
	if !s.gateways[ip.String()] {
		s.privateNames.forgetGateway(ip.String())
	}
	s.gateways[ip.String()] = true
}

// Return a copy of the remaining addresses, without mutating shared DNS data.
func (s *portalState) withoutGateways(ips []string, now time.Time) ([]string, bool) {
	if s == nil {
		return ips, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !now.Before(s.gatewayUntil) {
		return ips, false
	}
	var other []string
	for i, ip := range ips {
		if s.gateways[ip] {
			if other == nil {
				other = make([]string, i, len(ips))
				copy(other, ips[:i])
			}
		} else if other != nil {
			other = append(other, ip)
		}
	}
	if other == nil {
		return ips, false
	}
	return other, true
}

func (e *networkEpoch) rememberPrivate(host string, ips []string) {
	if e.portal != nil {
		e.portal.mu.Lock()
		defer e.portal.mu.Unlock()
	}
	var sole string
	for _, ip := range ips {
		if e.portal != nil && time.Now().Before(e.portal.gatewayUntil) && e.portal.gateways[ip] {
			continue
		}
		if sole != "" && sole != ip {
			e.privateNames.record(host, "")
			return
		}
		sole = ip
	}
	if sole != "" {
		e.privateNames.record(host, sole)
	}
}

func (p *ProxyServer) lookupPortalDNS(ctx context.Context, host, iface string) ([]string, error) {
	info, err := p.resolveInterface(iface, false)
	if err != nil {
		return nil, err
	}
	if info.index <= 0 || net.ParseIP(info.ip).To4() == nil {
		return nil, errors.New("physical DNS unavailable")
	}
	return p.lookupFixedDNS(ctx, host, info, Config{})
}

var errPortalDNS = errors.New("cannot verify suspected captive portal DNS answer")

// A cached interception must not override exit selection or turn a public
// site into a remembered private name. Check the physical network directly,
// never a public DoH service. Keep valid split DNS and explicit portal access.
func (r *routedDNSResolver) lookupSystem(ctx context.Context, host string, info interfaceInfo, tr *dialTrace) ([]string, error) {
	ips, err := r.lookup(tr.dnsContext(ctx, "System"), host, outboundRoute{}, info)
	e := tr.epoch
	if err != nil || e == nil || e.portal == nil || e.physical == "" {
		return ips, err
	}
	other, hit := e.portal.withoutGateways(ips, time.Now())
	if !hit || !publicDNSName(portalHost(host)) || e.protects(host) || e.privateNames.known(host, false) {
		return ips, nil
	}
	start := time.Now()
	step := routeStep{Kind: "Portal DNS", Route: e.physical, Result: "Excluded gateway"}
	// Preserve other private or explicitly routed answers before consulting another resolver.
	if len(internalAnswers(other, e.paths)) > 0 {
		step.IPs = other
		tr.recorder.add(start, step)
		return other, nil
	}
	check, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	var fresh []string
	if r.portalLookup != nil {
		scope := dnsScope{recorder: tr.recorder, route: e.physical, source: "Interface"}
		fresh, err = r.portalLookup(context.WithValue(check, dnsScopeKey{}, scope), host, e.physical)
	}
	if err != nil || len(fresh) == 0 {
		step.Result = "Failed"
		tr.recorder.add(start, step)
		if e.protects(host) || e.portal.status(time.Now()) == portalRequired {
			return ips, nil
		}
		if err == nil {
			return nil, errPortalDNS
		}
		return nil, errors.Join(errPortalDNS, err)
	}
	if filtered, found := e.portal.withoutGateways(fresh, time.Now()); found {
		if len(filtered) > 0 {
			fresh = filtered
		} else {
			// A live answer may legitimately name the portal itself.
			step.Result = "Gateway confirmed by interface"
		}
	}
	tr.portalAnswers = fresh
	step.IPs = fresh
	tr.recorder.add(start, step)
	return fresh, nil
}
