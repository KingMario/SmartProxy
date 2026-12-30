package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"
)

func (p *ProxyServer) dialViaProxy(proxyAddr, targetAddr string, trace *dialTrace) (net.Conn, error) {
	proxyAddr = proxyAddress(proxyAddr)
	trace.route = "Upstream"
	if p.proxyPorts().self(proxyAddr) {
		trace.stage = "Loop"
		return nil, errProxyLoop
	}
	done := trace.startTCP()
	budget := 10 * time.Second
	if p.zeroConfig {
		budget = 2 * time.Second
	}
	started := time.Now()
	conn, err := net.DialTimeout("tcp", proxyAddr, budget)
	trace.recorder.add(started, routeStep{Kind: "TCP", Route: "Upstream", Result: traceResult(err)})
	done()
	if err != nil {
		return nil, err
	}

	if err := p.rejectLoop(conn); err != nil {
		trace.stage = "Loop"
		return nil, err
	}
	trace.stage = "Upstream"
	conn.SetDeadline(time.Now().Add(budget))
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nVia: %s\r\n\r\n", targetAddr, targetAddr, proxyVia); err != nil {
		conn.Close()
		return nil, err
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: "CONNECT"})
	if err != nil {
		conn.Close()
		return nil, err
	}
	if resp.StatusCode != 200 {
		conn.Close()
		return nil, fmt.Errorf("proxy returned status %d", resp.StatusCode)
	}

	conn.SetDeadline(time.Time{})
	return conn, nil
}

func usesSystemRoute(host string) bool {
	ip := net.ParseIP(host).To4()
	return ip != nil && (ip[0] == 10 ||
		(ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31) ||
		(ip[0] == 192 && ip[1] == 168))
}

func dialPrivateIPv4(target string, trace *dialTrace) (net.Conn, error) {
	trace.route = "System"
	defer trace.startTCP()()
	return net.DialTimeout("tcp4", target, 15*time.Second)
}

func dialResolvedIP(ctx context.Context, ip, port string, info interfaceInfo) (net.Conn, error) {
	target := net.JoinHostPort(ip, port)
	if usesSystemRoute(ip) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", target)
	}
	return dialWithInterfaceContext(ctx, target, info)
}

func (p *ProxyServer) dialRemote(host, targetAddr string) (net.Conn, error) {
	return p.dialRoute(host, targetAddr, p.selectRoute(host), &dialTrace{})
}

func (p *ProxyServer) dialRoute(host, targetAddr string, route outboundRoute, trace *dialTrace) (net.Conn, error) {
	if usesSystemRoute(host) {
		return dialPrivateIPv4(targetAddr, trace)
	}
	p.mu.RLock()
	verbose := p.Config.VerboseLog
	p.mu.RUnlock()

	if route.upstream != "" {
		if verbose {
			p.addLog(fmt.Sprintf("[GFW] %s -> Upstream Proxy %s", targetAddr, route.upstream))
		}
		return p.dialViaProxy(route.upstream, targetAddr, trace)
	}

	targetIface := route.iface
	trace.recorder.add(time.Now(), routeStep{Kind: "Exit", Route: targetIface, Result: "Attempt"})
	trace.route = targetIface
	info, err := p.resolveInterface(targetIface, route.rule == manualRule)
	if err == nil && route.rule == manualRule && (info.index <= 0 || info.ip == "") {
		err = fmt.Errorf("no active IPv4 address")
	}
	if err != nil {
		err = fmt.Errorf("resolve interface %q for %s: %w", targetIface, targetAddr, err)
		p.addLog(err.Error())
		return nil, err
	}

	if verbose {
		p.addLog(fmt.Sprintf("[DIR] %s -> Interface %s", targetAddr, targetIface))
	}

	budget := 15 * time.Second
	if trace.shortAttempt {
		budget = 4 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	conn, err := p.dialResolved(ctx, targetAddr, route, info, verbose, trace)
	if err != nil && targetIface != "" && isInterfaceError(err) {
		current, refreshErr := p.resolveInterface(targetIface, true)
		if refreshErr != nil {
			trace.stage = "Interface"
			return nil, fmt.Errorf("refresh interface %q: %w", targetIface, refreshErr)
		}
		// Retry only when a fresh snapshot identifies a different binding.
		if current != info {
			return p.dialResolved(ctx, targetAddr, route, current, verbose, trace)
		}
	}
	return conn, err
}

func dialWithInterface(targetAddr string, info interfaceInfo) (net.Conn, error) {
	return dialWithInterfaceContext(context.Background(), targetAddr, info)
}

func dialWithInterfaceContext(ctx context.Context, targetAddr string, info interfaceInfo) (net.Conn, error) {
	return dialInterfaceTCP(ctx, targetAddr, info, 15*time.Second)
}

func (p *ProxyServer) dialResolved(ctx context.Context, targetAddr string, route outboundRoute, info interfaceInfo, verbose bool, trace *dialTrace) (net.Conn, error) {
	trace.route = route.iface
	host, port, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, err
	}
	if net.ParseIP(host) != nil {
		defer trace.startTCP()()
		return dialWithInterfaceContext(ctx, targetAddr, info)
	}
	ctx = trace.dnsContext(ctx, "Interface")
	doneDNS := trace.startDNS()
	var ips []string
	if p.zeroConfig && route.iface != "" && route.dns != "" {
		ips, err = p.dnsResolver().resolveAutomatic(ctx, host, trace, func() ([]string, error) {
			return p.lookupFixedDNS(ctx, host, info, Config{HTTPProxyDoHEnabled: true, HTTPProxyDoH: route.dns, HTTPProxyDoHBootstrap: route.bootstrap})
		})
	} else if p.zeroConfig && route.iface != "" && route.dns == "" {
		ips, err = p.lookupAutomaticDNS(ctx, host, info, trace)
	} else if p.zeroConfig && route.dns == "" {
		ips, err = p.dnsResolver().lookupSystem(ctx, host, info, trace)
	} else {
		ips, err = p.dnsResolver().lookup(ctx, host, route, info)
	}
	doneDNS()
	more := p.addressSources(host, route, trace, info, ips)
	// Without a public interface answer only the system lookup is safe.
	if err != nil && len(more) > 0 && ctx.Err() == nil {
		if extra := more[0](ctx); len(extra) > 0 {
			ips, err = extra, nil
		}
		more = nil
	}
	if err != nil {
		if ctx.Err() == nil {
			p.addLog(fmt.Sprintf("[DNS] %s via interface %s: %v", host, route.iface, err))
		}
		return nil, err
	}
	if verbose {
		p.addLog(fmt.Sprintf("[DNS] %s -> %s (Interface %s)", host, strings.Join(ips, ", "), route.iface))
	}
	return dialAddresses(ctx, targetAddr, port, ips, route.iface, p.zeroConfig, trace, info, more)
}

func dialAddresses(ctx context.Context, targetAddr, port string, ips []string, iface string, protected bool, trace *dialTrace, info interfaceInfo, more []moreAddresses) (net.Conn, error) {
	system := func(ip string) bool {
		return usesSystemRoute(ip) || (protected && (internalIP(ip) || (trace.epoch != nil && trace.epoch.paths.specific(ip))))
	}
	trace.route = iface
	// Keep system/private routes out of interface competitions.
	if (info.index > 0 || (protected && trace.epoch != nil)) && !slices.ContainsFunc(ips, system) {
		if trace.route == "" {
			trace.route = "System"
		}
		conn, err := trace.racePublic(ctx, targetAddr, ips, more, func(c context.Context, ip string) (net.Conn, error) {
			return dialResolvedIP(c, ip, port, info)
		})
		if err != nil {
			return nil, fmt.Errorf("connect %s: %w", targetAddr, err)
		}
		return conn, nil
	}
	var failures []error
	for i, ip := range ips {
		attempt := ctx
		cancel := func() {}
		if i < len(ips)-1 {
			timeout := 5 * time.Second
			if deadline, ok := ctx.Deadline(); ok {
				if share := time.Until(deadline) / time.Duration(len(ips)-i); share < timeout {
					timeout = share
				}
			}
			attempt, cancel = context.WithTimeout(ctx, timeout)
		}
		trace.route = iface
		binding := info
		if system(ip) {
			binding = interfaceInfo{}
			trace.route = "System"
		}
		done := trace.startTCP()
		started := time.Now()
		conn, err := dialResolvedIP(attempt, ip, port, binding)
		trace.recorder.tcp(started, trace.route, ip, err)
		done()
		cancel()
		if err == nil {
			return conn, nil
		}
		failures = append(failures, err)
		if ctx.Err() != nil {
			break
		}
	}
	return nil, fmt.Errorf("connect %s: %w", targetAddr, errors.Join(failures...))
}
