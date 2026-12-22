package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func testHistory(t *testing.T) *routeHistory {
	t.Helper()
	return newRouteHistory(filepath.Join(t.TempDir(), "route-history.json"))
}
func historySample(at time.Time) qualitySample {
	return qualitySample{key: qualityKey{Target: "example.test:443", Entry: "HTTP", Route: "Wi-Fi", Rule: "Default"}, at: at, elapsed: 30 * time.Millisecond, tcp: 20 * time.Millisecond, dns: 10 * time.Millisecond, hasDNS: true, source: "192.0.2.193"}
}

func TestNetworkID(t *testing.T) {
	cfg := Config{DefaultDNS: "system"}
	a := networkID([]string{"Wi-Fi", "VPN"}, cfg)
	if a == "" || a != networkID([]string{"VPN", "Wi-Fi"}, cfg) || a == networkID([]string{"Wi-Fi"}, cfg) || networkID(nil, cfg) != "" {
		t.Fatal("unstable network ID")
	}
	cfg.DefaultDNS = "https://resolver.test/dns-query"
	if a == networkID([]string{"Wi-Fi", "VPN"}, cfg) {
		t.Fatal("missed DNS change")
	}
}

func TestHistoryEnvironmentAndRestart(t *testing.T) {
	h := testHistory(t)
	now := time.Now()
	a := &networkEpoch{id: networkID([]string{"private network A"}, Config{})}
	b := &networkEpoch{id: networkID([]string{"private network B"}, Config{})}
	h.current.Store(a)
	h.learn(a, historySample(now.Add(-2*time.Hour)))
	h.invalidate()
	if h.epoch() != nil {
		t.Fatal("learning during network change")
	}
	h.current.Store(b)
	h.learn(a, historySample(now))
	fail := historySample(now)
	fail.failure = "TCP"
	fail.timeout = true
	h.learn(b, fail)
	v := h.view(now, "")
	if len(v.Rows) != 1 || v.Rows[0].Success != 0 || v.Rows[0].Timeouts != 1 || v.Rows[0].Attempts != 1 {
		t.Fatal(v)
	}
	if err := h.flush(now); err != nil {
		t.Fatal(err)
	}
	h.current.Store(a)
	h.learn(a, historySample(now))
	if err := h.flush(now); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(h.path)
	if err != nil || bytes.Contains(data, []byte("private network")) || bytes.Contains(data, []byte("192.0.2.193")) {
		t.Fatal("unexpected persisted metadata", err)
	}
	restored := newRouteHistory(h.path)
	if err := restored.load(now); err != nil {
		t.Fatal(err)
	}
	restored.current.Store(a)
	v = restored.view(now, "")
	if len(v.Environments) != 2 || len(v.Rows) != 1 || v.Rows[0].Success != 2 || v.Rows[0].SetupTotal != 60*time.Millisecond || v.Rows[0].DNSCount != 2 || v.Rows[0].TCPTotal != 40*time.Millisecond || v.Rows[0].Stale {
		t.Fatal(v)
	}
	if r := restored.view(now, b.id); len(r.Rows) != 1 || r.Rows[0].Success != 0 {
		t.Fatal(r)
	}
}

func TestHistoryExpiry(t *testing.T) {
	now := time.Now().Truncate(time.Hour)
	h := testHistory(t)
	e := &networkEpoch{id: "0123456789abcdef"}
	h.current.Store(e)
	h.learn(e, historySample(now.Add(-historyTTL-time.Hour)))
	h.learn(e, historySample(now.Add(-historyFresh)))
	v := h.view(now, "")
	if len(v.Rows) != 1 || v.Rows[0].Attempts != 1 || !v.Rows[0].Stale {
		t.Fatal(v)
	}
	h.learn(e, historySample(now))
	v = h.view(now, "")
	if v.Rows[0].Attempts != 2 || v.Rows[0].Stale {
		t.Fatal(v)
	}
	if err := h.flush(now); err != nil {
		t.Fatal(err)
	}
	future := now.Add(historyTTL + time.Hour)
	restored := newRouteHistory(h.path)
	if err := restored.load(future); err != nil {
		t.Fatal(err)
	}
	if len(restored.view(future, e.id).Rows) != 0 {
		t.Fatal("restored expired history")
	}
	if err := restored.flush(future); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(h.path)
	if bytes.Contains(data, []byte("example.test")) {
		t.Fatal("expired rows still on disk")
	}
}

func TestHistoryLimit(t *testing.T) {
	h := testHistory(t)
	e := &networkEpoch{id: "0123456789abcdef"}
	h.current.Store(e)
	now := time.Now()
	for i := 0; i <= historyLimit; i++ {
		s := historySample(now.Add(time.Duration(i-historyLimit) * time.Millisecond))
		s.key.Target = fmt.Sprintf("host-%d.test:443", i)
		h.learn(e, s)
	}
	if len(h.buckets) != historyLimit {
		t.Fatal(len(h.buckets))
	}
	for k := range h.buckets {
		if k.Target == "host-0.test:443" {
			t.Fatal("oldest retained")
		}
	}
}

func TestHistoryClearAndAccess(t *testing.T) {
	h := testHistory(t)
	p := &ProxyServer{}
	p.quality.history = h
	e := &networkEpoch{id: "0123456789abcdef"}
	h.current.Store(e)
	now := time.Now()
	h.learn(e, historySample(now))
	if err := h.flush(now); err != nil {
		t.Fatal(err)
	}
	call := func(method string, trusted bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:1234/api/route-history", nil)
		r.RemoteAddr = "127.0.0.1:9000"
		if trusted {
			r.Header.Set("X-SmartProxy-Observe", "1")
		}
		w := httptest.NewRecorder()
		p.handleHistory(w, r)
		return w
	}
	if call("DELETE", false).Code != 403 || call("POST", true).Code != 405 {
		t.Fatal("untrusted access")
	}
	w := call("GET", true)
	var v historyView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v.Rows) != 1 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Body)
	}
	if call("DELETE", true).Code != 200 {
		t.Fatal("delete")
	}
	h.learn(e, historySample(now))
	if err := h.flush(now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(h.path); !os.IsNotExist(err) || len(h.view(now, "").Rows) != 0 {
		t.Fatal("history resurrected")
	}
}

func TestHistoryCorruptFile(t *testing.T) {
	path := testHistory(t).path
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	p := &ProxyServer{}
	stop := p.startRouteHistory(path)
	defer stop()
	h := p.quality.history
	if h.view(time.Now(), "").Warning == "" {
		t.Fatal("no storage warning")
	}
	h.learn(h.epoch(), historySample(time.Now()))
	if err := h.flush(time.Now()); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "broken" {
		t.Fatal("overwrote unreadable file")
	}
	if err := h.clear(); err != nil {
		t.Fatal(err)
	}
	if h.view(time.Now(), "").Warning != "" {
		t.Fatal("reset failed")
	}
}

func TestHistoryConcurrent(t *testing.T) {
	h := testHistory(t)
	h.current.Store(&networkEpoch{id: "0123456789abcdef"})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range 100 {
				h.learn(h.epoch(), historySample(time.Now()))
				if i%25 == 0 {
					h.view(time.Now(), "")
					if err := h.flush(time.Now()); err != nil {
						t.Error(err)
					}
				}
			}
		})
	}
	wg.Wait()
	if r := h.view(time.Now(), "").Rows; len(r) != 1 || r[0].Attempts != 400 {
		t.Fatal(r)
	}
}

func TestHistoryOnNormalExit(t *testing.T) {
	path := testHistory(t).path
	p := &ProxyServer{}
	stop := p.startRouteHistory(path)
	h := p.quality.history
	e := h.epoch()
	if e == nil {
		stop()
		t.Skip("no active network")
	}
	t.Logf("Environment detected: %.8s", e.id)
	p.quality.record(time.Now(), qualityKey{Target: "example.test:443", Entry: "HTTP"}, dialTrace{epoch: e, route: "test", stage: "TCP"}, nil, fmt.Errorf("failed"))
	stop()
	stop()
	next := &ProxyServer{}
	stopNext := next.startRouteHistory(path)
	defer stopNext()
	v := next.quality.history.view(time.Now(), "")
	if v.Current != e.id || len(v.Rows) != 1 || v.Rows[0].Attempts != 1 {
		t.Fatal(v)
	}
}
