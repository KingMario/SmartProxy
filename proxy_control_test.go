package main

import (
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func testProxyControl(t *testing.T) (*proxyControl, *proxySettings) {
	t.Helper()
	now := proxySettings{HTTP: webProxy{true, "original.test:9876", 0}, Flags: 11}
	local := proxySettings{HTTP: webProxy{true, "127.0.0.1:17890", 0}, Flags: 3}
	platform := proxyPlatform{
		local: local,
		scope: func() (string, error) { return "user", nil },
		read:  func(string) (proxySettings, error) { return now, nil },
		write: func(_ string, from, to proxySettings) error {
			if now != from {
				return errProxyChanged
			}
			now = to
			return nil
		},
	}
	return &proxyControl{path: filepath.Join(t.TempDir(), "proxy.json"), osProxy: platform}, &now
}

func TestProxyControlLifecycle(t *testing.T) {
	m, current := testProxyControl(t)
	before := *current
	if err := m.start(); err != nil || *current != before || m.lease.Enabled {
		t.Fatal(err)
	}
	if err := m.enable(); err != nil || !m.view().Active {
		t.Fatal(err)
	}
	if err := m.quit(); err != nil || *current != before {
		t.Fatal(err)
	}
	m = &proxyControl{path: m.path, osProxy: m.osProxy}
	if err := m.start(); err != nil || !m.view().Active {
		t.Fatal(err)
	}
	// A forced replacement must not lose the original settings.
	m = &proxyControl{path: m.path, osProxy: m.osProxy}
	if err := m.start(); err != nil || !m.view().Active {
		t.Fatal(err)
	}
	if err := m.restore(false); err != nil || *current != before {
		t.Fatal(err)
	}
	if err := m.start(); err != nil || m.lease.Enabled || *current != before {
		t.Fatal(err)
	}
}

func TestProxyControlAdoptManual(t *testing.T) {
	m, current := testProxyControl(t)
	*current = m.osProxy.local
	current.Flags = 11
	if err := m.enable(); err != nil {
		t.Fatal(err)
	}
	if err := m.quit(); err != nil || current.HTTP.Enabled || current.Flags != 9 {
		t.Fatal(err, current)
	}
}

func TestProxyControlExternalAndFailedWrites(t *testing.T) {
	m, current := testProxyControl(t)
	before := *current
	m.osProxy.write = func(string, proxySettings, proxySettings) error { return errProxyWrite }
	if m.enable() != errProxyWrite || m.lease.Enabled || *current != before {
		t.Fatal("failed write lost settings")
	}
	m, current = testProxyControl(t)
	m.osProxy.local.HTTPS = webProxy{true, localProxyHost, 17890}
	if err := m.enable(); err != nil {
		t.Fatal(err)
	}
	other := webProxy{true, "elsewhere.test", 456}
	current.HTTP = other
	if err := m.quit(); !errors.Is(err, errProxyChanged) || current.HTTP != other || current.HTTPS.Enabled || m.lease.Enabled {
		t.Fatal(err, current)
	}
	m, current = testProxyControl(t)
	m.path = filepath.Join(m.path, "missing", "file")
	if m.enable() != errProxySave || *current != before {
		t.Fatal("write without backup")
	}
}

func TestProxyControlLocalAPI(t *testing.T) {
	m, current := testProxyControl(t)
	for _, tc := range []struct {
		origin, header string
		code           int
	}{
		{"http://outside.test", "1", 403}, {"http://127.0.0.1:9000", "", 403}, {"http://127.0.0.1:9000", "1", 200},
	} {
		req := httptest.NewRequest("POST", "http://127.0.0.1:9000/api/system-proxy", strings.NewReader(`{"enabled":true}`))
		req.RemoteAddr = "127.0.0.1:5042"
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("X-SmartProxy-Observe", tc.header)
		w := httptest.NewRecorder()
		m.ServeHTTP(w, req)
		if w.Code != tc.code || (*current == m.osProxy.local) != (tc.code == 200) || strings.Contains(w.Body.String(), "original.test") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestProxyNetworkServiceAndRollback(t *testing.T) {
	previous := "Enabled: No\nServer: \nPort: 0\nAuthenticated Proxy Enabled: 0"
	actual := previous
	run := networkSetup(func(args ...string) (string, error) {
		switch args[0] {
		case "-listnetworkserviceorder":
			return "(*) Disabled\n(Hardware Port: USB, Device: en4)\n(1) Tunnel\n(Hardware Port: Tunnel, Device: utun1)\n(2) Office Wi-Fi\n(Hardware Port: Wi-Fi, Device: en0)", nil
		case "-getproxybypassdomains":
			return "There aren't any bypass domains set on Office Wi-Fi.", nil
		case "-getwebproxy":
			return actual, nil
		case "-getsecurewebproxy":
			return previous, nil
		case "-setwebproxy":
			actual = "Enabled: Yes\nServer: 127.0.0.1\nPort: 17890\nAuthenticated Proxy Enabled: 0"
			return "", nil
		case "-setsecurewebproxy":
			return "", errProxyWrite
		case "-setwebproxystate":
			actual = previous
			return "", nil
		case "-setsecurewebproxystate":
			return "", nil
		}
		t.Fatal(args)
		return "", nil
	})
	scope, err := run.physicalService([]string{"en4", "en0"})
	if err != nil || scope != "Office Wi-Fi" {
		t.Fatal(scope, err)
	}
	local := webProxy{true, localProxyHost, 17890}
	if err := run.write(scope, proxySettings{}, proxySettings{HTTP: local, HTTPS: local}); err == nil || actual != previous {
		t.Fatal("rollback failed", err)
	}
}

func TestProxyControlDelayedNetwork(t *testing.T) {
	m, current := testProxyControl(t)
	m.lease.Enabled = true
	m.retryOffline()
	if *current != m.osProxy.local {
		t.Fatal("startup did not acquire service")
	}
	if err := m.quit(); err != nil {
		t.Fatal(err)
	}
	m.retryOffline()
	if *current == m.osProxy.local {
		t.Fatal("retry after exit")
	}
}

func TestProxyWatchLifecycle(t *testing.T) {
	m, _ := testProxyControl(t)
	starts, stops := 0, 0
	m.osProxy.watch = func() func() { starts++; return func() { stops++ } }
	m.osProxy.effective = func(v *proxyView) { v.Scope = "utun8"; v.Active = false }
	if err := m.start(); err != nil || starts != 0 {
		t.Fatal(err)
	}
	set := func(value string) {
		r := httptest.NewRequest("POST", "http://127.0.0.1:9000/api/system-proxy", strings.NewReader(`{"enabled":`+value+`}`))
		r.RemoteAddr = "127.0.0.1:9001"
		r.Header.Set("Origin", "http://"+r.Host)
		r.Header.Set("X-SmartProxy-Observe", "1")
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"active":false,"scope":"utun8"`) {
			t.Fatal(w.Body.String())
		}
	}
	set("true")
	set("true")
	set("false")
	set("true")
	if starts != 2 || stops != 1 {
		t.Fatal(starts, stops)
	}
	if err := m.quit(); err != nil || stops != 2 {
		t.Fatal(err, stops)
	}
	next := &proxyControl{path: m.path, osProxy: m.osProxy}
	if err := next.start(); err != nil || starts != 3 {
		t.Fatal(err, starts)
	}
	if err := next.quit(); err != nil || stops != 3 {
		t.Fatal(err, stops)
	}
}
