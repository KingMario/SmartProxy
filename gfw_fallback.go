package main

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"
)

const (
	fallbackProbe = 2 * time.Second
	fallbackRetry = 3 * time.Second
	fallbackPause = 30 * time.Second
)

var errFallbackPaused = errors.New("GFW system fallback temporarily unavailable")

// Owned by the current network's exitCache. HTTP and SOCKS share evidence
// for a host:port, never a socket. A non-nil ready marks a single probe.
type fallbackState struct {
	ready       chan struct{}
	until       time.Time
	healthy     bool
	lastFailure time.Time
	tlsFailure  time.Time
}

// Waiters share a failed probe. After success they dial independently.
func (c *exitCache) beginFallback(ctx context.Context, target string) (*fallbackState, bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		c.mu.Lock()
		now := time.Now()
		s := c.fallbacks[target]
		if s != nil {
			if ch := s.ready; ch != nil {
				c.mu.Unlock()
				select {
				case <-ch:
					continue
				case <-ctx.Done():
					return nil, false, ctx.Err()
				}
			}
			if now.Before(s.until) {
				healthy := s.healthy
				c.mu.Unlock()
				if !healthy {
					return nil, false, errFallbackPaused
				}
				return s, false, nil
			}
		}
		if c.fallbacks == nil {
			c.fallbacks = make(map[string]*fallbackState)
		}
		if s == nil && len(c.fallbacks) >= exitLimit {
			for k, v := range c.fallbacks {
				if v.ready == nil {
					delete(c.fallbacks, k)
					break
				}
			}
		}
		next := &fallbackState{ready: make(chan struct{})}
		if s != nil {
			next.lastFailure = s.lastFailure
		}
		if s != nil || len(c.fallbacks) < exitLimit {
			c.fallbacks[target] = next
		}
		c.mu.Unlock()
		return next, true, nil
	}
}

func (c *exitCache) finishFallback(target string, s *fallbackState, probe, valid bool, err error, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if probe {
		close(s.ready)
		s.ready = nil
	}
	if c.fallbacks[target] != s {
		return
	}
	if !valid {
		if probe {
			delete(c.fallbacks, target)
		}
		return
	}
	if err == nil {
		s.healthy = true
		s.lastFailure = time.Time{}
		s.until = now.Add(exitLifetime)
		return
	}
	// A stale successful-path dial must not extend a newer cooldown.
	if !probe && !s.healthy {
		return
	}
	pause := fallbackRetry
	if now.Sub(s.lastFailure) < exitLifetime {
		pause = fallbackPause
	}
	s.healthy = false
	s.lastFailure = now
	s.until = now.Add(pause)
}

func (c *exitCache) fallbackTLS(s *fallbackState, result int32, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !s.healthy || !now.Before(s.until) {
		return
	}
	switch result {
	case tlsLikely:
		s.tlsFailure = time.Time{}
	case tlsFailed:
		if now.Sub(s.tlsFailure) < exitLifetime {
			s.healthy = false
			s.lastFailure = now
			s.until = now.Add(fallbackPause)
		}
		s.tlsFailure = now
	}
}

func (p *ProxyServer) dialGFWSystem(ctx context.Context, host, target, port string, tr *dialTrace) (net.Conn, error) {
	e := tr.epoch
	tr.route = "System"
	tr.recorder.add(time.Now(), routeStep{Kind: "Fallback", Route: "System", Result: "Attempt"})
	if e == nil || e.choices == nil || e.quarantine("System") || e.privateNames.known(host, false) {
		// A network change may briefly leave us without a stable epoch.
		// Limit that probe but never retain its result.
		if e == nil || e.choices == nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, fallbackProbe)
			defer cancel()
		}
		conn, err := p.dialResolved(ctx, target, outboundRoute{}, interfaceInfo{}, false, tr)
		tr.route = "System"
		return conn, err
	}
	key := net.JoinHostPort(strings.ToLower(strings.TrimSuffix(host, ".")), port)
	state, probe, err := e.choices.beginFallback(ctx, key)
	if err != nil {
		return nil, err
	}
	budget := 5 * time.Second
	if probe {
		budget = fallbackProbe
	}
	attempt, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var conn net.Conn
	protected := false
	if p.quality.history.epoch() != e {
		err = errors.New("network changed before system fallback")
	} else {
		done := tr.startDNS()
		var ips []string
		ips, err = p.dnsResolver().lookup(tr.dnsContext(attempt, "System"), host, outboundRoute{}, interfaceInfo{})
		done()
		if err == nil {
			if internal := internalAnswers(ips, e.paths); len(internal) > 0 {
				protected = true
				e.privateNames.known(host, true)
				ips = internal
				attempt = ctx
			}
			conn, err = dialAddresses(attempt, target, port, ips, "System", true, tr, interfaceInfo{}, nil)
			if err == nil {
				if err = p.rejectLoop(conn); err != nil {
					conn = nil
				}
			}
		}
	}
	if p.quality.history.epoch() != e {
		if conn != nil {
			conn.Close()
			conn = nil
		}
		err = errors.New("network changed during system fallback")
	}
	valid := !protected && ctx.Err() == nil && p.quality.history.epoch() == e &&
		!e.quarantine("System") && !errors.Is(err, errProxyLoop) && !errors.Is(err, context.Canceled)
	e.choices.finishFallback(key, state, probe, valid, err, time.Now())
	if valid && err == nil {
		tr.fallback = state
	}
	return conn, err
}
