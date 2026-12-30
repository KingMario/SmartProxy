package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"
)

// Fixed-interface traffic never uses domain routing, route-specific DNS, an upstream proxy,
// or the VPN redirect compatibility path. Internal IPs use the system route.
func (p *ProxyServer) dialDirectHTTP(host, target string, trace *dialTrace) (net.Conn, error) {
	if usesSystemRoute(host) {
		return dialPrivateIPv4(target, trace)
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
	trace.recorder.add(time.Now(), routeStep{Kind: "Exit", Route: iface, Result: "Fixed interface"})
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
		ips, err = p.lookupFixedDNS(trace.dnsContext(ctx, "Interface"), host, info, cfg)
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
	if label != "Captive portal" && !slices.ContainsFunc(ips, internalIP) {
		dialer := newInterfaceDialer(info, 15*time.Second)
		conn, err := trace.racePublic(ctx, target, ips, nil, func(c context.Context, ip string) (net.Conn, error) {
			return dialer.DialContext(c, "tcp4", net.JoinHostPort(ip, port))
		})
		if err != nil {
			return nil, fmt.Errorf("%s connect %s on %q: %w", label, target, iface, err)
		}
		if verbose {
			p.addLog(fmt.Sprintf("[HTTP 17891] %s connected to %s (local %s)", target, conn.RemoteAddr(), conn.LocalAddr()))
		}
		return conn, nil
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
		started := time.Now()
		conn, err := dialer.DialContext(attempt, "tcp4", net.JoinHostPort(ip, port))
		trace.recorder.tcp(started, trace.route, ip, err)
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
		started := time.Now()
		servers, err = interfaceDNSServers(ctx, info.index)
		if err != nil {
			noteDNS(ctx, started, "Interface", nil, err, false)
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
	// Share a single collection window across servers and transports. Only
	// start a replacement server if both queries to an active server failed.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	const maxServers = 3
	results := make(chan dnsAnswer, 2*maxServers)
	start := func(i int) {
		for _, tcp := range []bool{false, true} {
			go func() {
				started := time.Now()
				ips, err := lookupInterfaceTransport(ctx, host, info, servers[i], tcp)
				transport := "UDP"
				if tcp {
					transport = "TCP"
				}
				server, _, _ := net.SplitHostPort(servers[i])
				if net.ParseIP(server) == nil {
					server = ""
				}
				noteDNS(ctx, started, "Interface "+transport+" · "+server, ips, err, false)
				results <- dnsAnswer{ips: ips, err: err, server: i}
			}()
		}
	}
	next := min(len(servers), maxServers)
	for i := 0; i < next; i++ {
		start(i)
	}
	failed := make([]bool, len(servers))
	ips, _, err := collectDNSAnswers(ctx, results, 2*next, func(server int) int {
		if !failed[server] {
			failed[server] = true
			return 0
		}
		if next == len(servers) {
			return 0
		}
		start(next)
		next++
		return 2
	})
	if err != nil {
		return nil, fmt.Errorf("interface DNS query failed: %w", err)
	}
	return ips, nil
}

func lookupInterfaceTransport(parent context.Context, host string, info interfaceInfo, server string, forceTCP bool) ([]string, error) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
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

	if err != nil {
		return nil, err
	}
	addrs := make([]string, len(ips))
	for i, ip := range ips {
		addrs[i] = ip.String()
	}
	return addrs, nil
}
