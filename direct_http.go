package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// Fixed-interface traffic never uses domain routing, DoH, an upstream proxy,
// or the VPN redirect compatibility path. Internal IPs use the system route.
func (p *ProxyServer) dialDirectHTTP(host, target string, trace *dialTrace) (net.Conn, error) {
	if usesSystemRoute(host) {
		defer trace.startTCP()()
		return net.DialTimeout("tcp4", target, 15*time.Second)
	}
	p.mu.RLock()
	iface, verbose := p.Config.HTTPProxyIface, p.Config.VerboseLog
	servers := append([]string(nil), p.Config.HTTPProxyDNS...)
	p.mu.RUnlock()
	trace.route = iface
	if iface == "" {
		trace.route = "Unconfigured"
		return nil, fmt.Errorf("select an outgoing interface for HTTP port 17891")
	}
	info, err := p.resolveInterface(iface, true)
	if err != nil {
		return nil, fmt.Errorf("HTTP 17891 interface %q: %w", iface, err)
	}
	if info.index <= 0 || net.ParseIP(info.ip).To4() == nil {
		return nil, fmt.Errorf("HTTP 17891 interface %q has no IPv4 address", iface)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if net.ParseIP(host) == nil && len(servers) == 0 {
		trace.stage = "DNS"
		servers, err = interfaceDNSServers(ctx, info.index)
		if err != nil {
			return nil, fmt.Errorf("DNS for interface %q: %w", iface, err)
		}
	}
	endpoints := make([]string, 0, len(servers))
	for _, server := range servers {
		endpoints = append(endpoints, net.JoinHostPort(strings.TrimSpace(server), "53"))
	}
	if verbose {
		p.addLog(fmt.Sprintf("[HTTP 17891] resolving %s via %s (%s), DNS servers %v", host, iface, info.ip, servers))
	}
	var doneDNS func()
	if net.ParseIP(host) == nil {
		doneDNS = trace.startDNS()
	}
	ips, err := lookupInterfaceDNS(ctx, host, info, endpoints)
	if doneDNS != nil {
		doneDNS()
	}
	if err != nil {
		return nil, fmt.Errorf("DNS %s on interface %q: %w", host, iface, err)
	}
	if verbose {
		p.addLog(fmt.Sprintf("[HTTP 17891] %s -> Interface %s; DNS servers %v; addresses %v", target, iface, servers, ips))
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
		if usesSystemRoute(ip) {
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
	return nil, fmt.Errorf("HTTP 17891 connect %s on %q: %w", target, iface, errors.Join(failures...))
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
	var failures []error
	for _, server := range servers {
		ips, err := lookupInterfaceServer(ctx, host, info, server)
		if err == nil {
			return ips, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		failures = append(failures, err)
	}
	return nil, fmt.Errorf("interface DNS query failed: %w", errors.Join(failures...))
}

// Prefer TCP on VPN hosts. A slow TCP response must not delay a usable UDP
// answer from the same interface and server for the full query timeout.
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
	timer := time.NewTimer(150 * time.Millisecond)
	defer timer.Stop()
	delay := timer.C
	var failures []error
	for len(failures) < 2 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-delay:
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
		if delay != nil {
			delay = nil
			go query(false)
		}
	}
	return nil, errors.Join(failures...)
}
