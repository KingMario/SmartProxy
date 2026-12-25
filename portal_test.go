package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPortalDetection(t *testing.T) {
	for _, tt := range []struct {
		code                 int
		body, location, want string
	}{
		{200, "expected\n", "", portalOnline},
		{200, "unrelated", "", portalUnknown},
		{200, "<FORM><input>", "", portalRequired},
		{511, "", "", portalRequired},
		{302, "", "https://login.example/session?token=secret", portalRequired},
		{302, "", "http://localhost/", portalUnknown},
		{503, "", "", portalUnknown},
	} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) > 1 || r.Method != "GET" || r.Header.Get("Cookie") != "" {
				t.Error("unexpected probe")
			}
			if tt.location != "" {
				w.Header().Set("Location", tt.location)
			}
			w.WriteHeader(tt.code)
			w.Write([]byte(tt.body))
		}))
		u, _ := url.Parse(srv.URL)
		c := portalCheck{u, "expected"}
		r := c.run(context.Background(), srv.Client().Transport)
		srv.Close()
		if calls.Load() != 1 || r.state != tt.want || strings.Contains(r.host, "secret") {
			t.Errorf("%+v got %+v", tt, r)
		}
		if c.run(context.Background(), srv.Client().Transport).state != portalUnknown {
			t.Error("offline became captive")
		}
	}
}

func TestPortalCAPPORT(t *testing.T) {
	for _, v := range []string{"http://portal.example", "https://user@portal.example", "https://127.0.0.1", "https://portal.example:1234", "file:///test"} {
		if capportCheck(v).endpoint != nil {
			t.Fatal(v)
		}
	}
	apiURL := "https://api.example/status"
	for _, v := range []string{apiURL + "\n", "0x" + hex.EncodeToString([]byte(apiURL))} {
		if got := dhcpPortalCheck(v); got.endpoint == nil || got.endpoint.String() != apiURL {
			t.Fatal("DHCP option decoding")
		}
	}
	c := capportCheck(apiURL)
	for body, want := range map[string]string{
		"{\"captive\":true,\"user-portal-url\":\"https://login.example/?token=secret\"}": portalRequired,
		"{\"captive\":false}": portalOnline,
		"{}":                  portalUnknown, "<html>": portalUnknown, strings.Repeat(" ", 16385) + "{\"captive\":false}": portalUnknown,
	} {
		w := httptest.NewRecorder()
		w.WriteString(body)
		r := c.classify(w.Result())
		if r.state != want || (want == portalRequired && r.host != "login.example") {
			t.Errorf("got %+v want %s", r, want)
		}
	}
}

func portalFixture() (*ProxyServer, *networkEpoch) {
	p := &ProxyServer{zeroConfig: true, portalWake: make(chan struct{}, 1)}
	e := &networkEpoch{id: "one", physical: "wifi", portal: &portalState{state: portalUnknown}}
	p.quality.history = newRouteHistory("")
	p.quality.history.current.Store(e)
	return p, e
}

func TestPortalPassiveAndExpiry(t *testing.T) {
	p, e := portalFixture()
	now := time.Now()
	s := e.portal
	if s.observe("a.first.com", "login.example", false, now) || s.observe("b.first.com", "login.example", false, now) {
		t.Fatal("weak signal")
	}

	var out bytes.Buffer
	w := portalHeaderWriter{dst: &out, state: s, host: "second.org", wake: p.requestPortalCheck}
	raw := "HTTP/1.1 302 Found\r\nLocation: //login.example/path?code=secret\r\n\r\nbody"
	for i := range raw {
		w.Write([]byte{raw[i]})
	}
	if out.String() != raw || len(p.portalWake) != 1 || !e.protects("LOGIN.EXAMPLE.") || e.protects("other.example") {
		t.Fatal("wrong scope or relay")
	}
	s.observe("login.example", "auth.example", false, now)
	if !e.protects("auth.example") {
		t.Fatal("lost redirect")
	}
	data, _ := json.Marshal(p.portalView())
	if strings.Contains(string(data), "example") || strings.Contains(string(data), "secret") {
		t.Fatal("portal identity exposed")
	}
	s.apply(portalResult{state: portalUnknown}, now)
	if !e.protects("login.example") || s.status(now.Add(portalTTL+time.Second)) != portalUnknown {
		t.Fatal("expiry")
	}
	s.apply(portalResult{state: portalOnline}, now)
	if e.protects("login.example") || len(s.hosts) != 0 {
		t.Fatal("pin retained")
	}
}

func TestPortalQuarantine(t *testing.T) {
	p, e := portalFixture()
	q := &p.quality
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	k := qualityKey{Target: "first.example:80", Entry: "HTTP"}
	d := dialTrace{epoch: e, route: e.physical}
	m := q.record(time.Now(), k, d, a, nil)
	w := portalHeaderWriter{dst: &bytes.Buffer{}, state: e.portal, host: "first.example", wake: p.requestPortalCheck, publish: m.publishHTTP}
	w.Write([]byte("HTTP/1.1 511 Network Authentication Required\r\n\r\n"))
	m.publishHTTP()
	q.record(time.Now(), k, d, nil, context.DeadlineExceeded)
	if len(q.samples) != 0 || len(q.history.buckets) != 0 || !e.protects("first.example") {
		t.Fatal("learned captive path")
	}
	d.route = "vpn"
	q.record(time.Now(), k, d, a, nil)
	if len(q.samples) != 1 {
		t.Fatal("unrelated path suppressed")
	}
	var attempts int
	p.interfaceCache = newInterfaceCache(func(name string) (int, string, error) {
		attempts++
		if name != "wifi" {
			t.Error(name)
		}
		return 0, "", errors.New("gone")
	})
	for _, entry := range []string{"HTTP", "Fixed HTTP", "SOCKS5"} {
		if _, _, err := p.proxyDial(nil, entry)("first.example", k.Target); err == nil || !strings.Contains(err.Error(), "Captive portal") {
			t.Fatal(entry, err)
		}
	}
	if attempts != 3 || len(q.samples) != 1 {
		t.Fatal(attempts, len(q.samples))
	}
}

func TestPortalNormalHTTP(t *testing.T) {
	p, e := portalFixture()
	q := &p.quality
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	s := e.portal
	now := time.Now()
	if s.observe("first.example", "login.example", false, now.Add(-time.Minute)) || s.observe("second.example", "login.example", false, now) {
		t.Fatal("stale redirect")
	}
	m := q.record(now, qualityKey{Target: "first.example:80", Entry: "Fixed HTTP"}, dialTrace{epoch: e, route: e.physical}, a, nil)
	var out bytes.Buffer
	w := portalHeaderWriter{dst: &out, state: s, host: "first.example", wake: p.requestPortalCheck, publish: m.publishHTTP}
	raw := "HTTP/1.1 200 OK\r\n\r\nHTTP/1.1 511 fake\r\n"
	w.Write([]byte(raw))
	m.publishHTTP()
	if out.String() != raw || len(q.samples) != 1 || len(q.history.buckets) != 1 || e.protects("first.example") {
		t.Fatal("normal response lost or body interpreted as header")
	}
}

func TestPortalCheckAndNetworkChange(t *testing.T) {
	p, e := portalFixture()
	for _, authorized := range []bool{false, true, true} {
		r := httptest.NewRequest("POST", "http://127.0.0.1:8000/api/portal/check", nil)
		r.RemoteAddr = "127.0.0.1:1234"
		want := 403
		if authorized {
			r.Header.Set("X-SmartProxy-Observe", "1")
			want = 202
		}
		w := httptest.NewRecorder()
		p.handlePortalCheck(w, r)
		if w.Code != want {
			t.Fatal(w.Code)
		}
	}
	if len(p.portalWake) != 1 {
		t.Fatal("not coalesced")
	}
	started := make(chan string, 2)
	release := make(chan struct{})
	stop := p.startPortalMonitor(func(ctx context.Context, name string) portalResult {
		started <- name
		select {
		case <-release:
		case <-ctx.Done():
		}
		return portalResult{state: portalRequired, host: "login.example"}
	})
	defer stop()
	await := func(want string) {
		select {
		case name := <-started:
			if name != want {
				t.Fatal(name)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timeout")
		}
	}
	await("wifi")
	p.quality.history.current.Store(&networkEpoch{id: "two", physical: "lan", portal: &portalState{state: portalChecking}})
	p.requestPortalCheck()
	close(release)
	await("lan")
	if e.protects("login.example") {
		t.Fatal("stale result")
	}
}
