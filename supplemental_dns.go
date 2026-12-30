package main

import (
	"context"
	"net"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
)

// The dialer invokes each source lazily, only after earlier candidates
// failed or were demoted. Never change the exit or replay application data.
func (p *ProxyServer) addressSources(host string, route outboundRoute, tr *dialTrace, info interfaceInfo, primary []string) []moreAddresses {
	e := tr.epoch
	if !p.zeroConfig || route.dns != "" || info.index <= 0 || e == nil || e.quarantine("System") || len(internalAnswers(primary, e.paths)) > 0 {
		return nil
	}
	if route.autoPhysical {
		if route.rule != manualRule || e.physical == "" || route.iface != e.physical || len(primary) == 0 || !publicDNSName(host) {
			return nil
		}
	} else if route.rule != "Default" {
		return nil
	}
	allowed := func(ctx context.Context) bool {
		return ctx.Err() == nil && !e.quarantine("System") && !e.privateNames.known(host, false)
	}
	var confirmed []string
	system := func(ctx context.Context) []string {
		confirmed = nil
		if !allowed(ctx) {
			return nil
		}
		ips := tr.systemAnswers
		if len(ips) == 0 {
			done := tr.startDNS()
			defer done()
			lookup, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
			defer cancel()
			var err error
			ips, err = p.dnsResolver().lookup(tr.dnsContext(lookup, "System"), host, outboundRoute{}, info)
			if err != nil || !allowed(ctx) {
				return nil
			}
		}
		if len(internalAnswers(ips, e.paths)) > 0 {
			e.privateNames.known(host, true)
			return nil
		}
		confirmed = additionalPublic(ips, nil)
		return additionalPublic(confirmed, primary)
	}
	supplement := func(ctx context.Context, seen []string) []string {
		if len(confirmed) == 0 || !allowed(ctx) {
			return nil
		}
		done := tr.startDNS()
		defer done()
		ips := p.supplementalDNS(tr.dnsContext(ctx, "Supplemental DoH"), host, info, e.paths, seen)
		if !allowed(ctx) {
			return nil
		}
		return ips
	}
	if route.autoPhysical {
		// Prefer CDN answers from the physical link. System DNS can be
		// tunnel-scoped, so keep its distinct public answers as a last
		// resort. All TCP attempts still use the same physical binding.
		var reserve []string
		return []moreAddresses{
			func(ctx context.Context) []string {
				candidates := system(ctx)
				bound := supplement(ctx, primary)
				reserve = additionalPublic(candidates, bound)
				return bound
			},
			func(ctx context.Context) []string {
				if !allowed(ctx) {
					return nil
				}
				return reserve
			},
		}
	}
	// Don't disclose unknown names, local suffixes or split DNS failures.
	if len(primary) == 0 || !publicDNSName(host) {
		return []moreAddresses{system}
	}
	return []moreAddresses{system, func(ctx context.Context) []string {
		return supplement(ctx, append(append([]string(nil), primary...), confirmed...))
	}}
}

func publicDNSName(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if len(host) > 253 || net.ParseIP(host) != nil || localHost(host) {
		return false
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !domainLabel.MatchString(label) {
			return false
		}
	}
	_, icann := publicsuffix.PublicSuffix(labels[len(labels)-1])
	return icann && !strings.HasSuffix(host, ".arpa")
}

// Bound the extra work during an outage. Numeric HTTPS endpoints avoid
// needing a working bootstrap resolver. The existing fixed client validates
// certificates and scopes pools and TTLs to the endpoint and interface.
var supplementalSlots = make(chan struct{}, 8)

func (p *ProxyServer) supplementalDNS(parent context.Context, host string, info interfaceInfo, paths routeTopology, seen []string) []string {
	budget := 1500 * time.Millisecond
	if end, ok := parent.Deadline(); ok {
		budget = min(budget, time.Until(end)/2)
	}
	if budget <= 0 || parent.Err() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	providers := [...]string{"223.5.5.5", "8.8.8.8", "1.1.1.1"}
	results := make(chan dnsAnswer, len(providers))
	pending := 0
	for _, ip := range providers {
		if paths.specific(ip) {
			continue
		}
		select {
		case supplementalSlots <- struct{}{}:
		default:
			continue
		}
		pending++
		go func() {
			defer func() { <-supplementalSlots }()
			ips, err := p.lookupFixedDNS(ctx, host, info, Config{HTTPProxyDoHEnabled: true, HTTPProxyDoH: "https://" + ip + "/dns-query", HTTPProxyDoHBootstrap: []string{ip}})
			if len(internalAnswers(ips, paths)) > 0 {
				ips = nil
			}
			results <- dnsAnswer{ips: additionalPublic(ips, seen), err: err}
		}()
	}
	ips, _, _ := collectDNSAnswers(ctx, results, pending, nil)
	return ips
}
