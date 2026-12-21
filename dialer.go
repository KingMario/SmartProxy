package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

func (p *ProxyServer) dialViaProxy(proxyAddr, targetAddr string, trace *dialTrace) (net.Conn, error) {
	proxyAddr = strings.TrimPrefix(proxyAddr, "http://")
	trace.route = "Upstream"
	done := trace.startTCP()
	conn, err := net.DialTimeout("tcp", proxyAddr, 10*time.Second)
	done()
	if err != nil {
		return nil, err
	}

	trace.stage = "Upstream"
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", targetAddr, targetAddr)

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

	return conn, nil
}

func usesSystemRoute(host string) bool {
	ip := net.ParseIP(host).To4()
	return ip != nil && (ip[0] == 10 ||
		(ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31) ||
		(ip[0] == 192 && ip[1] == 168))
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
		defer trace.startTCP()()
		return net.DialTimeout("tcp4", targetAddr, 15*time.Second)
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
	trace.route = targetIface
	info, err := p.resolveInterface(targetIface, false)
	if err != nil {
		err = fmt.Errorf("resolve interface %q for %s: %w", targetIface, targetAddr, err)
		p.addLog(err.Error())
		return nil, err
	}

	if verbose {
		p.addLog(fmt.Sprintf("[DIR] %s -> Interface %s", targetAddr, targetIface))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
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
	doneDNS := trace.startDNS()
	ips, err := p.dnsResolver().lookup(ctx, host, route, info)
	doneDNS()
	if err != nil {
		p.addLog(fmt.Sprintf("[DNS] %s via interface %s: %v", host, route.iface, err))
		return nil, err
	}
	if verbose {
		p.addLog(fmt.Sprintf("[DNS] %s -> %s (Interface %s)", host, strings.Join(ips, ", "), route.iface))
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
		trace.route = route.iface
		if usesSystemRoute(ip) {
			trace.route = "System"
		}
		done := trace.startTCP()
		conn, err := dialResolvedIP(attempt, ip, port, info)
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
