package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Keep names, never stale IPs. The containing network epoch owns the lifetime.
type privateDNSNames struct {
	mu    sync.Mutex
	names map[string]bool
}

func (s *privateDNSNames) known(host string, remember bool) bool {
	if s == nil {
		return false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	s.mu.Lock()
	defer s.mu.Unlock()
	if remember && len(host) <= 253 && len(s.names) < maxDNSCacheEntries {
		if s.names == nil {
			s.names = make(map[string]bool)
		}
		s.names[host] = true
	}
	return s.names[host]
}

func (p *ProxyServer) lookupAutomaticDNS(ctx context.Context, host string, info interfaceInfo, trace *dialTrace) ([]string, error) {
	return p.dnsResolver().resolveAutomatic(ctx, host, trace, func() ([]string, error) {
		return p.lookupFixedDNS(ctx, host, info, Config{})
	})
}

func (r *routedDNSResolver) resolveAutomatic(ctx context.Context, host string, trace *dialTrace, lookupInterface func() ([]string, error)) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e := trace.epoch
	if trace.systemDNSErr == nil && e != nil && (len(e.paths.split) > 0 || len(e.paths.hosts) > 0) {
		// Reserve time for the interface lookup and TCP in the four-second first attempt.
		check := ctx
		if !e.privateNames.known(host, false) {
			var cancel context.CancelFunc
			check, cancel = context.WithTimeout(ctx, 1200*time.Millisecond)
			defer cancel()
		}
		resolved, err := r.lookup(check, host, outboundRoute{}, interfaceInfo{})
		if ctx.Err() != nil {
			trace.route = "System"
			return nil, ctx.Err()
		}
		if err == nil {
			if ips := internalAnswers(resolved, e.paths); len(ips) > 0 {
				e.privateNames.known(host, true)
				return ips, nil
			}
		} else {
			trace.systemDNSErr = err
		}
	}
	systemErr := trace.systemDNSErr
	if systemErr != nil && e != nil && e.privateNames.known(host, false) {
		trace.route = "System"
		return nil, systemErr
	}
	ips, err := lookupInterface()
	if err != nil && systemErr != nil {
		return nil, errors.Join(fmt.Errorf("system DNS: %w", systemErr), fmt.Errorf("interface DNS: %w", err))
	}
	if err == nil && e != nil {
		if internal := internalAnswers(ips, e.paths); len(internal) > 0 {
			e.privateNames.known(host, true)
			return internal, nil
		}
	}
	return ips, err
}
