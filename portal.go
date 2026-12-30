package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	portalUnknown  = "unknown"
	portalOnline   = "online"
	portalRequired = "captive"
	portalChecking = "checking"
	portalTTL      = 5 * time.Minute
)

type portalResult struct {
	state, host, probe, peer string
}

// One instance per network epoch. Never retain URLs, cookies or response bodies.
type portalState struct {
	mu                       sync.Mutex
	state                    string
	until                    time.Time
	hosts                    map[string]bool
	redirectFrom, redirectTo string
	redirectAt               time.Time
	generation               uint64
	privateNames             *privateDNSNames
	gateways                 map[string]bool
	gatewayUntil             time.Time
}

func (s *portalState) status(now time.Time) string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current(now)
}

func (s *portalState) current(now time.Time) string {
	if s.state == portalRequired && !now.Before(s.until) {
		return portalUnknown
	}
	return s.state
}

func portalHost(host string) string {
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

func (s *portalState) remember(host string) {
	if host == "" || len(host) > 253 || len(s.hosts) >= 24 {
		return
	}
	if s.hosts == nil {
		s.hosts = make(map[string]bool)
	}
	s.hosts[portalHost(host)] = true
}

func (s *portalState) apply(r portalResult, now time.Time) {
	switch r.state {
	case portalRequired:
		if s.current(now) != portalRequired {
			s.hosts = nil
			s.gateways = nil
		}
		s.until = now.Add(portalTTL)
		s.gatewayUntil = s.until
		s.learnGateway(r.host)
		s.learnGateway(r.peer)
		s.remember(r.host)
		s.remember(r.probe)
	case portalOnline:
		if s.state == portalRequired && now.Before(s.gatewayUntil) {
			s.gatewayUntil = now.Add(portalTTL)
		}
		s.until = time.Time{}
		s.hosts = nil
		s.redirectTo = ""
		s.redirectFrom = ""
	default:
		if s.current(now) == portalRequired {
			return
		}
		r.state = portalUnknown
		s.hosts = nil
	}
	s.state = r.state
}

// Only confirmed portal hosts are pinned. Ordinary HTTPS, enterprise routes
// and unrelated applications keep their own routing decisions.
func (e *networkEpoch) protects(host string) bool {
	if e == nil || e.portal == nil || e.physical == "" {
		return false
	}
	s := e.portal
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current(time.Now()) == portalRequired && s.hosts[portalHost(host)]
}

func (e *networkEpoch) quarantine(route string) bool {
	if e == nil || e.portal == nil || (route != "" && route != "System" && route != e.physical) {
		return false
	}
	state := e.portal.status(time.Now())
	return state == portalRequired || state == portalChecking
}

type portalCheck struct {
	endpoint *url.URL
	expected string // empty for the HTTPS CAPPORT API
}

func parsePortalURL(raw string) *url.URL {
	if len(raw) > 2048 {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || localHost(u.Hostname()) {
		return nil
	}
	return u
}

// Some versions of ipconfig render unrecognized DHCP options as hex.
func dhcpPortalCheck(raw string) portalCheck {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "0x") {
		b, err := hex.DecodeString(raw[2:])
		if err != nil {
			return portalCheck{}
		}
		raw = string(b)
	}
	return capportCheck(raw)
}

func capportCheck(raw string) portalCheck {
	u := parsePortalURL(raw)
	if u == nil || u.Scheme != "https" || (u.Port() != "" && u.Port() != "443") {
		return portalCheck{}
	}
	return portalCheck{endpoint: u}
}

func (c portalCheck) classify(resp *http.Response) portalResult {
	unknown := portalResult{state: portalUnknown}
	if c.expected == "" {
		if resp.StatusCode != 200 {
			return unknown
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 16385))
		var api struct {
			Captive *bool  `json:"captive"`
			Login   string `json:"user-portal-url"`
		}
		if err != nil || len(body) > 16384 || json.Unmarshal(body, &api) != nil || api.Captive == nil {
			return unknown
		}
		if !*api.Captive {
			return portalResult{state: portalOnline}
		}
		r := portalResult{state: portalRequired}
		if u := parsePortalURL(api.Login); u != nil && u.Scheme == "https" {
			r.host = u.Hostname()
		}
		return r
	}
	switch resp.StatusCode {
	case 511:
		return portalResult{state: portalRequired, host: c.endpoint.Hostname()}
	case 301, 302, 303, 307, 308:
		if u, err := resp.Location(); err == nil && parsePortalURL(u.String()) != nil {
			return portalResult{state: portalRequired, host: u.Hostname()}
		}
	case 200:
		b, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
		if err != nil {
			return unknown
		}
		if strings.TrimSpace(string(b)) == c.expected {
			return portalResult{state: portalOnline}
		}
		page := strings.ToLower(string(b))
		if strings.Contains(page, "<form") && strings.Contains(page, "<input") {
			return portalResult{state: portalRequired, host: c.endpoint.Hostname()}
		}
	}
	return unknown
}

func (p *ProxyServer) probePortal(ctx context.Context, iface string) portalResult {
	unknown := portalResult{state: portalUnknown}
	c := platformPortalCheck(ctx, iface)
	if c.endpoint == nil {
		return unknown
	}
	info, err := p.resolveInterface(iface, true)
	if err != nil || info.index <= 0 || net.ParseIP(info.ip).To4() == nil {
		return unknown
	}
	transport := &http.Transport{
		DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16384,
		// Transport may detach its dial context from the request. Keep the
		// monitor deadline for both the scoped DNS query and TCP dial.
		DialContext: func(_ context.Context, _, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := p.lookupFixedDNS(ctx, host, info, Config{})
			if err != nil {
				return nil, err
			}
			for i, ip := range ips {
				if !safeProbeIP(ip) {
					continue
				}
				budget := 3 * time.Second
				if deadline, ok := ctx.Deadline(); ok {
					budget = min(budget, time.Until(deadline)/time.Duration(len(ips)-i))
				}
				conn, err := newInterfaceDialer(info, budget).DialContext(ctx, "tcp4", net.JoinHostPort(ip, port))
				if err == nil {
					return conn, nil
				}
			}
			return nil, errors.New("probe unavailable")
		},
	}
	return c.run(ctx, transport)
}

func safeProbeIP(addr string) bool {
	ip := net.ParseIP(addr).To4()
	return ip != nil && ip.IsGlobalUnicast() && !localHost(addr)
}

func (c portalCheck) run(ctx context.Context, transport http.RoundTripper) portalResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint.String(), nil)
	if err != nil {
		return portalResult{state: portalUnknown}
	}
	if c.expected == "" {
		req.Header.Set("Accept", "application/captive+json")
	}
	// RoundTrip sends exactly one GET, with no cookie jar or redirect handling.
	var peer string
	if c.expected != "" {
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) {
			peer, _, _ = net.SplitHostPort(i.Conn.RemoteAddr().String())
		}}))
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return portalResult{state: portalUnknown}
	}
	defer resp.Body.Close()
	r := c.classify(resp)
	if r.state == portalRequired {
		r.probe = c.endpoint.Hostname()
		r.peer = peer
	}
	return r
}

type portalView struct {
	State     string `json:"state"`
	Interface string `json:"interface,omitempty"`
}

func (p *ProxyServer) portalView() *portalView {
	if !p.zeroConfig {
		return nil
	}
	e := p.quality.history.epoch()
	if e == nil || e.physical == "" {
		return &portalView{State: "no-exit"}
	}
	return &portalView{State: e.portal.status(time.Now()), Interface: e.physical}
}

func (p *ProxyServer) requestPortalCheck() {
	select {
	case p.portalWake <- struct{}{}:
	default:
	}
}

func (p *ProxyServer) handlePortalCheck(w http.ResponseWriter, r *http.Request) {
	if !allowObservation(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	p.requestPortalCheck()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(true)
}

func (p *ProxyServer) startPortalMonitor(probe func(context.Context, string) portalResult) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(0)
		defer timer.Stop()
		var last time.Time
		var previous *portalState
		delay := 10 * time.Second
		for {
			select {
			case <-ctx.Done():
				return
			case <-p.portalWake:
			case <-timer.C:
			}
			e := p.quality.history.epoch()
			if e == nil || e.portal == nil {
				timer.Reset(time.Minute)
				continue
			}
			s := e.portal
			if s == previous && time.Since(last) < 5*time.Second {
				timer.Reset(5*time.Second - time.Since(last))
				continue
			}
			if previous != s {
				delay = 10 * time.Second
			}
			previous = s
			last = time.Now()
			s.mu.Lock()
			gen := s.generation
			s.mu.Unlock()
			attempt, stop := context.WithTimeout(ctx, 6*time.Second)
			result := probe(attempt, e.physical)
			stop()
			if ctx.Err() != nil {
				return
			}
			if current := p.quality.history.epoch(); current == nil || current.portal != s {
				timer.Reset(time.Second)
				continue
			}
			s.mu.Lock()
			before := s.state
			if gen == s.generation {
				s.apply(result, time.Now())
			}
			after := s.state
			s.mu.Unlock()
			if before != after {
				e.choices.clear()
			}
			if before == portalRequired && after != portalRequired {
				p.resetDNS()
				p.refreshEnvironment()
			}
			switch after {
			case portalOnline:
				delay = 2 * time.Minute
			case portalRequired:
				delay = 15 * time.Second
			default:
				delay = min(delay*2, 2*time.Minute)
			}
			timer.Reset(delay)
		}
	}()
	return func() { cancel(); <-done }
}
