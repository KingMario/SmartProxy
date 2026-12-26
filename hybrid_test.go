package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func hybridFixture() (*ProxyServer, *networkEpoch) {
	p := &ProxyServer{zeroConfig: true, GFWDomains: map[string]bool{"listed.test": true}}
	h := newRouteHistory("")
	p.quality.history = h
	e := &networkEpoch{id: "home", physical: "wifi", hardware: []string{"wifi", "ethernet"}, profiles: []adapterProfile{{"wifi", "Wi-Fi"}, {"ethernet", "Ethernet"}, {"company", "VPN / tunnel"}, {"vm", "Virtual"}, {"tunnel", "Other"}}, privateNames: &privateDNSNames{}, choices: &exitCache{}}
	e.paths = discoverPaths("wifi", macRoutes("default 192.168.0.1 UGSc wifi\ndefault 192.168.0.2 UGSc ethernet\n0/1 link#14 UCS tunnel\n128.0/1 link#14 UCS tunnel\n10/8 link#15 UCS company\ndefault 192.168.139.1 UGSc vm\n203.0.113.4 192.168.0.1 UGHS wifi"))
	h.current.Store(e)
	return p, e
}
func TestHybridPolicy(t *testing.T) {
	p, e := hybridFixture()
	for _, tc := range []struct {
		host, rule string
		names      []string
		fallback   bool
	}{
		{"store.test", "Default", []string{"wifi", "ethernet", "tunnel"}, false},
		{"X.LISTED.test.", "GFW", []string{"tunnel"}, true},
		{"unlisted.test", "Default", []string{"wifi", "ethernet", "tunnel"}, false},
		{"203.0.113.4", "VPN protection", nil, false}, {"10.1.1.1", "System", nil, false}, {"printer.local", "System", nil, false},
	} {
		r := p.routeWithRules(tc.host, e)
		if r.rule != tc.rule || !slices.Equal(r.exits, tc.names) || r.fallback != tc.fallback {
			t.Fatal(tc.host, r)
		}
	}
	p.Config.InterfaceRules = []InterfaceRule{{"listed.test", "@physical", false}, {"sub.listed.test", "@vpn", false}, {"app.test", "pin", false}}
	if r := p.routeWithRules("listed.test", e); r.iface != "wifi" || r.rule != manualRule {
		t.Fatal(r)
	}
	if r := p.routeWithRules("sub.listed.test", e); r.fallback || !slices.Equal(r.exits, []string{"tunnel"}) {
		t.Fatal(r)
	}
	if r := p.routeWithRules("app.test", e); r.iface != "pin" {
		t.Fatal(r)
	}
	e.paths.public = nil
	if r := p.routeWithRules("sub.listed.test", e); r.exits == nil || r.fallback {
		t.Fatal("VPN-only must fail closed", r)
	}
	p.Config.InterfaceRules = nil
	if r := p.routeWithRules("listed.test", e); !r.fallback {
		t.Fatal("missing system fallback")
	}
}

func TestHybridRaceAndCache(t *testing.T) {
	p, e := hybridFixture()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	k := qualityKey{Target: "shop.test:443", Entry: "HTTP", Rule: "Default"}
	var first, second atomic.Int32
	started := make(chan struct{})
	late, peer := net.Pipe()
	defer peer.Close()
	dial := func(ctx context.Context, n string, tr *dialTrace) (net.Conn, error) {
		if n == "wifi" {
			if first.Add(1) == 1 {
				close(started)
				<-ctx.Done()
				return late, nil
			}
		} else {
			second.Add(1)
			select {
			case <-started:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		a, b := net.Pipe()
		b.Close()
		return a, nil
	}
	run := func(d exitDial) exitResult {
		return p.compete(ctx, k, []string{"wifi", "tunnel"}, dialTrace{epoch: e}, d, func(exitResult) {})
	}
	const count = 20
	results := make(chan exitResult, count)
	for range count {
		go func() { results <- run(dial) }()
	}
	for range count {
		r := <-results
		if r.err != nil || r.trace.route != "tunnel" {
			t.Fatal(r)
		}
		r.conn.Close()
	}
	if first.Load() != 1 || second.Load() != count {
		t.Fatal("duplicate cold races", first.Load(), second.Load())
	}
	peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("late winner leaked", err)
	}
	r := run(func(ctx context.Context, n string, tr *dialTrace) (net.Conn, error) {
		if n == "tunnel" {
			return nil, errors.New("gone")
		}
		return dial(ctx, n, tr)
	})
	if r.err != nil || r.trace.route != "wifi" {
		t.Fatal("stale cache", r)
	}
	r.conn.Close()
	e.choices.entries[k].until = time.Now().Add(-time.Second)
	both := make(chan struct{}, 2)
	r = run(func(ctx context.Context, n string, tr *dialTrace) (net.Conn, error) {
		both <- struct{}{}
		return nil, errors.New("offline")
	})
	if r.err == nil || len(both) != 2 || len(e.choices.entries) != 0 {
		t.Fatal("expired", r)
	}
}

func TestHybridCacheIsolation(t *testing.T) {
	_, e := hybridFixture()
	k := qualityKey{Target: "example.test:443", Entry: "HTTP", Rule: "Default"}
	cache := e.choices
	leader, _, _ := cache.acquire(t.Context(), k)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := cache.acquire(ctx, k); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	cache.clear()
	cache.publish(k, leader, "wifi", nil)
	if len(cache.entries) != 0 {
		t.Fatal("stale write")
	}
	for i := 0; i < exitLimit+10; i++ {
		key := k
		key.Target = netip.AddrFrom4([4]byte{1, 1, byte(i >> 8), byte(i)}).String()
		v, owner, err := cache.acquire(t.Context(), key)
		if !owner || err != nil {
			t.Fatal(i, err)
		}
		cache.publish(key, v, "wifi", nil)
	}
	if len(cache.entries) > exitLimit {
		t.Fatal("unbounded")
	}
}

func TestHybridTLSAndHistoryClear(t *testing.T) {
	p, e := hybridFixture()
	h := p.quality.history
	h.path = filepath.Join(t.TempDir(), "history")
	now := time.Now()
	k := qualityKey{Target: "site.test:443", Entry: "SOCKS5", Rule: "Default"}
	old, _, _ := e.choices.acquire(t.Context(), k)
	e.choices.publish(k, old, "wifi", nil)
	primary := k
	primary.Route = "wifi"
	idx := historyIndex{historyKey{e.id, primary}, now.Unix() / 3600}
	h.buckets[idx] = historyStats{Success: 2, Attempts: 2}
	h.observeTLS(e, idx, tlsFailed, now.Add(-time.Second))
	h.observeTLS(e, idx, tlsFailed, now)
	var calls atomic.Int32
	result := p.compete(t.Context(), k, []string{"wifi", "tunnel"}, dialTrace{epoch: e}, func(_ context.Context, name string, _ *dialTrace) (net.Conn, error) {
		calls.Add(1)
		if name != "tunnel" {
			return nil, errors.New("TLS-degraded path tried first")
		}
		a, b := net.Pipe()
		b.Close()
		return a, nil
	}, func(exitResult) {})
	if result.err != nil || result.trace.route != "tunnel" || calls.Load() != 1 {
		t.Fatal(result, calls.Load())
	}
	result.conn.Close()
	if err := h.clear(); err != nil {
		t.Fatal(err)
	}
	if h.epoch().choices == e.choices {
		t.Fatal("route cache survived history clear")
	}
}

func TestHybridNoRouteAndLoop(t *testing.T) {
	p, e := hybridFixture()
	e.paths = routeTopology{}
	p.Config.InterfaceRules = []InterfaceRule{{"locked.test", "@vpn", false}}
	r := p.routeWithRules("locked.test", e)
	if _, err := p.dialHybrid("HTTP", "locked.test", "locked.test:443", r, &dialTrace{epoch: e}, time.Now()); err == nil {
		t.Fatal("missing VPN silently fell back")
	}
	p.Config.Hybrid = hybridSettings{UseUpstream: true, Upstream: "127.0.0.1:17890"}
	r = p.routeWithRules("listed.test", e)
	if _, err := p.dialHybrid("HTTP", "listed.test", "listed.test:443", r, &dialTrace{epoch: e}, time.Now()); !errors.Is(err, errProxyLoop) {
		t.Fatal(err)
	}
}

func TestHybridListRetainsLastGood(t *testing.T) {
	p, e := hybridFixture()
	p.Config.GFWIface = "retired"
	path := filepath.Join(t.TempDir(), "list")
	valid := []byte(base64.StdEncoding.EncodeToString([]byte("[AutoProxy 0.2.9]\n||site.test^\n")))
	var calls atomic.Int32
	err := p.updateFromExits(t.Context(), path, func(ctx context.Context, n string) ([]byte, error) {
		calls.Add(1)
		if n == "tunnel" {
			return valid, nil
		}
		return nil, errors.New("unreachable")
	})
	if err != nil || !p.isGFWDomain("www.site.test") {
		t.Fatal(err)
	}
	err = p.updateFromExits(t.Context(), path, func(ctx context.Context, n string) ([]byte, error) {
		if !slices.Contains(e.candidates(false), n) || n == "retired" {
			t.Errorf("wrong interface %s", n)
		}
		return nil, errors.New("offline")
	})
	data, _ := os.ReadFile(path)
	if err == nil || !bytes.Equal(data, valid) || !p.isGFWDomain("site.test") {
		t.Fatal("lost last good")
	}
	if len(parseDomains(bundledList)) < 100 {
		t.Fatal("missing embedded data")
	}
}

func TestHybridSystemFallbackAndPrivateDNS(t *testing.T) {
	p, e := hybridFixture()
	e.paths.public = nil
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	var lookups int
	p.dnsResolver().systemLookup = func(context.Context, string) ([]net.IPAddr, error) {
		lookups++
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	for _, entry := range []string{"SOCKS5", "HTTP"} {
		trace := dialTrace{epoch: e}
		conn, err := p.dialHybrid(entry, "private.test", "private.test:"+port, p.routeWithRules("private.test", e), &trace, time.Now())
		if err != nil || trace.route != "System" {
			t.Fatal(err, trace)
		}
		conn.Close()
	}
	if lookups != 2 || !e.privateNames.known("private.test", false) {
		t.Fatal("missing private guard")
	}
	e.paths = routeTopology{}
	trace := dialTrace{epoch: e}
	conn, err := p.dialHybrid("HTTP", "listed.test", "listed.test:"+port, p.routeWithRules("listed.test", e), &trace, time.Now())
	if err != nil || trace.route != "System" {
		t.Fatal(err, trace)
	}
	conn.Close()
}

func TestHybridSettingsAndLicense(t *testing.T) {
	p, _ := hybridFixture()
	p.configPath = filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p.configPath, []byte(`{"gfwIface":"old","gfwProxy":"localhost:8888","defaultDNS":"ignored","companyDomains":["old.test"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.loadConfig(); err != nil || p.Config.Hybrid.UseDNS || p.Config.Hybrid.UseUpstream || p.Config.Hybrid.FixedHTTP {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerAPI(mux, p)
	for _, item := range []struct{ url, contains string }{{"/licenses/gfwlist.txt", string(bundledList[:40])}, {"/licenses/LGPL-2.1.txt", "GNU LESSER GENERAL PUBLIC LICENSE"}} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", item.url, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), item.contains) {
			t.Fatal(item.url)
		}
	}
	for _, item := range []struct {
		body string
		code int
	}{
		{`{"hybrid":{"useUpstream":true,"upstream":"127.0.0.1:17890"}}`, 400},
		{`{"hybrid":{"useDNS":true,"default":{"endpoint":"https://dns.test"}}}`, 400},
		{`{"port":1080,"hybrid":{"useDNS":true,"default":{"endpoint":"https://dns.test/query","bootstrap":["192.0.2.1"]},"useUpstream":true,"upstream":"localhost:8888"}}`, 200},
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/config", strings.NewReader(item.body)))
		if w.Code != item.code {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	p.Config = Config{}
	if err := p.loadConfig(); err != nil || !p.Config.Hybrid.UseDNS || p.Config.Hybrid.Upstream != "localhost:8888" {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/config", strings.NewReader(`{"hybrid":{"default":{"bootstrap":["broken"]}}}`)))
	if w.Code != 400 || p.Config.Hybrid.Default.Bootstrap[0] != "192.0.2.1" {
		t.Fatal("rejected edit leaked into active DNS settings")
	}
	data, _ := os.ReadFile(p.configPath)
	if !bytes.Contains(data, []byte("old.test")) {
		t.Fatal("lost dormant configuration")
	}
}
