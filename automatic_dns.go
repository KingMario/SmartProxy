package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// The sole private answer is evidence for invalidation only, never a dial target.
// An empty value marks a name backed by multiple or unspecified answers.
type privateDNSNames struct {
	mu    sync.Mutex
	names map[string]string
}

func (s *privateDNSNames) known(host string, remember bool) bool {
	if s == nil {
		return false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if remember {
		s.record(host, "")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.names[host]
	return ok
}

func (s *privateDNSNames) record(host, sole string) {
	if s == nil || len(host) > 253 {
		return
	}
	host = portalHost(host)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.names == nil {
		s.names = make(map[string]string)
	}
	if old, ok := s.names[host]; ok {
		if old != sole {
			s.names[host] = ""
		}
	} else if len(s.names) < maxDNSCacheEntries {
		s.names[host] = sole
	}
}

func (s *privateDNSNames) forgetGateway(ip string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for host, sole := range s.names {
		if sole == ip && publicDNSName(host) {
			delete(s.names, host)
		}
	}
}

func (p *ProxyServer) lookupAutomaticDNS(ctx context.Context, host string, info interfaceInfo, trace *dialTrace) ([]string, error) {
	return p.dnsResolver().resolveAutomatic(ctx, host, trace, func() ([]string, error) {
		if len(trace.portalAnswers) > 0 && trace.route == trace.epoch.physical {
			return trace.portalAnswers, nil
		}
		return p.lookupFixedDNS(ctx, host, info, Config{})
	})
}

// Run once before a race. A private system answer must be handled before
// disclosing the name to any other resolver.
func (r *routedDNSResolver) checkPrivate(ctx context.Context, host string, trace *dialTrace) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e := trace.epoch
	if !trace.systemChecked && trace.systemDNSErr == nil && e != nil && (len(e.paths.split) > 0 || len(e.paths.hosts) > 0 || e.privateNames.known(host, false)) {
		trace.systemChecked = true
		// Reserve time for the interface lookup and TCP in the four-second first attempt.
		check := ctx
		if !e.privateNames.known(host, false) {
			var cancel context.CancelFunc
			check, cancel = context.WithTimeout(ctx, 1200*time.Millisecond)
			defer cancel()
		}
		resolved, err := r.lookupSystem(check, host, interfaceInfo{}, trace)
		if ctx.Err() != nil {
			trace.route = "System"
			return nil, ctx.Err()
		}
		if err == nil {
			if ips := internalAnswers(resolved, e.paths); len(ips) > 0 {
				e.rememberPrivate(host, ips)
				return ips, nil
			}
			trace.systemAnswers = resolved
		} else {
			trace.systemDNSErr = err
		}
	}
	systemErr := trace.systemDNSErr
	if systemErr != nil && e != nil && (errors.Is(systemErr, errPortalDNS) || e.privateNames.known(host, false)) {
		trace.route = "System"
		return nil, systemErr
	}
	return nil, nil
}

func (r *routedDNSResolver) resolveAutomatic(ctx context.Context, host string, trace *dialTrace, lookupInterface func() ([]string, error)) ([]string, error) {
	if ips, err := r.checkPrivate(ctx, host, trace); err != nil || len(ips) > 0 {
		return ips, err
	}
	e, systemErr := trace.epoch, trace.systemDNSErr
	ips, err := lookupInterface()
	if err != nil && systemErr != nil {
		return nil, errors.Join(fmt.Errorf("system DNS: %w", systemErr), fmt.Errorf("interface DNS: %w", err))
	}
	if err == nil && e != nil {
		if internal := internalAnswers(ips, e.paths); len(internal) > 0 {
			e.rememberPrivate(host, internal)
			return internal, nil
		}
	}
	return ips, err
}
