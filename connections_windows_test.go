package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMonitorRealProxySession(t *testing.T) {
	origin, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer origin.Close()
	p := &ProxyServer{Config: Config{BypassDomains: []string{"localhost"}}}
	addr := strings.TrimPrefix(testHTTPProxy(t, p, false), "http://")
	client, err := net.DialTimeout("tcp4", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.SetDeadline(time.Now().Add(5 * time.Second))
	target := fmt.Sprintf("localhost:%d", origin.Addr().(*net.TCPAddr).Port)
	fmt.Fprintf(client, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	line, err := bufio.NewReader(client).ReadString('\n')
	if err != nil || !strings.Contains(line, " 200 ") {
		t.Fatalf("connect: %s %v", line, err)
	}
	p.mu.Lock()
	p.Config.BypassDomains = nil
	p.mu.Unlock()
	req := httptest.NewRequest("GET", "http://127.0.0.1:8081/api/connections", nil)
	req.RemoteAddr = "127.0.0.1:55000"
	req.Header.Set("X-SmartProxy-Observe", "1")
	rec := httptest.NewRecorder()
	p.handleConnections(rec, req)
	var rows []observedConnection
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &rows) != nil {
		t.Fatalf("snapshot failed: %d", rec.Code)
	}
	found := false
	for _, r := range rows {
		if r.Local == client.LocalAddr().String() && r.Remote == addr {
			found = true
			if r.PID != uint32(os.Getpid()) || r.App == "" || r.Target != target || r.Entry != "HTTP" || r.Rule != "Bypass" || r.Adapter != "Loopback" || r.OutRemote != origin.Addr().String() {
				t.Fatalf("bad association: %+v", r)
			}
		}
	}
	if !found {
		t.Fatal("live client missing")
	}
	client.Close()
	origin.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		live := false
		p.sessions.Range(func(_, _ any) bool { live = true; return false })
		if !live {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("session not removed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMonitorRejectsUntrustedRequests(t *testing.T) {
	p := &ProxyServer{}
	for _, tc := range []struct{ host, peer, header string }{
		{"example.org:8081", "127.0.0.1:2001", "1"},
		{"127.0.0.1:8081", "192.0.2.3:2001", "1"},
		{"127.0.0.1:8081", "127.0.0.1:2001", ""},
	} {
		req := httptest.NewRequest("GET", "http://"+tc.host+"/api/connections", nil)
		req.RemoteAddr = tc.peer
		req.Header.Set("X-SmartProxy-Observe", tc.header)
		rec := httptest.NewRecorder()
		p.handleConnections(rec, req)
		if rec.Code != 403 {
			t.Fatal(rec.Code)
		}
	}
}

func TestParseOwnerTable(t *testing.T) {
	data := []byte{2, 0, 0, 0, 5, 0, 0, 0, 127, 0, 0, 1, 0xc3, 0x50, 0, 0, 192, 0, 2, 1, 1, 187, 0, 0, 42, 0, 0, 0}
	if _, err := parseOwnerTable(data); err == nil {
		t.Fatal("accepted truncated table")
	}
	data = append(data, make([]byte, 24)...)
	rows, err := parseOwnerTable(data)
	if err != nil || len(rows) != 1 || rows[0].pid != 42 || rows[0].pair.local.String() != "127.0.0.1:50000" || rows[0].pair.remote.String() != "192.0.2.1:443" {
		t.Fatal(rows, err)
	}
}

func BenchmarkConnectionSnapshot(b *testing.B) {
	p := &ProxyServer{}
	for b.Loop() {
		if _, err := p.connectionSnapshot(); err != nil {
			b.Fatal(err)
		}
	}
}
