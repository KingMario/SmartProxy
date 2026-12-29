package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestServiceProxyLifecycle(t *testing.T) {
	m, current := testProxyControl(t)
	before := *current
	if err := m.store(proxyLease{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	a := trayAgent{control: m}
	check := func(healthy, removed, active bool) {
		t.Helper()
		if err := a.sync(healthy, removed); err != nil {
			t.Fatal(err)
		}
		want := before
		if active {
			want = m.osProxy.local
		}
		if *current != want || !m.lease.Enabled || (m.lease.Previous != nil) != active {
			t.Fatalf("settings=%+v lease=%+v", *current, m.lease)
		}
	}
	check(false, true, false)
	check(true, false, true)
	check(false, false, true)
	check(false, false, false)
	check(true, false, true)
	check(false, true, false)
	check(true, false, true)
	current.HTTP.Server = "edited.test:8080"
	if err := a.sync(false, true); !errors.Is(err, errProxyChanged) || current.HTTP.Server != "edited.test:8080" || m.lease.Enabled {
		t.Fatal("external edit lost", err)
	}
	if err := a.sync(true, false); err != nil || current.HTTP.Server != "edited.test:8080" {
		t.Fatal("unexpected takeover", err)
	}
}

func TestServiceProxyHeartbeat(t *testing.T) {
	b := newTrayBridge("test-key")
	srv := httptest.NewServer(http.HandlerFunc(b.heartbeat))
	defer srv.Close()
	var err error
	poll := func(key string, report trayReport) (trayCommand, error) {
		return contactService(t.Context(), strings.TrimPrefix(srv.URL, "http://"), key, report)
	}
	if _, err := poll("wrong", trayReport{}); err == nil {
		t.Fatal("accepted wrong service key")
	}
	req := httptest.NewRequest("POST", "http://127.0.0.1:9000/api/system-proxy", strings.NewReader(`{"enabled":true}`))
	req.RemoteAddr = "127.0.0.1:5042"
	req.Header.Set("Origin", "http://127.0.0.1:9000")
	req.Header.Set("X-SmartProxy-Observe", "1")
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); b.ServeHTTP(w, req) }()
	var cmd trayCommand
	deadline := time.Now().Add(2 * time.Second)
	for cmd.ID == "" && time.Now().Before(deadline) {
		cmd, err = poll(b.key, trayReport{})
		if err != nil {
			t.Fatal(err)
		}
		if cmd.ID == "" {
			time.Sleep(time.Millisecond)
		}
	}
	if cmd.Enabled == nil || !*cmd.Enabled {
		t.Fatal("missing enable command")
	}
	if _, err = poll(b.key, trayReport{ID: cmd.ID, View: proxyView{Enabled: true, Active: true}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"active":true`) {
			t.Fatal(w.Body.String())
		}
	case <-time.After(time.Second):
		t.Fatal("missing acknowledgement")
	}
	b.stopping.Store(true)
	if _, err = poll(b.key, trayReport{}); err == nil {
		t.Fatal("accepted stopped service")
	}
}
