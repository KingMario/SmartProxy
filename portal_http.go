package main

import (
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
)

// Inspect final response metadata only, before publishing quality samples.
func (p *ProxyServer) observeHTTPResponse(m *transferMeter, host string, res *http.Response) {
	defer m.publishHTTP()
	if m == nil || m.portal == nil {
		return
	}
	var to string
	switch res.StatusCode {
	case 511:
	case 301, 302, 303, 307, 308:
		raw := strings.TrimSpace(res.Header.Get("Location"))
		if len(raw) > 16384 {
			return
		}
		if strings.HasPrefix(raw, "//") {
			raw = "http:" + raw
		}
		u := parsePortalURL(raw)
		if u == nil {
			return
		}
		to = u.Hostname()
	default:
		return
	}
	if m.portal.observePeer(host, to, m.portalPeer, res.StatusCode == 511, time.Now()) {
		p.requestPortalCheck()
	}
}

// Called only from the HTTP handler goroutine.
func (m *transferMeter) publishHTTP() {
	if m != nil && m.pendingHTTP != nil {
		m.pendingHTTP()
		m.pendingHTTP = nil
	}
}

func site(host string) string {
	if name, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return name
	}
	return host
}

// A normal redirect is not a portal. Require two distinct sites redirecting
// to the same third site in a short window, or an explicit HTTP 511.
func (s *portalState) observe(host, to string, required bool, now time.Time) bool {
	return s.observePeer(host, to, "", required, now)
}
func (s *portalState) observePeer(host, to, peer string, required bool, now time.Time) bool {
	host, to = portalHost(host), portalHost(to)
	if host == "" || len(host) > 253 || len(to) > 253 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current(now) == portalRequired && s.hosts[host] {
		s.remember(to)
		s.learnGateway(to)
		s.learnGateway(peer)
		return false
	}
	if !required {
		if to == "" || site(host) == site(to) {
			return false
		}
		if s.redirectTo != to || now.Sub(s.redirectAt) > 30*time.Second {
			s.redirectTo, s.redirectFrom, s.redirectAt = to, site(host), now
			return false
		}
		if s.redirectFrom == site(host) {
			return false
		}
	}
	s.generation++
	s.apply(portalResult{state: portalRequired, host: to, peer: peer}, now)
	if required {
		s.remember(host)
	}
	return true
}
