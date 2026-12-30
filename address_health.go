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

func (tr *dialTrace) racePublic(ctx context.Context, target string, ips []string, sources []moreAddresses, dial func(context.Context, string) (net.Conn, error)) (net.Conn, error) {
	if len(ips) == 0 {
		return nil, errors.New("no addresses to connect")
	}
	h := tr.epoch.health(tr.route)
	key := addressKey{target: qualityTarget(target), route: tr.route}
	good, bad := h.split(key, ips, time.Now())
	rec := tr.recorder
	if len(bad) > 0 {
		rec.add(time.Now(), routeStep{Kind: "Priority", Route: key.route, Result: "Deferred", IPs: bad})
	}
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
			started := time.Now()
			conn, err := dial(c, ip)
			if err != nil && errors.Is(c.Err(), context.Canceled) {
				rec.tcp(started, key.route, ip, context.Canceled)
			} else {
				rec.tcp(started, key.route, ip, err)
			}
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
		conn, err := run(good, len(sources) > 0 || len(bad) > 0)
		if err == nil || ctx.Err() != nil {
			return conn, err
		}
		failures = append(failures, err)
	}
	for i, more := range sources {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		fresh, deferred := h.split(key, more(ctx), time.Now())
		bad = append(bad, deferred...)
		if len(fresh) > 0 {
			rec.add(time.Now(), routeStep{Kind: "Fallback", Route: key.route, Result: "Additional addresses", IPs: fresh})
			conn, err := run(fresh, i+1 < len(sources) || len(bad) > 0)
			if err == nil || ctx.Err() != nil {
				return conn, err
			}
			failures = append(failures, err)
		}
	}
	if len(bad) > 0 {
		rec.add(time.Now(), routeStep{Kind: "Fallback", Route: key.route, Result: "Retry deferred addresses", IPs: bad})
		return run(bad, false)
	}
	// Optional lookups returning no new IPs do not turn a dial failure
	// into a DNS failure in Network Quality.
	tr.stage = "TCP"
	return nil, errors.Join(failures...)
}
