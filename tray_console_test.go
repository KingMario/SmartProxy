package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTrayConsoleSurvivesServiceRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, endpointName)
	var backend *httptest.Server
	var p *ProxyServer
	shutdown := func() {
		if backend != nil {
			backend.Close()
			backend = nil
			p.Stop()
			os.Remove(path)
		}
	}
	defer shutdown()
	control := func(_ context.Context, action string) error {
		shutdown()
		if action == "stop" {
			return nil
		}
		p = &ProxyServer{serviceMode: true, zeroConfig: true, configPath: filepath.Join(dir, "config.json"), Config: Config{Port: 1080}}
		mux := http.NewServeMux()
		registerAPI(mux, p)
		backend = httptest.NewUnstartedServer(nil)
		e := consoleEndpoint{backend.Listener.Addr().(*net.TCPAddr).Port, rand.Text()}
		backend.Config.Handler = serviceAPI(e, mux)
		backend.Start()
		return writeEndpoint(path, e)
	}
	e, closeTray, err := startTrayConsole(dir, control)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTray()
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	login, err := consoleLogin(e)
	if err != nil {
		t.Fatal(err)
	}
	_, ticket, _ := strings.Cut(login, "#ticket=")
	token := ""
	call := func(method, path string, code int) string {
		t.Helper()
		req, _ := http.NewRequest(method, e.base()+path, nil)
		if path == "/api/route-traces" || path == "/api/quality" || path == "/api/dns-cache" {
			req.Header.Set("X-SmartProxy-Observe", "1")
		}
		if path == "/service/session" {
			req.Header.Set("X-SmartProxy-Ticket", ticket)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != code {
			t.Fatalf("%s %d %s", path, res.StatusCode, data)
		}
		return string(data)
	}
	status := func(running bool) {
		t.Helper()
		var s struct{ ServiceMode, Running, SocksRunning bool }
		if json.Unmarshal([]byte(call("GET", "/api/status", 200)), &s) != nil || !s.ServiceMode || s.Running != running || s.SocksRunning {
			t.Fatalf("status %+v", s)
		}
	}
	call("GET", "/", 200)
	call("POST", "/api/start", 403)
	token = call("POST", "/service/session", 200)
	call("GET", "/api/start", 405)
	status(false)
	call("GET", "/api/config", 503)
	call("POST", "/api/start", 204)
	status(true)
	call("GET", "/api/config", 200)
	rec := newRouteRecorder(time.Now())
	p.quality.add(qualitySample{recorder: rec, at: time.Now(), key: qualityKey{Target: "example.test:443"}})
	if !strings.Contains(call("GET", "/api/route-traces", 200), rec.id) {
		t.Fatal("missing service trace")
	}
	call("DELETE", "/api/route-traces", 405)
	resolver := p.dnsResolver()
	resolver.mu.Lock()
	resolver.cache[dnsCacheKey{host: "cache.test"}] = dnsCacheEntry{ips: []string{"192.0.2.1"}, expires: time.Now().Add(time.Minute)}
	resolver.mu.Unlock()
	if !strings.Contains(call("GET", "/api/dns-cache", 200), "cache.test") {
		t.Fatal("missing DNS cache")
	}
	call("DELETE", "/api/dns-cache", 200)
	if strings.TrimSpace(call("GET", "/api/dns-cache", 200)) != "[]" || !strings.Contains(call("GET", "/api/route-traces", 200), rec.id) {
		t.Fatal("unexpected cache clear scope")
	}
	call("DELETE", "/api/quality", 200)
	if strings.TrimSpace(call("GET", "/api/route-traces", 200)) != "[]" {
		t.Fatal("service trace retained")
	}
	before, _ := readConsole(dir)
	call("POST", "/api/restart", 204)
	after, _ := readConsole(dir)
	if before.Key == after.Key {
		t.Fatal("service did not rotate")
	}
	status(true)
	call("POST", "/api/stop", 204)
	status(false)
	call("GET", "/", 200)
	call("POST", "/api/start", 204)
	status(true)
}

func TestServiceSOCKSChange(t *testing.T) {
	dir := t.TempDir()
	p := &ProxyServer{serviceMode: true, zeroConfig: true, configPath: filepath.Join(dir, "config.json"), Config: Config{Port: 1080}}
	defer p.Stop()
	mux := http.NewServeMux()
	registerAPI(mux, p)
	save := func(port int, enabled bool, want int) {
		t.Helper()
		body, _ := json.Marshal(Config{Port: port, AutoStart: enabled})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/config", strings.NewReader(string(body))))
		if w.Code != want {
			t.Fatalf("save %d: %s", w.Code, w.Body.String())
		}
	}
	reserve := func() (net.Listener, int) {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return ln, ln.Addr().(*net.TCPAddr).Port
	}
	ln, port := reserve()
	ln.Close()
	save(port, true, 200)
	original := p.listener
	if !p.IsRunning() || original == nil {
		t.Fatal("not started")
	}
	save(port, true, 200)
	busy, next := reserve()
	defer busy.Close()
	save(next, true, 409)
	if p.listener != original || p.Config.Port != port {
		t.Fatal("lost original listener")
	}
	busy.Close()
	p.configPath = dir
	save(next, true, 500)
	if p.listener != original {
		t.Fatal("save failure changed listener")
	}
	p.configPath = filepath.Join(dir, "config.json")
	save(next, true, 200)
	if p.listener == original || !p.IsRunning() {
		t.Fatal("port not switched")
	}
	save(next, false, 200)
	if p.IsRunning() || p.listener != nil {
		t.Fatal("not stopped")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/start", nil))
	if w.Code != 404 {
		t.Fatal("daemon should not expose lifecycle controls")
	}
}
