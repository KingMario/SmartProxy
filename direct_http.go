package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// Fixed-interface traffic never uses domain routing, route-specific DNS, an upstream proxy,
// or the VPN redirect compatibility path. Internal IPs use the system route.
func (p *ProxyServer) dialDirectHTTP(host, target string, trace *dialTrace) (net.Conn, error) {
	if usesSystemRoute(host) {
		defer trace.startTCP()()
		return net.DialTimeout("tcp4", target, 15*time.Second)
	}
	p.mu.RLock()
	cfg := p.Config
	p.mu.RUnlock()
	if p.zeroConfig {
		cfg = Config{VerboseLog: cfg.VerboseLog}
		if trace.epoch != nil {
			cfg.HTTPProxyIface = trace.epoch.physical
		}
	}
	return p.dialBound(host, target, trace, cfg, "HTTP 17891")
}

func (p *ProxyServer) dialBound(host, target string, trace *dialTrace, cfg Config, label string) (net.Conn, error) {
	iface, verbose := cfg.HTTPProxyIface, cfg.VerboseLog
	trace.route = iface
	if iface == "" {
		trace.route = "Unconfigured"
		trace.stage = "Interface"
		if p.zeroConfig {
			return nil, fmt.Errorf("%s: no unambiguous physical IPv4 exit", label)
		}
		return nil, fmt.Errorf("select an outgoing interface for HTTP port 17891")
	}
	info, err := p.resolveInterface(iface, true)
	if err != nil {
		return nil, fmt.Errorf("%s interface %q: %w", label, iface, err)
	}
	if info.index <= 0 || net.ParseIP(info.ip).To4() == nil {
		return nil, fmt.Errorf("%s interface %q has no IPv4 address", label, iface)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var ips []string
	if net.ParseIP(host) != nil {
		ips, err = lookupInterfaceDNS(ctx, host, info, nil)
	} else {
		done := trace.startDNS()
		ips, err = p.lookupFixedDNS(ctx, host, info, cfg)
		done()
	}
	if err != nil {
		return nil, fmt.Errorf("DNS %s on interface %q: %w", host, iface, err)
	}
	if verbose {
		p.addLog(fmt.Sprintf("[HTTP 17891] %s -> Interface %s; DoH=%t; addresses %v", target, iface, cfg.HTTPProxyDoHEnabled, ips))
	}
	_, port, err := net.SplitHostPort(target)
	if err != nil {
		return nil, err
	}
	var failures []error
	for i, ip := range ips {
		deadline, _ := ctx.Deadline()
		attempt, stop := context.WithTimeout(ctx, time.Until(deadline)/time.Duration(len(ips)-i))
		dialer := newInterfaceDialer(info, 15*time.Second)
		trace.route = iface
		if usesSystemRoute(ip) && label != "Captive portal" {
			trace.route = "System"
			dialer = &net.Dialer{}
		}
		done := trace.startTCP()
		conn, err := dialer.DialContext(attempt, "tcp4", net.JoinHostPort(ip, port))
		done()
		stop()
		if err == nil {
			if verbose {
				p.addLog(fmt.Sprintf("[HTTP 17891] %s connected to %s (local %s)", target, ip, conn.LocalAddr()))
			}
			return conn, nil
		}
		failures = append(failures, err)
		if ctx.Err() != nil {
			break
		}
	}
	return nil, fmt.Errorf("%s connect %s on %q: %w", label, target, iface, errors.Join(failures...))
}

func (p *ProxyServer) lookupFixedDNS(ctx context.Context, host string, info interfaceInfo, cfg Config) ([]string, error) {
	if cfg.HTTPProxyDoHEnabled {
		p.initDNS()
		return p.fixedDNS.lookup(ctx, host, outboundRoute{dns: cfg.HTTPProxyDoH, bootstrap: cfg.HTTPProxyDoHBootstrap}, info)
	}
	servers := cfg.HTTPProxyDNS
	if len(servers) == 0 {
		var err error
		servers, err = interfaceDNSServers(ctx, info.index)
		if err != nil {
			return nil, err
		}
	}
	endpoints := make([]string, 0, len(servers))
	for _, server := range servers {
		endpoints = append(endpoints, net.JoinHostPort(strings.TrimSpace(server), "53"))
	}
	if cfg.VerboseLog {
		p.addLog(fmt.Sprintf("[HTTP 17891] resolving %s via %s (%s), DNS servers %v", host, cfg.HTTPProxyIface, info.ip, servers))
	}
	return lookupInterfaceDNS(ctx, host, info, endpoints)
}

func lookupInterfaceDNS(ctx context.Context, host string, info interfaceInfo, servers []string) ([]string, error) {
	if ip := net.ParseIP(host); ip != nil {
		if ip.To4() == nil {
			return nil, fmt.Errorf("selected interface requires an IPv4 destination")
		}
		return []string{ip.String()}, nil
	}
	if len(servers) == 0 {
		return nil, fmt.Errorf("no IPv4 DNS servers for selected interface; configure DNS server IPs")
	}
	if len(servers) == 1 {
		return lookupInterfaceServer(ctx, host, info, servers[0])
	}
	// Do not spend a full resolver timeout on a dead primary. Keep a
	// small window even when a scoped network lists many resolvers.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		ips []string
		err error
	}
	results := make(chan answer, 3)
	query := func(server string) {
		ips, err := lookupInterfaceServer(ctx, host, info, server)
		results <- answer{ips, err}
	}
	next := min(len(servers), cap(results))
	for _, server := range servers[:next] {
		go query(server)
	}
	var failures []error
	for range servers {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case a := <-results:
			if a.err == nil {
				return a.ips, nil
			}
			failures = append(failures, a.err)
			if next < len(servers) {
				go query(servers[next])
				next++
			}
		}
	}
	return nil, fmt.Errorf("interface DNS query failed: %w", errors.Join(failures...))
}

// Race both transports on one interface and server. Cancel the other lookup
// only after receiving a usable IPv4 answer or reaching the shared deadline.
func lookupInterfaceServer(parent context.Context, host string, info interfaceInfo, server string) ([]string, error) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	type result struct {
		ips []net.IP
		err error
	}
	results := make(chan result, 2)
	query := func(forceTCP bool) {
		resolver := &net.Resolver{PreferGo: true, StrictErrors: true, Dial: func(_ context.Context, network, _ string) (net.Conn, error) {
			if forceTCP {
				network = "tcp"
			}
			dialer := newInterfaceDialer(info, 3*time.Second)
			if strings.HasPrefix(network, "udp") {
				dialer.LocalAddr = &net.UDPAddr{IP: net.ParseIP(info.ip)}
			}
			if !strings.HasSuffix(network, "4") && !strings.HasSuffix(network, "6") {
				network += "4"
			}
			conn, err := dialer.DialContext(ctx, network, server)
			if err == nil {
				// LookupIP may return on cancellation while a DNS read is pending.
				context.AfterFunc(ctx, func() { conn.Close() })
			}
			return conn, err
		}}
		ips, err := resolver.LookupIP(ctx, "ip4", host)
		results <- result{ips, err}
	}

	go query(true)
	go query(false)
	var failures []error
	for len(failures) < 2 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case r := <-results:
			if r.err == nil && len(r.ips) > 0 {
				ips := make([]string, len(r.ips))
				for i, ip := range r.ips {
					ips[i] = ip.String()
				}
				return ips, nil
			}
			if r.err == nil {
				r.err = fmt.Errorf("no IPv4 answer")
			}
			failures = append(failures, r.err)
		}
	}
	return nil, errors.Join(failures...)
}
