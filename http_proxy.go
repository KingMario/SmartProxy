package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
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

	go p.serveHTTPProxy(ln, "HTTP")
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
	go p.serveHTTPProxy(ln, "Fixed HTTP")
	return nil
}

func (p *ProxyServer) handleHTTPConnect(client net.Conn, reader io.Reader, target string, dial httpProxyDial) {
	host, _, _ := net.SplitHostPort(target)
	remote, meter, err := dial(host, target)
	if err != nil {
		p.addLog(fmt.Sprintf("HTTP CONNECT %s: %v", target, err))
		client.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"))
		return
	}
	defer remote.Close()
	meter.publishHTTP()
	client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
	relayTunnel(client, reader, remote, meter)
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

// Each browser connection owns its upstream pool. Never share authenticated
// origin connections across users or fall back to the OS proxy.
type httpPeer struct {
	net.Conn
	transport http.Transport
	target    string
	epoch     *networkEpoch
}

func (c *httpPeer) Close() error {
	c.transport.CloseIdleConnections()
	return c.Conn.Close()
}

type proxyListener struct{ net.Listener }

func (l proxyListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &httpPeer{Conn: c}, nil
}

type httpPeerKey struct{}

func (p *ProxyServer) serveHTTPProxy(ln net.Listener, entry string) {
	quiet := log.New(io.Discard, "", 0)
	srv := http.Server{
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          quiet,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			peer := c.(*httpPeer)
			dial := p.proxyDial(peer.Conn, entry)
			peer.transport = p.httpTransport(peer, dial)
			return context.WithValue(ctx, httpPeerKey{}, peer)
		},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			peer := r.Context().Value(httpPeerKey{}).(*httpPeer)
			p.handleProxyRequest(w, r, peer, entry, quiet)
		}),
	}
	defer srv.Close()
	if err := srv.Serve(proxyListener{ln}); err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, http.ErrServerClosed) {
		p.addLog(entry + " listener: " + err.Error())
	}
}

func (p *ProxyServer) httpTransport(peer *httpPeer, dial httpProxyDial) http.Transport {
	return http.Transport{
		DisableCompression:     true,
		ExpectContinueTimeout:  time.Second,
		ResponseHeaderTimeout:  60 * time.Second,
		IdleConnTimeout:        15 * time.Second,
		MaxIdleConns:           1,
		MaxResponseHeaderBytes: 1 << 20,
		DialContext: func(ctx context.Context, network, target string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(target)
			if err != nil {
				return nil, err
			}
			remote, m, err := dial(host, target)
			if err != nil {
				p.addLog(fmt.Sprintf("HTTP %s: %v", target, err))
				return nil, err
			}
			conn := &httpRemote{Conn: remote, meter: m, server: p, client: peer.Conn}
			if err := ctx.Err(); err != nil {
				conn.Close()
				return nil, err
			}
			return conn, nil
		},
	}
}

func (p *ProxyServer) handleProxyRequest(w http.ResponseWriter, r *http.Request, peer *httpPeer, entry string, quiet *log.Logger) {
	if p.trayBridge != nil && r.RequestURI == trayPath && r.Host == trayHost {
		p.trayBridge.heartbeat(w, r)
		return
	}
	u := url.URL{Host: r.Host}
	host := u.Hostname()
	if host == "" || r.URL.User != nil || r.ProtoMajor != 1 {
		http.Error(w, "Invalid proxy request", 400)
		return
	}
	if r.Method == http.MethodConnect {
		if isReturningConnect(r) {
			w.Header().Set("Connection", "close")
			http.Error(w, "Loop Detected", 508)
			return
		}
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			http.Error(w, "Invalid CONNECT", 400)
			return
		}
		target := r.Host
		if u.Port() == "" {
			target = net.JoinHostPort(host, "443")
		}
		peer.transport.CloseIdleConnections()
		c, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		defer p.forgetSession(peer.Conn)
		p.handleHTTPConnect(peer.Conn, rw.Reader, target, p.proxyDial(peer.Conn, entry))
		return
	}
	if r.URL.Scheme != "" && r.URL.Scheme != "http" && r.URL.Scheme != "ws" {
		http.Error(w, "Unsupported scheme", 400)
		return
	}
	p.forwardHTTP(w, r, peer, host, quiet)
}

func (p *ProxyServer) forwardHTTP(w http.ResponseWriter, r *http.Request, peer *httpPeer, host string, quiet *log.Logger) {
	// Dynamic routes must be re-evaluated on each request. Only retain a
	// same-origin system socket within a stable network epoch.
	epoch := p.quality.history.epoch()
	reuse := p.zeroConfig && (usesSystemRoute(host) || net.ParseIP(host).IsLoopback()) && !epoch.protects(host) && !epoch.quarantine("")
	if !reuse || peer.target != r.Host || peer.epoch != epoch || p.proxyPorts().self(r.Host) {
		peer.transport.CloseIdleConnections()
	}
	peer.target, peer.epoch = r.Host, epoch
	if !reuse {
		defer peer.transport.CloseIdleConnections()
	}
	var meter *transferMeter
	var remote *httpRemote
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		remote = info.Conn.(*httpRemote)
		remote.beginResponse()
		meter = remote.meter
	}}
	defer func() { meter.publishHTTP() }()
	proxy := httputil.ReverseProxy{
		Transport: &peer.transport,
		ErrorLog:  quiet,
		Rewrite: func(pr *httputil.ProxyRequest) {
			// net/http removes hop-by-hop headers and handles Upgrade separately.
			// Preserve escaped path/query and trailers populated while reading Body.
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = pr.In.Host
			pr.Out.Host = pr.In.Host
			pr.Out.URL.RawQuery = pr.In.URL.RawQuery
			pr.Out.Trailer = pr.In.Trailer
		},
		ModifyResponse: func(res *http.Response) error {
			remote.stripConnectionFields(res)
			p.observeHTTPResponse(meter, host, res)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r.WithContext(httptrace.WithClientTrace(r.Context(), trace)))
}

// Count wire bytes once per upstream TCP connection, including upgrades.
type httpRemote struct {
	responseFields
	net.Conn
	meter  *transferMeter
	server *ProxyServer
	client net.Conn
	once   sync.Once
}

func (c *httpRemote) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.meter.downloaded.Add(int64(n))
	c.inspect(b[:n])
	return n, err
}

func (c *httpRemote) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.meter.uploaded.Add(int64(n))
	return n, err
}

func (c *httpRemote) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() {
		m := c.meter
		m.finish(m.uploaded.Load(), m.downloaded.Load())
		if in, ok := tcpPair(c.client.RemoteAddr(), c.client.LocalAddr()); ok {
			if v, ok := c.server.sessions.Load(in); ok && v.(proxySession).meter == m {
				c.server.sessions.CompareAndDelete(in, v)
			}
		}
	})
	return err
}

// net/http deletes the entire Connection field when parsing a response
// containing "close". Save only its field names so ReverseProxy cannot
// accidentally forward other headers nominated by that same field.
// Transport still owns all framing, validation and body handling.
type responseFields struct {
	mu                            sync.Mutex
	active, interim, continuation bool
	partial                       []byte
	names                         []string
}

func (f *responseFields) beginResponse() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.active = true
	f.interim = false
	f.continuation = false
	f.partial = nil
	f.names = nil
}

func (f *responseFields) inspect(b []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for f.active && len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			f.partial = append(f.partial, b...)
			return
		}
		line := b[:i]
		b = b[i+1:]
		if f.partial != nil {
			line = append(f.partial, line...)
			f.partial = nil
		}
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) == 0 {
			f.active = f.interim
			f.interim = false
			f.continuation = false
			continue
		}
		if bytes.HasPrefix(line, []byte("HTTP/")) {
			fields := bytes.Fields(line)
			f.interim = len(fields) > 1 && len(fields[1]) == 3 && fields[1][0] == '1' && string(fields[1]) != "101"
			continue
		}
		if f.interim {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			k, v, ok := bytes.Cut(line, []byte(":"))
			f.continuation = ok && bytes.EqualFold(k, []byte("Connection"))
			line = v
		}
		if f.continuation {
			for name := range strings.SplitSeq(string(line), ",") {
				if name = strings.TrimSpace(name); name != "" {
					f.names = append(f.names, name)
				}
			}
		}
	}
}

func (f *responseFields) stripConnectionFields(res *http.Response) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.active = false
	if res.Close {
		for _, name := range f.names {
			res.Header.Del(name)
		}
	}
	f.names = nil
	f.partial = nil
}
