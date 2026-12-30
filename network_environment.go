package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"sort"
	"sync"
	"time"
)

// Hash stable network attributes, not inspection order, transient counters or
// process IDs. A change of resolver or upstream can also change the path.
func networkID(parts []string, cfg Config) string {
	if len(parts) == 0 {
		return ""
	}
	parts = append([]string(nil), parts...)
	sort.Strings(parts)
	h := sha256.New()
	enc := json.NewEncoder(h)
	enc.Encode(parts)
	enc.Encode([]string{cfg.DefaultDNS, cfg.CompanyDNS, cfg.GFWDNS, cfg.GFWProxy})
	if cfg.Hybrid.UseDNS {
		enc.Encode(cfg.Hybrid.Default)
		enc.Encode(cfg.Hybrid.GFW)
	}
	if cfg.Hybrid.UseUpstream {
		enc.Encode(cfg.Hybrid.Upstream)
	}
	for _, ips := range [][]string{cfg.DefaultDNSBootstrap, cfg.CompanyDNSBootstrap, cfg.GFWDNSBootstrap, cfg.HTTPProxyDNS} {
		enc.Encode(append([]string{}, ips...))
	}
	if cfg.HTTPProxyDoHEnabled {
		enc.Encode(cfg.HTTPProxyDoH)
		enc.Encode(cfg.HTTPProxyDoHBootstrap)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func (h *routeHistory) invalidate() {
	if h == nil {
		return
	}
	// Use a distinct invalid epoch even during a second, overlapping change.
	previous := h.current.Swap(&networkEpoch{})
	previous.retire()
	select {
	case h.changes <- struct{}{}:
	default:
	}
}

func (e *networkEpoch) retire() {
	if e != nil && e.cancel != nil {
		e.cancel()
	}
}

// During the notification debounce do not silently select the system route.
func (h *routeHistory) readyEpoch(deadline time.Time) *networkEpoch {
	if h == nil {
		return nil
	}
	e := h.current.Load()
	if e == nil || e.id != "" {
		return e
	}
	until := min(1200*time.Millisecond, time.Until(deadline))
	timer := time.NewTimer(until)
	defer timer.Stop()
	poll := time.NewTicker(25 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-timer.C:
			return h.epoch()
		case <-poll.C:
			e = h.current.Load()
			if e == nil || e.id != "" {
				return e
			}
		}
	}
}

func (p *ProxyServer) refreshEnvironment() {
	h := p.quality.history
	before := h.current.Load()
	parts, profiles, err := networkAttributes()
	if err != nil || len(parts) == 0 {
		if h.current.CompareAndSwap(before, nil) {
			before.retire()
		}
		return
	}
	hardware, best := hardwareExits()
	physical := chooseVPNExit(best)
	routes := systemRoutes()
	paths := discoverPaths(physical, routes)
	if p.zeroConfig {
		for _, name := range hardware {
			parts = append(parts, "hardware "+name)
		}
		parts = append(parts, "automatic-v2 "+physical+" "+paths.alternative)
		for _, r := range routes {
			parts = append(parts, r.name+" "+r.prefix.String())
		}
	}
	p.mu.RLock()
	id := networkID(parts, p.Config)
	p.mu.RUnlock()
	if before != nil && before.id == id {
		return
	}
	// An intervening notification invalidates this snapshot and schedules another.
	next := &networkEpoch{id: id, profiles: profiles, physical: physical, paths: paths, hardware: hardware, choices: &exitCache{}}
	if p.zeroConfig {
		next.privateNames = &privateDNSNames{}
	}
	if p.zeroConfig && physical != "" {
		next.portal = &portalState{state: portalChecking, privateNames: next.privateNames}
	}
	next.lifetime, next.cancel = context.WithCancel(context.Background())
	if h.current.CompareAndSwap(before, next) {
		before.retire()
		p.requestPortalCheck()
	} else {
		next.retire()
	}
}

func (p *ProxyServer) startRouteHistory(path string) func() {
	h := newRouteHistory(path)
	if err := h.load(time.Now()); err != nil {
		h.unreadable = true
		h.warning = "Saved history could not be read. Using memory only. Clear history to reset the file."
		log.Printf("Route history: %v", err)
	}
	p.quality.history = h
	p.refreshEnvironment()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		save := time.NewTicker(30 * time.Second)
		check := time.NewTicker(time.Minute)
		debounce := time.NewTimer(time.Hour)
		debounce.Stop()
		defer save.Stop()
		defer check.Stop()
		defer debounce.Stop()
		for {
			select {
			case <-h.changes:
				debounce.Reset(300 * time.Millisecond)
			case <-debounce.C:
				p.refreshEnvironment()
			case <-check.C:
				p.refreshEnvironment()
			case <-save.C:
				if err := h.flush(time.Now()); err != nil {
					log.Printf("Route history: %v", err)
				}
			case <-stop:
				h.current.Swap(nil).retire()
				if err := h.flush(time.Now()); err != nil {
					log.Printf("Route history: %v", err)
				}
				return
			}
		}
	}()
	return sync.OnceFunc(func() { close(stop); <-done })
}
