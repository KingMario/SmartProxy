package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestGFWFallbackConcurrentFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, e := hybridFixture()
		e.paths.public = nil
		var lookups atomic.Int32
		p.dnsResolver().systemLookup = func(ctx context.Context, _ string) ([]net.IPAddr, error) {
			lookups.Add(1)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		dial := func(entry, target string) error {
			_, _, err := p.proxyDial(nil, entry)("listed.test", target)
			return err
		}
		const target = "listed.test:443"
		start := time.Now()
		results := make(chan error, 20)
		for i := range 20 {
			go func() { results <- dial([]string{"HTTP", "SOCKS5"}[i%2], target) }()
		}
		failures := 0
		for range 20 {
			err := <-results
			if errors.Is(err, context.DeadlineExceeded) {
				failures++
			} else if !errors.Is(err, errFallbackPaused) {
				t.Fatal(err)
			}
		}
		if failures != 1 || lookups.Load() != 1 || time.Since(start) != fallbackProbe || len(p.quality.copySamples()) != 1 {
			t.Fatal(failures, lookups.Load(), time.Since(start), len(p.quality.copySamples()))
		}
		if dial("HTTP", target) != errFallbackPaused {
			t.Fatal("expected immediate rejection")
		}
		time.Sleep(fallbackRetry)
		if !errors.Is(dial("SOCKS5", target), context.DeadlineExceeded) {
			t.Fatal("missing retry")
		}
		time.Sleep(fallbackPause - time.Millisecond)
		if dial("HTTP", target) != errFallbackPaused {
			t.Fatal("cooldown too short")
		}
		time.Sleep(time.Millisecond)
		if !errors.Is(dial("HTTP", target), context.DeadlineExceeded) {
			t.Fatal("cooldown stuck")
		}
		if !errors.Is(dial("HTTP", "listed.test:80"), context.DeadlineExceeded) {
			t.Fatal("other port blocked")
		}
	})
}

func TestGFWFallbackSuccessAndTLS(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, e := hybridFixture()
		const target = "listed.test:443"
		c := e.choices
		begin := func() *fallbackState {
			s, probe, err := c.beginFallback(t.Context(), target)
			if err != nil || !probe {
				t.Fatal(probe, err)
			}
			return s
		}
		s := begin()
		ready := make(chan *fallbackState, 1)
		go func() {
			waiter, probe, err := c.beginFallback(t.Context(), target)
			if probe || err != nil {
				t.Error(probe, err)
			}
			ready <- waiter
		}()
		synctest.Wait()
		c.finishFallback(target, s, true, true, nil, time.Now())
		if <-ready != s {
			t.Fatal("waiting dial missed success")
		}
		k := qualityKey{Target: target, Rule: "GFW", Entry: "HTTP"}
		for _, v := range []int32{tlsFailed, tlsLikely, tlsFailed, tlsFailed} {
			state, probe, err := c.beginFallback(t.Context(), target)
			if probe || state != s || err != nil {
				t.Fatal("premature cooldown")
			}
			a, b := net.Pipe()
			meter := p.quality.record(time.Now(), k, dialTrace{epoch: e, route: "System", fallback: s}, a, nil)
			meter.reportTLS(v)
			a.Close()
			b.Close()
		}
		if _, _, err := c.beginFallback(t.Context(), target); err != errFallbackPaused {
			t.Fatal(err)
		}
		time.Sleep(fallbackPause)
		fresh := begin()
		c.finishFallback(target, fresh, true, true, nil, time.Now())
		c.fallbackTLS(s, tlsFailed, time.Now())
		if _, probe, err := c.beginFallback(t.Context(), target); probe || err != nil {
			t.Fatal("old TLS signal applied to new probe")
		}
		time.Sleep(exitLifetime)
		begin()
	})
}

func TestGFWFallbackScope(t *testing.T) {
	p, e := hybridFixture()
	e.paths = routeTopology{}
	const host = "listed.test"
	const target = host + ":443"
	calls := 0
	fail := errors.New("offline")
	p.dnsResolver().systemLookup = func(context.Context, string) ([]net.IPAddr, error) { calls++; return nil, fail }
	dial := func() error { _, _, err := p.proxyDial(nil, "HTTP")(host, target); return err }
	if dial() != fail || dial() != errFallbackPaused || calls != 1 {
		t.Fatal(calls)
	}
	p.Config.InterfaceRules = []InterfaceRule{{host, "@vpn", true}}
	if dial() != fail || calls != 2 {
		t.Fatal("manual fallback suppressed")
	}
	p.Config.InterfaceRules[0].Fallback = false
	if dial() == nil || calls != 2 {
		t.Fatal("strict VPN bypassed")
	}
	p.Config.InterfaceRules = nil
	e.portal = &portalState{state: portalChecking}
	if dial() != fail || calls != 3 {
		t.Fatal("portal check affected")
	}
	e.portal = nil
	e.choices.clear()
	if dial() != fail || calls != 4 {
		t.Fatal("cache survived clear")
	}
	_, next := hybridFixture()
	next.paths = routeTopology{}
	p.quality.history.current.Store(next)
	if dial() != fail || calls != 5 {
		t.Fatal("cache crossed network boundary")
	}
	next.choices.clear()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.dialGFWSystem(ctx, host, target, "443", &dialTrace{epoch: next}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if dial() != fail || calls != 6 {
		t.Fatal("cancellation poisoned cache")
	}
}

func TestGFWFallbackPrivate(t *testing.T) {
	p, e := hybridFixture()
	e.paths.public = nil
	p.dnsResolver().systemLookup = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.IPv4(127, 0, 0, 1)}}, nil
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	tr := dialTrace{epoch: e}
	conn, err := p.dialGFWSystem(t.Context(), "listed.test", "listed.test:"+port, port, &tr)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if tr.fallback != nil || !e.privateNames.known("listed.test", false) || len(e.choices.fallbacks) != 0 {
		t.Fatal("private target learned as public")
	}
}

// Exercise both wire protocols with isolated loopback listeners. No VPN,
// external DNS or actual destination server is required.
func TestGFWFallbackWire(t *testing.T) {
	p, e := hybridFixture()
	e.paths.public = nil
	var calls atomic.Int32
	p.dnsResolver().systemLookup = func(ctx context.Context, _ string) ([]net.IPAddr, error) {
		calls.Add(1)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	for i, addr := range []string{testHTTPProxy(t, p, false), testSOCKSProxy(t, p)} {
		proxy, err := url.Parse(addr)
		if err != nil {
			t.Fatal(err)
		}
		tr := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
		client := &http.Client{Transport: tr, Timeout: 4 * time.Second}
		start := time.Now()
		resp, err := client.Get("https://listed.test/")
		elapsed := time.Since(start)
		if resp != nil {
			resp.Body.Close()
		}
		tr.CloseIdleConnections()
		t.Logf("%s elapsed=%v DNS attempts=%d", proxy.Scheme, elapsed, calls.Load())
		if err == nil || errors.Is(err, context.DeadlineExceeded) || calls.Load() != 1 || (i == 1 && elapsed >= fallbackProbe) {
			t.Fatal(err, elapsed, calls.Load())
		}
	}
}
