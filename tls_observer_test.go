package main

import (
	"crypto/tls"
	"golang.org/x/net/dns/dnsmessage"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testSOCKSProxy(t *testing.T, p *ProxyServer) string {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		c, err := l.Accept()
		if err == nil {
			p.handleConnection(c)
		}
	}()
	return "socks5://" + l.Addr().String()
}

func TestTunnelRealTLS(t *testing.T) {
	for _, ver := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		for _, entry := range []string{"HTTP", "SOCKS5"} {
			t.Run(entry+tls.VersionName(ver), func(t *testing.T) {
				server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "delivered") }))
				server.TLS = &tls.Config{MinVersion: ver, MaxVersion: ver}
				server.StartTLS()
				defer server.Close()
				p := new(ProxyServer)
				h := testHistory(t)
				h.current.Store(&networkEpoch{id: "0123456789abcdef"})
				p.quality.history = h
				var addr string
				if entry == "SOCKS5" {
					addr = testSOCKSProxy(t, p)
				} else {
					addr = testHTTPProxy(t, p, false)
				}
				u, _ := url.Parse(addr)
				tr := server.Client().Transport.(*http.Transport).Clone()
				tr.Proxy = http.ProxyURL(u)
				defer tr.CloseIdleConnections()
				client := http.Client{Transport: tr, Timeout: 4 * time.Second}
				resp, err := client.Get(server.URL)
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil || string(body) != "delivered" {
					t.Fatal(err, string(body))
				}
				now := time.Now()
				live := p.quality.snapshot(now)
				hist := h.view(now, "").Rows
				if len(live) != 1 || live[0].TLSLikely != 1 || live[0].TLSFailed != 0 || len(hist) != 1 || hist[0].TLSLikely != 1 || hist[0].Entry != entry {
					t.Fatalf("live=%+v history=%+v", live, hist)
				}
			})
		}
	}
}

func TestTLSFragmentedAndInconclusive(t *testing.T) {
	hello := append([]byte{22, 3, 1, 0, 42, 1, 0, 0, 38}, make([]byte, 38)...)
	reply := append([]byte(nil), hello...)
	reply[5] = 2
	alert := []byte{21, 3, 3, 0, 2, 2, 40}
	app := []byte{23, 3, 3, 0, 3, 1, 2, 3}
	for _, name := range []string{"fatal", "eof", "client-cancel", "client-alert", "plaintext", "partial", "encrypted-alert", "exchange"} {
		t.Run(name, func(t *testing.T) {
			var got, want int32
			o := tlsObserver{report: func(result int32) {
				if got != 0 {
					t.Fatal("duplicate result")
				}
				got = result
			}}
			if name == "plaintext" {
				o.feed(true, []byte("GET / HTTP/1.1"), false)
			}
			for _, b := range hello {
				o.feed(true, []byte{b}, false)
			}
			switch name {
			case "fatal":
				o.feed(false, alert[:5], false)
				o.feed(false, alert[5:], false)
				want = tlsFailed
			case "eof":
				want = tlsFailed
			case "client-alert":
				o.feed(true, alert, false)
			case "client-cancel":
				o.feed(true, nil, true)
			case "partial":
				o.feed(false, reply[:3], false)
			case "encrypted-alert":
				o.feed(false, reply, false)
				o.feed(true, app, false)
				o.feed(false, app, false)
			case "exchange":
				o.feed(false, reply, false)
				o.feed(true, append(app, app...), false)
				o.feed(false, app, false)
				want = tlsLikely
			}
			o.feed(false, nil, true)
			if got != want {
				t.Fatalf("got %d want %d", got, want)
			}
		})
	}
}

func TestTLSRoutingPersistenceAndRecovery(t *testing.T) {
	now := time.Now().Truncate(time.Hour).Add(2 * time.Minute)
	h := testHistory(t)
	e := &networkEpoch{id: strings.Repeat("a", 16), profiles: []adapterProfile{{"Wi-Fi", "Wi-Fi"}, {"vpn", "VPN / tunnel"}}}
	h.current.Store(e)
	key := historySample(now).key
	route := outboundRoute{rule: "Default", iface: "Wi-Fi", alternative: "vpn"}
	prefer := func(at time.Time, k qualityKey) bool { _, yes := h.chooseAlternative(e, at, k, route); return yes }
	observe := func(at time.Time, iface string, outcome int32) {
		s := historySample(at)
		s.key.Route = iface
		h.learn(e, s)
		h.observeTLS(e, historyIndex{historyKey{e.id, s.key}, at.Unix() / 3600}, outcome, at)
	}
	observe(now.Add(-3*time.Minute), "Wi-Fi", tlsFailed)
	if prefer(now, key) {
		t.Fatal("one failure changed route")
	}
	observe(now.Add(-time.Minute), "Wi-Fi", tlsFailed)
	if !prefer(now, key) {
		t.Fatal("did not try alternative across hour boundary")
	}
	if err := h.flush(now); err != nil {
		t.Fatal(err)
	}
	h = newRouteHistory(h.path)
	if err := h.load(now); err != nil {
		t.Fatal(err)
	}
	h.current.Store(e)
	other := key
	other.Entry = "SOCKS5"
	if !prefer(now, key) || prefer(now, other) || prefer(now.Add(11*time.Minute), key) {
		t.Fatal("wrong persistence, isolation or expiry")
	}
	rows := h.view(now, "").Rows
	if len(rows) != 1 || rows[0].TLSFailed != 2 || rows[0].Success != 2 {
		t.Fatal(rows)
	}
	observe(now, "Wi-Fi", tlsLikely)
	if prefer(now, key) {
		t.Fatal("recovery ignored")
	}
	observe(now.Add(time.Second), "Wi-Fi", tlsFailed)
	if prefer(now.Add(time.Second), key) {
		t.Fatal("stale failure after recovery")
	}
	observe(now.Add(2*time.Second), "Wi-Fi", tlsFailed)
	observe(now.Add(3*time.Second), "vpn", tlsFailed)
	observe(now.Add(4*time.Second), "vpn", tlsFailed)
	if prefer(now.Add(5*time.Second), key) {
		t.Fatal("both paths degraded")
	}
}

// Real CONNECT and TLS handshakes through two logical routes backed by
// loopback. The origin rejects the first two handshakes before HTTP.
func TestTLSFailureChangesNextTunnelOnly(t *testing.T) {
	var hits atomic.Int32
	origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(204) }))
	origin.Config.ErrorLog = log.New(io.Discard, "", 0)
	origin.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	origin.StartTLS()
	defer origin.Close()
	dns := testDNSServer(t, func(q *dnsmessage.Message) *dnsmessage.Message { return testDNSAnswer(q, [4]byte{127, 0, 0, 1}, 60) })
	loop := loopbackInfo(t)
	p := &ProxyServer{Config: Config{DefaultIface: "primary", AutoAlternative: "backup", DefaultDNS: dns.URL}}
	p.interfaceCache = newInterfaceCache(func(name string) (int, string, error) { return loop.index, loop.ip, nil })
	p.dnsResolver().newClient = func(_ string, _ []string, info interfaceInfo) *http.Client { return dns.Client() }
	h := testHistory(t)
	h.current.Store(&networkEpoch{id: "0123456789abcdef", profiles: []adapterProfile{{"primary", "Wi-Fi"}, {"backup", "Ethernet"}}})
	p.quality.history = h
	proxy, _ := url.Parse(testHTTPProxy(t, p, false))
	_, port, _ := net.SplitHostPort(origin.Listener.Addr().String())
	for i := 0; i < 3; i++ {
		tr := origin.Client().Transport.(*http.Transport).Clone()
		tr.Proxy = http.ProxyURL(proxy)
		tr.TLSClientConfig.ServerName = "127.0.0.1"
		if i < 2 {
			tr.TLSClientConfig.MaxVersion = tls.VersionTLS12
		}
		c := http.Client{Transport: tr, Timeout: 4 * time.Second}
		resp, err := c.Get("https://service.test:" + port)
		if resp != nil {
			resp.Body.Close()
		}
		tr.CloseIdleConnections()
		if i < 2 && err == nil {
			t.Fatal("expected incompatible TLS versions")
		}
		if i == 2 && err != nil {
			t.Fatal(err)
		}
	}
	rows := h.view(time.Now(), "").Rows
	if len(rows) != 2 || hits.Load() != 1 {
		t.Fatalf("hits=%d rows=%+v", hits.Load(), rows)
	}
	for _, r := range rows {
		if r.Route == "primary" && r.TLSFailed == 2 && r.Attempts == 2 {
			continue
		}
		if r.Route == "backup" && r.TLSLikely == 1 && r.Attempts == 1 {
			continue
		}
		t.Fatalf("unexpected route %+v", r)
	}
}
