package main

import (
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
)

var errProxyLoop = errors.New("proxy loop: SmartProxy cannot forward to its own listener")

// The configured SOCKS port may already have changed while the old listener
// is still serving clients until restart.
type proxyPorts struct{ configured, listening int }

func (p *ProxyServer) proxyPorts() proxyPorts {
	p.mu.RLock()
	defer p.mu.RUnlock()
	ports := proxyPorts{configured: p.Config.Port}
	if p.listener != nil {
		if addr, ok := p.listener.Addr().(*net.TCPAddr); ok {
			ports.listening = addr.Port
		}
	}
	return ports
}

func (ports proxyPorts) contains(port int) bool {
	return port > 0 && (port == httpProxyPortConst || port == directHTTPProxyPortConst || port == ports.configured || port == ports.listening)
}

func localHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		name, _ := os.Hostname()
		return strings.EqualFold(host, name)
	}
	ip = ip.WithZone("").Unmap()
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if prefix, err := netip.ParsePrefix(a.String()); err == nil && prefix.Addr().Unmap() == ip {
			return true
		}
	}
	return false
}

func proxyAddress(value string) string {
	value = strings.TrimSpace(value)
	if strings.Contains(value, "://") {
		if u, err := url.Parse(value); err == nil && strings.EqualFold(u.Scheme, "http") && u.User == nil && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == "" {
			return u.Host
		}
	}
	return value
}

func (ports proxyPorts) self(address string) bool {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && ports.contains(n) && localHost(host)
}

// Recheck the actual peer before sending any proxy handshake or payload.
// This catches DNS aliases without resolving client names on the wrong exit.
func (p *ProxyServer) rejectLoop(conn net.Conn) error {
	peer, ok := conn.RemoteAddr().(*net.TCPAddr)
	if !ok || !p.proxyPorts().contains(peer.Port) {
		return nil
	}
	if local, ok := conn.LocalAddr().(*net.TCPAddr); (ok && peer.IP.Equal(local.IP)) || localHost(peer.IP.String()) {
		conn.Close()
		return errProxyLoop
	}
	return nil
}

type systemProxyInfo struct {
	Proxy string `json:"proxy"`
	Self  bool   `json:"self"`
}

func (p *ProxyServer) systemProxyInfo(value string) systemProxyInfo {
	addr := proxyAddress(value)
	if p.proxyPorts().self(addr) {
		return systemProxyInfo{Self: true}
	}
	return systemProxyInfo{Proxy: addr}
}

func httpProxySetting(value string) string {
	if !strings.Contains(value, "=") {
		return strings.TrimSpace(value)
	}
	for _, part := range strings.Split(value, ";") {
		scheme, addr, ok := strings.Cut(part, "=")
		if ok && strings.EqualFold(strings.TrimSpace(scheme), "http") {
			return strings.TrimSpace(addr)
		}
	}
	return ""
}

// A per-process Via marker also stops indirect CONNECT loops through another
// local forwarder if it preserves the HTTP header.
var proxyVia = "1.1 smartproxy-" + rand.Text()

func isReturningConnect(r *http.Request) bool {
	for _, line := range r.Header.Values("Via") {
		for _, hop := range strings.Split(line, ",") {
			if strings.TrimSpace(hop) == proxyVia {
				return true
			}
		}
	}
	return false
}
