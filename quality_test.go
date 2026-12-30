package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestQualityWindow(t *testing.T) {
	var q qualityLog
	now := time.Now()
	key := qualityKey{Target: "example.test:443", Entry: "HTTP", Route: "A"}
	for i := 1; i <= 20; i++ {
		q.add(qualitySample{key: key, at: now, elapsed: time.Duration(i) * time.Millisecond, hasDNS: true, dns: time.Millisecond, tcp: 2 * time.Millisecond, meter: &transferMeter{started: now}})
	}
	q.add(qualitySample{key: key, at: now.Add(-qualityWindow - time.Second), failure: "TCP"})
	q.record(now, key, dialTrace{stage: "DNS", route: "A"}, nil, fmt.Errorf("lookup: %w", context.DeadlineExceeded))
	q.record(now, key, dialTrace{stage: "TCP", route: "B"}, nil, errors.New("refused"))
	rows := q.snapshot(time.Now())
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	for _, r := range rows {
		if r.Route == "B" {
			if r.Attempts != 1 || r.Success != 0 || r.Failures["TCP"] != 1 || r.Timeouts != 0 {
				t.Fatal(r)
			}
		} else if r.Attempts != 21 || r.Success != 20 || r.P50Ms != 10.5 || r.MeanMs != 10.5 || r.P95Ms != 19 || r.DNSCount != 20 || r.DNSMs != 1 || r.TCPMs != 2 || r.Timeouts != 1 || r.Failures["DNS"] != 1 {
			t.Fatal(r)
		}
	}
	for i := 0; i < qualityLimit+1; i++ {
		q.add(qualitySample{key: key, at: now, failure: "TCP"})
	}
	if rows = q.snapshot(now); len(rows) != 1 || rows[0].Attempts != qualityLimit || rows[0].Success != 0 {
		t.Fatal(rows)
	}
	if len(q.snapshot(now.Add(qualityWindow+time.Second))) != 0 {
		t.Fatal("expired samples remain")
	}
}

func TestQualityAccessAndReset(t *testing.T) {
	p := &ProxyServer{}
	request := func(method string, trusted bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:9000/api/quality", nil)
		r.RemoteAddr = "127.0.0.1:55123"
		if trusted {
			r.Header.Set("X-SmartProxy-Observe", "1")
		}
		w := httptest.NewRecorder()
		p.handleQuality(w, r)
		return w
	}
	meter := &transferMeter{started: time.Now()}
	p.quality.add(qualitySample{at: time.Now(), meter: meter, key: qualityKey{Target: "example.test:443"}})
	if request("DELETE", false).Code != 403 || request("POST", true).Code != 405 {
		t.Fatal("unsafe method")
	}
	if w := request("GET", true); w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Body.String(), "example.test:443") {
		t.Fatal(w.Body)
	}
	if request("DELETE", true).Code != 200 {
		t.Fatal("reset failed")
	}
	meter.finish(100, 200)
	if w := request("GET", true); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatal(w.Body)
	}
	if qualityTarget("user:secret@host:443") != "Unknown" || qualityTarget("example.test/private:443") != "Unknown" {
		t.Fatal("sensitive target retained")
	}
}

func TestQualitySOCKSRetry(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ready") }))
	defer origin.Close()
	dns := testDNSServer(t, func(q *dnsmessage.Message) *dnsmessage.Message {
		a := testDNSAnswer(q, [4]byte{127, 0, 0, 2}, 30)
		a.Answers = append(a.Answers, testDNSAnswer(q, [4]byte{127, 0, 0, 1}, 30).Answers...)
		return a
	})
	p := &ProxyServer{Config: Config{DefaultDNS: dns.URL}}
	p.quality.history = testHistory(t)
	p.quality.history.current.Store(&networkEpoch{id: "0123456789abcdef"})
	p.dns = newRoutedDNSResolver()
	p.dns.newClient = func(string, []string, interfaceInfo) *http.Client { return dns.Client() }
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		if c, err := ln.Accept(); err == nil {
			p.handleConnection(c)
		}
	}()
	proxyURL, _ := url.Parse("socks5://" + ln.Addr().String())
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 6 * time.Second}
	_, port, _ := net.SplitHostPort(origin.Listener.Addr().String())
	resp, err := client.Get("http://retry.test:" + port + "/private?token=secret")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("relay did not close")
	}
	rows := p.quality.snapshot(time.Now())
	if len(rows) != 1 {
		t.Fatal(rows)
	}
	r := rows[0]
	// Loopback TCP can finish within one clock tick on Windows.
	if r.Entry != "SOCKS5" || r.Target != "retry.test:"+port || r.Attempts != 1 || r.Success != 1 || r.DNSCount != 1 || r.TCPMs < 0 || r.TCPMs > r.MeanMs || r.Completed != 1 || r.Uploaded == 0 || r.Downloaded == 0 {
		t.Fatal(r)
	}
	reports := p.quality.reports(time.Now())
	if len(reports) != 1 || reports[0].ID == "" || reports[0].Target != r.Target || reports[0].IP != "127.0.0.1" {
		t.Fatalf("SOCKS trace: %+v", reports)
	}
	steps := reports[0].Steps
	if len(steps) < 3 || steps[1].Source != "Configured DoH" || steps[len(steps)-1].Kind != "TCP" || steps[len(steps)-1].Result != "OK" {
		t.Fatalf("SOCKS steps: %+v", steps)
	}
	history := p.quality.history.view(time.Now(), "")
	if len(history.Rows) != 1 || history.Rows[0].Attempts != 1 || history.Rows[0].Target != r.Target || history.Rows[0].DNSCount != 1 {
		t.Fatalf("unexpected multi-address history: %+v", history)
	}
}

func TestQualityConcurrentSnapshots(t *testing.T) {
	var q qualityLog
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Go(func() {
			for j := 0; j < 30; j++ {
				m := &transferMeter{started: time.Now()}
				q.add(qualitySample{meter: m, at: time.Now()})
				q.snapshot(time.Now())
				m.finish(1, 2)
			}
		})
	}
	wg.Wait()
	r := q.snapshot(time.Now())[0]
	if r.Completed != 120 || r.Uploaded != 120 || r.Downloaded != 240 {
		t.Fatal(r)
	}
}

func BenchmarkQualityRecord(b *testing.B) {
	var q qualityLog
	a, c := net.Pipe()
	defer a.Close()
	defer c.Close()
	for b.Loop() {
		q.record(time.Now(), qualityKey{Target: "example.test:443", Entry: "HTTP"}, dialTrace{route: "A"}, a, nil)
	}
}
