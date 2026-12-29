package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"
)

// Per-epoch hints, never a source of addresses. Only dial fresh DNS answers.
type addressKey struct{ target, route, ip string }
type addressHealth struct {
	mu      sync.Mutex
	entries map[addressKey]addressHint
}
type addressHint struct {
	tcpUntil time.Time
	tlsEvidence
}

func (e *networkEpoch) health(route string) *addressHealth {
	if e == nil || e.choices == nil || e.quarantine(route) {
		return nil
	}
	return &e.choices.health
}

func (h *addressHealth) observe(k addressKey, now time.Time, update func(*addressHint)) {
	if h == nil || k.target == "Unknown" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entries == nil {
		h.entries = make(map[addressKey]addressHint)
	}
	v, exists := h.entries[k]
	update(&v)
	if v == (addressHint{}) {
		delete(h.entries, k)
		return
	}
	if !exists && len(h.entries) >= qualityLimit {
		for key, item := range h.entries {
			if !now.Before(item.tcpUntil) && item.LastFail <= now.Add(-10*time.Minute).UnixMilli() {
				delete(h.entries, key)
			}
		}
		if len(h.entries) >= qualityLimit {
			return
		}
	}
	h.entries[k] = v
}

func (h *addressHealth) tls(k addressKey, result int32, now time.Time) {
	h.observe(k, now, func(v *addressHint) {
		switch result {
		case tlsLikely:
			v.tlsEvidence = tlsEvidence{}
		case tlsFailed:
			v.failure(now.UnixMilli())
		}
	})
}

func (h *addressHealth) split(k addressKey, ips []string, now time.Time) (good, bad []string) {
	if h == nil {
		return ips, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ip := range ips {
		k.ip = ip
		v := h.entries[k]
		if now.Before(v.tcpUntil) || v.degraded(now) {
			bad = append(bad, ip)
		} else {
			good = append(good, ip)
		}
	}
	return
}

type moreAddresses func(context.Context) []string

// Keep DNS and TCP on the selected exit by default. A system DNS second
// opinion may add public destinations, never a new route or resolver service.
func (p *ProxyServer) secondOpinion(host string, route outboundRoute, tr *dialTrace, info interfaceInfo, primary []string) moreAddresses {
	e := tr.epoch
	if !p.zeroConfig || route.rule != "Default" || route.dns != "" || info.index <= 0 || e == nil || e.quarantine("System") || len(internalAnswers(primary, e.paths)) > 0 {
		return nil
	}
	if len(tr.systemAnswers) > 0 {
		extra := additionalPublic(tr.systemAnswers, primary)
		if len(extra) == 0 {
			return nil
		}
		return func(ctx context.Context) []string {
			if ctx.Err() != nil || e.quarantine("System") || e.privateNames.known(host, false) {
				return nil
			}
			return extra
		}
	}
	return func(ctx context.Context) []string {
		if e.quarantine("System") || e.privateNames.known(host, false) || ctx.Err() != nil {
			return nil
		}
		done := tr.startDNS()
		defer done()
		lookup, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		defer cancel()
		ips, err := p.dnsResolver().lookup(lookup, host, outboundRoute{}, info)
		if err != nil || e.quarantine("System") {
			return nil
		}
		if len(internalAnswers(ips, e.paths)) > 0 {
			e.privateNames.known(host, true)
			return nil
		}
		return additionalPublic(ips, primary)
	}
}

func additionalPublic(ips, primary []string) []string {
	var extra []string
	for _, ip := range ips {
		addr, err := netip.ParseAddr(ip)
		if err == nil && publicVPNAddress(addr) && !slices.Contains(primary, ip) && !slices.Contains(extra, ip) {
			extra = append(extra, ip)
		}
	}
	return extra
}

func (tr *dialTrace) racePublic(ctx context.Context, target string, ips []string, more moreAddresses, dial func(context.Context, string) (net.Conn, error)) (net.Conn, error) {
	if len(ips) == 0 {
		return nil, errors.New("no addresses to connect")
	}
	h := tr.epoch.health(tr.route)
	key := addressKey{target: qualityTarget(target), route: tr.route}
	good, bad := h.split(key, ips, time.Now())
	var failures []error
	run := func(candidates []string, reserve bool) (net.Conn, error) {
		done := tr.startTCP()
		defer done()
		attempt := ctx
		if end, ok := ctx.Deadline(); ok && reserve {
			var cancel context.CancelFunc
			attempt, cancel = context.WithTimeout(ctx, min(3*time.Second, time.Until(end)/2))
			defer cancel()
		}
		return raceAddresses(attempt, candidates, func(c context.Context, ip string) (net.Conn, error) {
			conn, err := dial(c, ip)
			k := key
			k.ip = ip
			now := time.Now()
			if err == nil {
				h.observe(k, now, func(v *addressHint) { v.tcpUntil = time.Time{} })
			} else if !errors.Is(ctx.Err(), context.Canceled) && !errors.Is(err, context.Canceled) && !errors.Is(c.Err(), context.Canceled) && !isInterfaceError(err) {
				h.observe(k, now, func(v *addressHint) { v.tcpUntil = now.Add(30 * time.Second) })
			}
			return conn, err
		})
	}
	if len(good) > 0 {
		conn, err := run(good, more != nil || len(bad) > 0)
		if err == nil || ctx.Err() != nil {
			return conn, err
		}
		failures = append(failures, err)
	}
	if more != nil {
		fresh, deferred := h.split(key, more(ctx), time.Now())
		bad = append(bad, deferred...)
		if len(fresh) > 0 {
			conn, err := run(fresh, len(bad) > 0)
			if err == nil || ctx.Err() != nil {
				return conn, err
			}
			failures = append(failures, err)
		}
	}
	if len(bad) > 0 {
		return run(bad, false)
	}
	return nil, errors.Join(failures...)
}
