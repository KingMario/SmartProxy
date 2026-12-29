package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func loopbackInfo(t *testing.T) interfaceInfo {
	t.Helper()
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			return interfaceInfo{index: iface.Index, ip: "127.0.0.1"}
		}
	}
	t.Fatal("no loopback interface")
	return interfaceInfo{}
}

func testHTTPProxy(t *testing.T, p *ProxyServer, direct bool) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	entry := "HTTP"
	if direct {
		entry = "Fixed HTTP"
	}
	go p.serveHTTPProxy(listener, entry)
	return "http://" + listener.Addr().String()
}

func TestPlainHTTPProxyReusesRedirectConnection(t *testing.T) {
	var hops atomic.Int32
	var first atomic.Value
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hops.Add(1) == 1 {
			first.Store(r.RemoteAddr)
		} else if first.Load() != r.RemoteAddr {
			t.Error("redirect opened another origin connection")
		}
		if got := strings.Join(r.Header.Values("Connection"), ","); got != "" {
			t.Errorf("unexpected upstream Connection: %q", got)
		}
		if r.Header.Get("Keep-Alive") != "" || r.Header.Get("Proxy-Connection") != "" {
			t.Error("forwarded client keep-alive headers")
		}
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/next", http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer origin.Close()
	proxy, _ := url.Parse(testHTTPProxy(t, &ProxyServer{zeroConfig: true}, false))
	tr := &http.Transport{Proxy: http.ProxyURL(proxy)}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 4 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, origin.URL, nil)
	req.Header.Set("Connection", "keep-alive")
	req.Header.Set("Keep-Alive", "timeout=60")
	req.Header.Set("Proxy-Connection", "keep-alive")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || resp.Close || hops.Load() != 2 {
		t.Fatalf("HTTP %d, close=%v, hops=%d", resp.StatusCode, resp.Close, hops.Load())
	}
}

func TestFixedHTTPBypassesRoutingForHTTPAndCONNECT(t *testing.T) {
	info := loopbackInfo(t)
	p := &ProxyServer{Config: Config{HTTPProxyIface: "chosen", CompanyIface: "missing-company", CompanyDomains: []string{"127.0.0.1"}, GFWProxy: "127.0.0.1:1", DefaultIface: "missing-default"}, interfaceCache: newInterfaceCache(func(name string) (int, string, error) {
		if name != "chosen" {
			t.Errorf("fixed proxy tried routing through %q", name)
			return 0, "", fmt.Errorf("unexpected interface %q", name)
		}
		return info.index, info.ip, nil
	})}
	proxyURL, _ := url.Parse(testHTTPProxy(t, p, true))
	for _, secure := range []bool{false, true} {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Proxy-Authorization") != "" {
				t.Error("proxy credentials forwarded to origin")
			}
			data, _ := io.ReadAll(r.Body)
			w.Write(data)
		})
		var server *httptest.Server
		if secure {
			server = httptest.NewTLSServer(handler)
		} else {
			server = httptest.NewServer(handler)
		}
		transport := server.Client().Transport.(*http.Transport).Clone()
		transport.Proxy = http.ProxyURL(proxyURL)
		transport.ProxyConnectHeader = http.Header{"Proxy-Authorization": []string{"Basic test"}}
		transport.DisableKeepAlives = true
		client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
		req, _ := http.NewRequest("POST", server.URL, strings.NewReader("selected-interface"))
		if !secure {
			req.Header.Set("Proxy-Authorization", "Basic test")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		transport.CloseIdleConnections()
		server.Close()
		if resp.StatusCode != 200 || string(body) != "selected-interface" {
			t.Fatalf("secure=%v: %s %s", secure, resp.Status, body)
		}
	}
}

func TestFixedHTTPMissingInterfaceReturns502(t *testing.T) {
	for _, iface := range []string{"", "smartproxy-missing-interface"} {
		p := &ProxyServer{Config: Config{HTTPProxyIface: iface}}
		proxyURL, _ := url.Parse(testHTTPProxy(t, p, true))
		transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
		client := &http.Client{Transport: transport, Timeout: time.Second}
		resp, err := client.Get("http://127.0.0.1:1/")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		transport.CloseIdleConnections()
		if resp.StatusCode != 502 {
			t.Fatalf("missing interface %q: %s", iface, resp.Status)
		}
		rows := p.quality.snapshot(time.Now())
		if len(rows) != 1 || rows[0].Failures["Interface"] != 1 || rows[0].Success != 0 || rows[0].Entry != "Fixed HTTP" {
			t.Fatalf("unexpected failure stats: %+v", rows)
		}
	}
}

func TestHTTPProxySequentialRequestsDoNotStall(t *testing.T) {
	info := loopbackInfo(t)
	for _, direct := range []bool{false, true} {
		t.Run(fmt.Sprintf("fixed=%v", direct), func(t *testing.T) {
			origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "response") }))
			origin.Config.IdleTimeout = time.Second
			origin.Start()
			defer origin.Close()
			p := &ProxyServer{Config: Config{HTTPProxyIface: "loopback"}, interfaceCache: newInterfaceCache(func(string) (int, string, error) { return info.index, info.ip, nil })}
			proxyURL, _ := url.Parse(testHTTPProxy(t, p, direct))
			transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 500 * time.Millisecond}
			for request := 0; request < 2; request++ {
				response, err := client.Get(origin.URL)
				if err != nil {
					t.Fatalf("request %d: %v", request+1, err)
				}
				body, err := io.ReadAll(response.Body)
				response.Body.Close()
				if err != nil || string(body) != "response" {
					t.Fatalf("request %d: body %q, err %v", request+1, body, err)
				}
			}
			rows := p.quality.snapshot(time.Now())
			if len(rows) != 1 || rows[0].Success != 2 || rows[0].DNSCount != 0 || (rows[0].Entry == "Fixed HTTP") != direct {
				t.Fatalf("unexpected HTTP stats: %+v", rows)
			}
		})
	}
}

func listenTestDNS(t *testing.T) (net.Listener, net.PacketConn) {
	t.Helper()
	// Windows can hand out consecutive TCP ports inside a large UDP
	// exclusion range. Try independent loopback ports after the first miss.
	var lastErr error
	for attempt := range 16 {
		addr := "127.0.0.1:0"
		if attempt > 0 {
			addr = fmt.Sprintf("127.0.0.1:%d", 49152+rand.IntN(16384))
		}
		tcp, err := net.Listen("tcp4", addr)
		if err != nil {
			lastErr = err
			continue
		}
		udp, err := net.ListenPacket("udp4", tcp.Addr().String())
		if err == nil {
			return tcp, udp
		}
		tcp.Close()
		lastErr = err
	}
	t.Fatalf("no shared TCP/UDP test port: %v", lastErr)
	return nil, nil
}

func TestInterfaceDNSBindsUDPAndTCPAndDoesNotFallback(t *testing.T) {
	info := loopbackInfo(t)
	tcp, udp := listenTestDNS(t)
	defer udp.Close()
	defer tcp.Close()
	var udpQueries, tcpQueries atomic.Int32
	// Each winner waits until the server has received both queries.
	udpSeen := make(chan struct{}, 1)
	tcpSeen := make(chan struct{}, 1)
	closed := make(chan error, 1)
	go func() {
		for {
			buffer := make([]byte, 4096)
			n, addr, err := udp.ReadFrom(buffer)
			if err != nil {
				return
			}
			udpQueries.Add(1)
			var query dnsmessage.Message
			if query.Unpack(buffer[:n]) != nil || len(query.Questions) != 1 {
				continue
			}
			switch query.Questions[0].Name.String() {
			case "fixed-interface.invalid.":
				select {
				case udpSeen <- struct{}{}:
				default:
				}
				continue
			case "slow-tcp.invalid.":
				select {
				case <-tcpSeen:
				case <-time.After(time.Second):
					return
				}
			}
			response := testDNSAnswer(&query, [4]byte{192, 0, 2, 25}, 30)
			wire, _ := response.Pack()
			udp.WriteTo(wire, addr)
		}
	}()
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				tcpQueries.Add(1)
				var size [2]byte
				if _, err := io.ReadFull(conn, size[:]); err != nil {
					return
				}
				wire := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(conn, wire); err != nil {
					return
				}
				var query dnsmessage.Message
				if query.Unpack(wire) != nil || len(query.Questions) != 1 {
					return
				}
				switch query.Questions[0].Name.String() {
				case "fixed-interface.invalid.":
					select {
					case <-udpSeen:
					case <-time.After(time.Second):
						return
					}
				case "slow-tcp.invalid.":
					select {
					case tcpSeen <- struct{}{}:
					default:
					}
					conn.SetReadDeadline(time.Now().Add(2 * time.Second))
					_, err := conn.Read(size[:])
					select {
					case closed <- err:
					default:
					}
					return
				}
				answer := testDNSAnswer(&query, [4]byte{192, 0, 2, 26}, 30)
				wire, _ = answer.Pack()
				binary.BigEndian.PutUint16(size[:], uint16(len(wire)))
				conn.Write(append(size[:], wire...))
			}()
		}
	}()
	// The local server only answers TCP once UDP arrives within this budget.
	fast, stop := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer stop()
	ips, err := lookupInterfaceDNS(fast, "fixed-interface.invalid", info, []string{udp.LocalAddr().String()})
	if err != nil || !reflect.DeepEqual(ips, []string{"192.0.2.26"}) {
		t.Fatalf("DNS result %v %v", ips, err)
	}
	if udpQueries.Load() == 0 || tcpQueries.Load() == 0 {
		t.Fatal("expected both transports to query the same server")
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		invalid := info
		invalid.index = 1 << 30
		before, beforeUDP := tcpQueries.Load(), udpQueries.Load()
		if _, err := lookupInterfaceDNS(context.Background(), "unbound.invalid", invalid, []string{udp.LocalAddr().String()}); err == nil {
			t.Fatal("DNS succeeded with a nonexistent interface")
		}
		if tcpQueries.Load() != before || udpQueries.Load() != beforeUDP {
			t.Fatal("DNS reached the server despite a failed interface binding")
		}
	}
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	multi, stopMulti := context.WithTimeout(context.Background(), time.Second)
	defer stopMulti()
	if _, err := lookupInterfaceDNS(multi, "parallel.invalid", info, []string{silent.LocalAddr().String(), udp.LocalAddr().String()}); err != nil {
		t.Fatal("silent first resolver blocked secondary", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ips, err = lookupInterfaceDNS(ctx, "slow-tcp.invalid", info, []string{udp.LocalAddr().String()})
	if err != nil || !reflect.DeepEqual(ips, []string{"192.0.2.25"}) {
		t.Fatalf("expected UDP to win while TCP was pending: %v %v", ips, err)
	}
	select {
	case err := <-closed:
		if err != io.EOF {
			t.Fatalf("pending TCP query did not close cleanly: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("pending TCP query was not canceled")
	}
	tcp.Close()
	beforeUDP := udpQueries.Load()
	if _, err := lookupInterfaceDNS(context.Background(), "udp-fallback.invalid", info, []string{udp.LocalAddr().String()}); err != nil {
		t.Fatal(err)
	}
	if udpQueries.Load() == beforeUDP {
		t.Fatal("expected UDP to succeed despite TCP refusal")
	}
	if _, err := lookupInterfaceDNS(context.Background(), "www.google.com", info, nil); err == nil {
		t.Fatal("missing DNS fell back to global resolver")
	}
}

func TestScopedDNSOnlyUsesSelectedMacInterface(t *testing.T) {
	input := `DNS configuration
resolver #1
 nameserver[0] : 8.8.8.8
resolver #2
 domain : corp.example
 nameserver[0] : 10.0.0.53
 if_index : 5 (en0)
 flags : Supplemental, Request A records
DNS configuration (for scoped queries)
resolver #1
 nameserver[0] : 192.168.1.1
 nameserver[1] : 2001:db8::1
 if_index : 5 (en0)
 flags : Scoped, Request A records
resolver #2
 nameserver[0] : 1.1.1.1
 if_index : 9 (utun0)
 flags : Scoped, Request A records
resolver #3
 nameserver[0] : 192.168.1.1
 if_index : 5 (en0)
 flags : Scoped, Request A records
DNS configuration (for service-specific queries)
resolver #1
 nameserver[0] : 10.0.0.54
 if_index : 5 (en0)
 flags : Service-specific, Request A records
`
	if got := scopedDNSServers(input, 5); !reflect.DeepEqual(got, []string{"192.168.1.1"}) {
		t.Fatalf("wrong interface DNS %v", got)
	}
	if got := scopedDNSServers(input, 10); len(got) != 0 {
		t.Fatalf("unexpected global DNS fallback %v", got)
	}
	if got := scopedDNSServers("DNS configuration\nresolver #1\n nameserver[0] : 8.8.8.8\n if_index : 5 (en0)\n", 5); len(got) != 0 {
		t.Fatalf("missing scoped section used global DNS %v", got)
	}
}

func TestFixedHTTPConfigValidation(t *testing.T) {
	for _, cfg := range []Config{{Port: 17890}, {Port: 17891}, {HTTPProxyDNS: []string{"dns.example"}}, {HTTPProxyDNS: []string{"https://dns.example/dns-query"}}} {
		if validateHTTPProxyConfig(cfg) == nil {
			t.Fatalf("accepted invalid config %+v", cfg)
		}
	}
	if err := validateHTTPProxyConfig(Config{Port: 1080, HTTPProxyDNS: []string{"223.5.5.5"}}); err != nil {
		t.Fatal(err)
	}
}

func TestFixedHTTPLive(t *testing.T) {
	iface := os.Getenv("SMARTPROXY_TEST_DIRECT_IFACE")
	if iface == "" {
		t.Skip("set SMARTPROXY_TEST_DIRECT_IFACE for live DNS and proxy validation")
	}
	p := &ProxyServer{Config: Config{HTTPProxyIface: iface, VerboseLog: true,
		DefaultIface: "missing-default", CompanyIface: "missing-company",
		CompanyDomains: []string{"feishu.cn", "jd.com"}, ExtraGFWDomains: []string{"feishu.cn", "jd.com"}, GFWProxy: "127.0.0.1:1"}}
	if dns := os.Getenv("SMARTPROXY_TEST_DIRECT_DNS"); dns != "" {
		p.Config.HTTPProxyDNS = strings.Split(dns, ",")
	}
	if err := p.startDirectHTTPProxy(); err != nil {
		t.Fatal(err)
	}
	defer p.directHTTPListener.Close()
	proxyURL, _ := url.Parse("http://127.0.0.1:17891")
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, target := range []string{"http://www.feishu.cn/", "https://www.feishu.cn/", "http://read.jd.com/", "https://read.jd.com/"} {
		req, _ := http.NewRequest("HEAD", target, nil)
		response, err := client.Do(req)
		if err != nil {
			t.Errorf("%s: %v", target, err)
			continue
		}
		response.Body.Close()
		t.Logf("%s -> %s Location=%s", target, response.Status, response.Header.Get("Location"))
		if response.StatusCode == 502 {
			t.Errorf("proxy failed for %s", target)
		}
	}
}

func TestFixedDoHRequiresEndpointAndBootstrap(t *testing.T) {
	for _, tc := range []struct {
		url string
		ips []string
	}{
		{"", []string{"127.0.0.1"}}, {"system", []string{"127.0.0.1"}}, {"http://dns.test", []string{"127.0.0.1"}},
		{"https://dns.test", nil}, {"https://dns.test", []string{"0.0.0.0"}}, {"https://dns.test", []string{"::1"}}, {"https://dns.test", []string{"192.0.2.1", "resolver.example"}},
	} {
		cfg := Config{HTTPProxyDoHEnabled: true, HTTPProxyDoH: tc.url, HTTPProxyDoHBootstrap: tc.ips}
		if validateHTTPProxyConfig(cfg) == nil {
			t.Errorf("accepted %v", tc)
		}
		cfg.HTTPProxyDoHEnabled = false
		if err := validateHTTPProxyConfig(cfg); err != nil {
			t.Error(err)
		}
	}
}

func TestFixedDoHBoundAndIsolated(t *testing.T) {
	info := loopbackInfo(t)
	var calls atomic.Int32
	server := testDNSServer(t, func(q *dnsmessage.Message) *dnsmessage.Message {
		calls.Add(1)
		return testDNSAnswer(q, [4]byte{192, 0, 2, 7}, 60)
	})
	_, port, _ := net.SplitHostPort(server.Listener.Addr().String())
	cfg := Config{HTTPProxyDoHEnabled: true, HTTPProxyDoH: "https://example.com:" + port + "/dns-query", HTTPProxyDoHBootstrap: []string{"127.0.0.1"}}
	p := &ProxyServer{}
	routed := p.dnsResolver()
	defer p.resetDNS()
	p.fixedDNS.newClient = func(endpoint string, ips []string, binding interfaceInfo) *http.Client {
		c := newFixedDNSClient(endpoint, ips, binding)
		c.Transport.(*http.Transport).TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		return c
	}
	for range 2 {
		ips, err := p.lookupFixedDNS(context.Background(), "fixed.test", info, cfg)
		if err != nil || !reflect.DeepEqual(ips, []string{"192.0.2.7"}) {
			t.Fatalf("fixed DoH result %v %v", ips, err)
		}
	}
	if calls.Load() != 1 || len(routed.cache) != 0 || len(routed.clients) != 0 {
		t.Fatal("fixed DoH cache or client isolation failed")
	}
	cfg.HTTPProxyDoH = "https://wrong.invalid:" + port + "/dns-query"
	if ips, err := p.lookupFixedDNS(context.Background(), "localhost", info, cfg); err == nil || !strings.Contains(err.Error(), "certificate") || len(ips) != 0 {
		t.Fatalf("expected TLS failure, got %v %v", ips, err)
	}
	cfg.HTTPProxyDoHBootstrap = nil
	if _, err := p.lookupFixedDNS(context.Background(), "localhost", info, cfg); err == nil || !strings.Contains(err.Error(), "Bootstrap") {
		t.Fatalf("expected bootstrap error, got %v", err)
	}
}

func TestFixedDoHRace(t *testing.T) {
	info := loopbackInfo(t)
	cfg := Config{HTTPProxyDoHEnabled: true, HTTPProxyDoH: "https://example.com/dns-query", HTTPProxyDoHBootstrap: []string{"192.0.2.1", "192.0.2.2"}}
	for _, mode := range []string{"tls", "timeout", "slow-second", "503", "malformed", "servfail", "both", "nxdomain"} {
		t.Run(mode, func(t *testing.T) {
			var backupCalls atomic.Int32
			started := make(chan struct{}, 1)
			canceled := make(chan struct{}, 1)
			backup := testDNSServer(t, func(q *dnsmessage.Message) *dnsmessage.Message {
				backupCalls.Add(1)
				if mode == "timeout" || mode == "slow-second" {
					select {
					case <-started:
					case <-time.After(time.Second):
						t.Error("queries did not overlap")
					}
				}
				return testDNSAnswer(q, [4]byte{192, 0, 2, 42}, 30)
			})
			primary := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch mode {
				case "timeout", "slow-second":
					io.Copy(io.Discard, r.Body)
					started <- struct{}{}
					select {
					case <-r.Context().Done():
						canceled <- struct{}{}
					case <-time.After(2 * time.Second):
						t.Error("losing query not canceled")
					}
				case "malformed":
					w.Header().Set("Content-Type", "application/dns-message")
					w.Write([]byte("invalid"))
				case "servfail", "nxdomain":
					var q dnsmessage.Message
					body, _ := io.ReadAll(r.Body)
					if err := q.Unpack(body); err != nil {
						t.Error(err)
						return
					}
					q.Response = true
					q.RCode = dnsmessage.RCodeServerFailure
					if mode == "nxdomain" {
						q.RCode = dnsmessage.RCodeNameError
					}
					wire, _ := q.Pack()
					w.Header().Set("Content-Type", "application/dns-message")
					w.Write(wire)
				default:
					w.WriteHeader(http.StatusServiceUnavailable)
				}
			}))
			defer primary.Close()
			p := &ProxyServer{}
			p.initDNS()
			defer p.resetDNS()
			var order []string
			p.fixedDNS.newClient = func(endpoint string, ips []string, binding interfaceInfo) *http.Client {
				if len(ips) != 1 || binding != info || endpoint != cfg.HTTPProxyDoH {
					t.Fatalf("unexpected client binding %v %v %v", endpoint, ips, binding)
				}
				order = append(order, ips[0])
				server := primary
				winner := cfg.HTTPProxyDoHBootstrap[1]
				if mode == "slow-second" {
					winner = cfg.HTTPProxyDoHBootstrap[0]
				}
				if mode != "both" && ips[0] == winner {
					server = backup
				}
				client := newFixedDNSClient(endpoint, ips, binding)
				tr := client.Transport.(*http.Transport)
				tr.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
				if mode == "tls" && server == primary {
					tr.TLSClientConfig.ServerName = "wrong.invalid"
				}
				tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
					return newInterfaceDialer(binding, time.Second).DialContext(ctx, "tcp4", server.Listener.Addr().String())
				}
				return client
			}
			ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
			defer cancel()
			ips, err := p.lookupFixedDNS(ctx, "localhost", info, cfg)
			if mode == "timeout" || mode == "slow-second" {
				select {
				case <-canceled:
				case <-time.After(time.Second):
					t.Fatal("loser still pending")
				}
			}
			if !reflect.DeepEqual(order, cfg.HTTPProxyDoHBootstrap) {
				t.Fatalf("client bindings %v, err %v", order, err)
			}
			if mode == "both" {
				if err == nil || len(ips) != 0 || strings.Count(err.Error(), "HTTP 503") != 2 {
					t.Fatalf("expected two errors: %v %v", ips, err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(ips, []string{"192.0.2.42"}) {
				t.Fatalf("backup answer %v: %v", ips, err)
			}
			if _, err := p.lookupFixedDNS(ctx, "localhost", info, cfg); err != nil || backupCalls.Load() != 1 {
				t.Fatalf("backup result not cached: %v", err)
			}
		})
	}
}
