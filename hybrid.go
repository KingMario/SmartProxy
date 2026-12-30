package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"time"
)

// Only adapters with full public route coverage can join the physical exit.
// A complete pair of /1 routes is common on both TAP and utun devices.
func (e *networkEpoch) candidates(tunnelOnly bool) []string {
	if e == nil {
		return nil
	}
	var names []string
	if !tunnelOnly && e.physical != "" {
		names = append(names, e.physical)
	}
	for _, name := range e.paths.public {
		if name == e.physical || tunnelOnly && slices.Contains(e.hardware, name) {
			continue
		}
		for _, a := range e.profiles {
			if a.Name == name && a.Kind != "Virtual" {
				names = append(names, name)
				break
			}
		}
	}
	return names
}

type exitDial func(context.Context, string, *dialTrace) (net.Conn, error)
type exitResult struct {
	conn  net.Conn
	trace dialTrace
	err   error
}

// Unbuffered handoff transfers ownership of exactly one success. A losing
// socket is closed by its own worker even if Dial returns after cancellation.
func raceExits(parent context.Context, names []string, base dialTrace, dial exitDial, failed func(exitResult)) exitResult {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	results := make(chan exitResult)
	for _, name := range names {
		go func() {
			tr := base
			tr.route = name
			conn, err := dial(ctx, name, &tr)
			select {
			case results <- exitResult{conn, tr, err}:
			case <-ctx.Done():
				if conn != nil {
					conn.Close()
				}
			}
		}()
	}
	var errs []error
	for i := range names {
		select {
		case r := <-results:
			if r.err == nil || errors.Is(r.err, errProxyLoop) || r.trace.route == "System" {
				return r
			}
			errs = append(errs, r.err)
			if i == len(names)-1 {
				r.err = errors.Join(errs...)
				return r
			}
			failed(r)
		case <-ctx.Done():
			return exitResult{nil, base, ctx.Err()}
		}
	}
	return exitResult{nil, base, errors.New("no usable public exit")}
}

func (h *routeHistory) recentTLSFailure(e *networkEpoch, k qualityKey, now time.Time) bool {
	if h == nil || e == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	hour := now.Unix() / 3600
	var evidence tlsEvidence
	for _, n := range []int64{hour - 1, hour} {
		evidence.merge(h.buckets[historyIndex{historyKey{e.id, k}, n}].tlsEvidence)
	}
	return evidence.degraded(now)
}

func (p *ProxyServer) compete(ctx context.Context, k qualityKey, names []string, base dialTrace, dial exitDial, failed func(exitResult)) exitResult {
	e := base.epoch
	if len(names) < 2 || e == nil || e.choices == nil || k.Target == "Unknown" || e.quarantine(e.physical) {
		return raceExits(ctx, names, base, dial, failed)
	}
	cache := e.choices
	now := time.Now()
	var good, bad []string
	for _, name := range names {
		key := k
		key.Route = name
		if p.quality.history.recentTLSFailure(e, key, now) {
			bad = append(bad, name)
		} else {
			good = append(good, name)
		}
	}
	if len(good) == 0 {
		good, bad = names, nil
	}
	for _, name := range bad {
		base.recorder.add(time.Now(), routeStep{Kind: "Priority", Route: name, Result: "Deferred after TLS signal"})
	}
	for {
		choice, leader, err := cache.acquire(ctx, k)
		if err != nil {
			return exitResult{nil, base, err}
		}
		if leader {
			began := time.Now()
			r := raceExits(ctx, good, base, dial, failed)
			if len(bad) > 0 && r.err != nil && ctx.Err() == nil && r.trace.route != "System" && !errors.Is(r.err, errProxyLoop) {
				failed(r)
				r = raceExits(ctx, bad, base, dial, failed)
			}
			winner := r.trace.route
			if winner == "System" || e.quarantine(winner) {
				winner = ""
			}
			cache.publish(k, choice, winner, r.err)
			// A slow first winner can be a transient resolver stall on
			// its competitor. Share with waiters but recheck on next use.
			if time.Since(began) > slowSetup {
				cache.forget(k, choice)
			}
			return r
		}
		if !slices.Contains(good, choice.name) {
			cache.forget(k, choice)
			continue
		}
		fast, stop := context.WithTimeout(ctx, 3*time.Second)
		tr := base
		tr.route = choice.name
		tr.recorder.add(time.Now(), routeStep{Kind: "Exit", Route: choice.name, Result: "Recent winner"})
		began := time.Now()
		conn, err := dial(fast, choice.name, &tr)
		stop()
		if time.Since(began) > slowSetup || tr.route == "System" {
			cache.forget(k, choice)
		}
		result := exitResult{conn, tr, err}
		if err == nil || errors.Is(err, errProxyLoop) || tr.route == "System" || ctx.Err() != nil {
			return result
		}
		cache.forget(k, choice)
		failed(result)
		good = slices.DeleteFunc(slices.Clone(good), func(n string) bool { return n == choice.name })
		if len(good) == 0 {
			good, bad = bad, nil
		}
	}
}

func (p *ProxyServer) dialHybrid(entry, host, target string, route outboundRoute, trace *dialTrace, start time.Time) (net.Conn, error) {
	parent := context.Background()
	if trace.epoch != nil && trace.epoch.lifetime != nil {
		parent = trace.epoch.lifetime
	}
	ctx, stop := context.WithDeadline(parent, start.Add(15*time.Second))
	defer stop()
	e := trace.epoch
	_, port, err := net.SplitHostPort(target)
	if err != nil {
		return nil, err
	}
	// With only the system path left, do a single scoped lookup inside
	// the probe budget, including on networks with split DNS.
	if route.rule == "GFW" && route.fallback && len(route.exits) == 0 && route.upstream == "" {
		return p.dialGFWSystem(ctx, host, target, port, trace)
	}
	done := trace.startDNS()
	ips, err := p.dnsResolver().checkPrivate(ctx, host, trace)
	done()
	if err != nil {
		return nil, err
	}
	if len(ips) > 0 {
		return dialAddresses(ctx, target, port, ips, "System", true, trace, interfaceInfo{}, nil)
	}
	if route.upstream != "" {
		conn, err := p.dialViaProxy(route.upstream, target, trace)
		if err == nil || errors.Is(err, errProxyLoop) {
			return conn, err
		}
		p.quality.record(start, qualityKey{Target: target, Entry: entry, Rule: "GFW via upstream"}, *trace, nil, err)
		*trace = dialTrace{recorder: trace.recorder, epoch: e, systemChecked: true}
		start = time.Now()
	}
	k := qualityKey{Target: qualityTarget(target), Entry: entry, Rule: route.rule}
	failed := func(r exitResult) { p.quality.record(start, k, r.trace, nil, r.err) }
	p.mu.RLock()
	verbose := p.Config.VerboseLog
	p.mu.RUnlock()
	dial := func(ctx context.Context, name string, tr *dialTrace) (net.Conn, error) {
		tr.stage = "Interface"
		tr.recorder.add(time.Now(), routeStep{Kind: "Exit", Route: name, Result: "Attempt"})
		info, err := p.resolveInterface(name, false)
		if err != nil {
			tr.recorder.add(time.Now(), routeStep{Kind: "Interface", Route: name, Result: traceResult(err)})
			return nil, err
		}
		if info.index <= 0 || net.ParseIP(info.ip).To4() == nil {
			tr.recorder.add(time.Now(), routeStep{Kind: "Interface", Route: name, Result: "Failed"})
			return nil, fmt.Errorf("no IPv4 exit on %s", name)
		}
		attempt := route
		attempt.iface = name
		conn, err := p.dialResolved(ctx, target, attempt, info, verbose, tr)
		if err == nil {
			if err = p.rejectLoop(conn); err != nil {
				return nil, err
			}
		}
		return conn, err
	}
	attempt := ctx
	if route.fallback {
		var cancel context.CancelFunc
		attempt, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	result := p.compete(attempt, k, route.exits, *trace, dial, failed)
	if p.quality.history.epoch() != e {
		if result.conn != nil {
			result.conn.Close()
		}
		return nil, errors.New("network changed during exit selection")
	}
	if result.err != nil && route.fallback && result.trace.route != "System" && !errors.Is(result.err, errProxyLoop) && ctx.Err() == nil {
		if len(route.exits) > 0 {
			failed(result)
		}
		if route.rule == "GFW" {
			return p.dialGFWSystem(ctx, host, target, port, trace)
		}
		trace.route = "System"
		trace.recorder.add(time.Now(), routeStep{Kind: "Fallback", Route: "System", Result: "Attempt"})
		conn, err := p.dialResolved(ctx, target, outboundRoute{}, interfaceInfo{}, verbose, trace)
		trace.route = "System"
		return conn, err
	}
	*trace = result.trace
	return result.conn, result.err
}
