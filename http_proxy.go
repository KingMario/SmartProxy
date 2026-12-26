package main

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
)

func (p *ProxyServer) listenAddress(port int) string {
	host := "0.0.0.0"
	if p.serviceMode {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("%s:%d", host, port)
}

func (p *ProxyServer) startHTTPProxy() error {
	addr := p.listenAddress(httpProxyPortConst)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.httpListener = ln
	p.httpProxyPort = httpProxyPortConst
	p.mu.Unlock()
	p.addLog("HTTP proxy started on " + addr)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				log.Printf("HTTP proxy accept error: %v", err)
				return
			}
			go p.handleHTTPConnection(conn)
		}
	}()
	return nil
}

type httpProxyDial func(host, target string) (net.Conn, *transferMeter, error)

func (p *ProxyServer) stopFixedHTTP() {
	p.mu.Lock()
	ln := p.directHTTPListener
	p.directHTTPListener, p.directHTTPProxyPort = nil, 0
	p.mu.Unlock()
	if ln != nil {
		ln.Close()
	}
}

func (p *ProxyServer) startDirectHTTPProxy() error {
	addr := p.listenAddress(directHTTPProxyPortConst)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.directHTTPListener, p.directHTTPProxyPort = ln, directHTTPProxyPortConst
	p.mu.Unlock()
	p.addLog("Fixed-interface HTTP proxy started on " + addr)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go p.handleHTTPConnectionWithDial(conn, p.proxyDial(conn, "Fixed HTTP"))
		}
	}()
	return nil
}

func (p *ProxyServer) handleHTTPConnect(client net.Conn, reader io.Reader, target string, dial httpProxyDial) {
	host, _, _ := net.SplitHostPort(target)
	remote, meter, err := dial(host, target)
	if err != nil {
		p.addLog(fmt.Sprintf("HTTP CONNECT %s: %v", target, err))
		client.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
		return
	}
	defer remote.Close()
	meter.publishHTTP()
	client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
	relayTunnel(client, reader, remote, meter)
}

func (p *ProxyServer) handleHTTPConnection(client net.Conn) {
	p.handleHTTPConnectionWithDial(client, p.proxyDial(client, "HTTP"))
}

func (p *ProxyServer) handleHTTPConnectionWithDial(client net.Conn, dial httpProxyDial) {
	defer client.Close()
	defer p.forgetSession(client)
	br := bufio.NewReader(client)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}

	if req.Method == http.MethodConnect {
		if isReturningConnect(req) {
			client.Write([]byte("HTTP/1.1 508 Loop Detected\r\nConnection: close\r\n\r\n"))
			return
		}
		host := req.Host
		if host != "" && !strings.Contains(host, ":") {
			host = net.JoinHostPort(host, "443")
		}
		if host == "" {
			return
		}
		p.handleHTTPConnect(client, br, host, dial)
		return
	}

	target := req.Host
	if target == "" {
		return
	}
	if !strings.Contains(target, ":") {
		target = net.JoinHostPort(target, "80")
	}
	host, _, _ := net.SplitHostPort(target)
	remote, meter, err := dial(host, target)
	if err != nil {
		p.addLog(fmt.Sprintf("HTTP %s: %v", target, err))
		client.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
		return
	}
	defer remote.Close()

	defer meter.publishHTTP()
	req.RequestURI = ""
	req.URL.Scheme = ""
	req.URL.Host = ""
	// This handler serves one HTTP request per client connection. Ask the
	// origin to close so clients do not reuse a connection we cannot read again.
	req.Close = true
	req.Header.Del("Proxy-Authorization")
	req.Header.Del("Proxy-Connection")
	upload := countWriter{remote, &meter.uploaded}
	defer func() { meter.finish(meter.uploaded.Load(), meter.downloaded.Load()) }()
	if err := req.Write(upload); err != nil {
		return
	}
	if req.Body != nil {
		req.Body.Close()
	}

	var dst io.Writer = countWriter{client, &meter.downloaded}
	if meter.portal != nil {
		dst = &portalHeaderWriter{dst: dst, host: host, state: meter.portal, wake: p.requestPortalCheck, publish: meter.publishHTTP}
	} else {
		meter.publishHTTP()
	}
	io.Copy(dst, remote)
}

type countWriter struct {
	w io.Writer
	n *atomic.Int64
}

func (w countWriter) Write(b []byte) (int, error) {
	n, err := w.w.Write(b)
	w.n.Add(int64(n))
	return n, err
}
