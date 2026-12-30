package main

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"
	"time"
)

func TestAddressSecondOpinion(t *testing.T) {
	p, e := hybridFixture()
	tr := dialTrace{epoch: e, route: "wifi"}
	info := interfaceInfo{index: 5, ip: "192.168.1.2"}
	first := []string{"192.0.2.1"}
	answers := []string{first[0], "192.0.2.2", "192.0.2.2"}
	queries := 0
	p.dnsResolver().systemLookup = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		queries++
		var out []net.IPAddr
		for _, ip := range answers {
			out = append(out, net.IPAddr{IP: net.ParseIP(ip)})
		}
		return out, nil
	}
	route := outboundRoute{rule: "Default", iface: "wifi"}
	more := p.addressSources("site.test", route, &tr, info, first)
	if more == nil {
		t.Fatal("no second opinion")
	}
	var calls []string
	dial := func(ctx context.Context, ip string) (net.Conn, error) {
		calls = append(calls, ip)
		if ip == first[0] {
			return nil, context.DeadlineExceeded
		}
		a, b := net.Pipe()
		b.Close()
		return a, nil
	}
	target := "site.test:443"
	for _, want := range [][]string{{first[0], "192.0.2.2"}, {"192.0.2.2"}} {
		calls = nil
		c, err := tr.racePublic(t.Context(), target, first, more, dial)
		if err != nil || !slices.Equal(calls, want) {
			t.Fatal(err, calls)
		}
		c.Close()
	}
	if queries != 2 {
		t.Fatal(queries)
	}
	k := addressKey{target, "wifi", first[0]}
	if good, _ := e.health("wifi").split(k, first, time.Now().Add(31*time.Second)); len(good) != 1 {
		t.Fatal("penalty did not expire")
	}
	tr.systemAnswers = []string{"192.0.2.3"}
	if got := p.addressSources("site.test", route, &tr, info, first)[0](t.Context()); !slices.Equal(got, tr.systemAnswers) || queries != 2 {
		t.Fatal("did not reuse preflight", got, queries)
	}
	tr.systemAnswers = nil
	for _, blocked := range []string{"10.0.0.2", "203.0.113.4", "127.0.0.1"} {
		e.privateNames = &privateDNSNames{}
		answers = []string{blocked, "192.0.2.2"}
		if len(more[0](t.Context())) != 0 {
			t.Fatal("protected answer crossed exits")
		}
	}
	for _, r := range []outboundRoute{{rule: "GFW"}, {rule: manualRule}, {rule: "Default", dns: "https://dns.test/query"}} {
		if p.addressSources("site.test", r, &tr, info, first) != nil {
			t.Fatal("unexpected second opinion", r)
		}
	}
}

func TestAddressHintsBoundedAndScoped(t *testing.T) {
	_, e := hybridFixture()
	h := e.health("wifi")
	now := time.Now()
	k := addressKey{"site.test:443", "wifi", "192.0.2.1"}
	ips := []string{k.ip, "192.0.2.2"}
	h.tls(k, tlsFailed, now)
	if _, bad := h.split(k, ips, now); len(bad) > 0 {
		t.Fatal("downgraded single TLS event")
	}
	h.tls(k, tlsFailed, now)
	good, bad := h.split(k, ips, now)
	if !slices.Equal(good, ips[1:]) || !slices.Equal(bad, ips[:1]) {
		t.Fatal(good, bad)
	}
	for _, other := range []addressKey{{k.target, "tunnel", ""}, {"else.test:443", "wifi", ""}, {"site.test:80", "wifi", ""}} {
		if _, bad := h.split(other, ips, now); len(bad) > 0 {
			t.Fatal(other)
		}
	}
	if _, bad := h.split(k, ips, now.Add(11*time.Minute)); len(bad) > 0 {
		t.Fatal("stale TLS")
	}
	tr := dialTrace{epoch: e, route: "wifi"}
	var calls []string
	_, err := tr.racePublic(t.Context(), k.target, ips, nil, func(ctx context.Context, ip string) (net.Conn, error) {
		calls = append(calls, ip)
		return nil, context.Canceled
	})
	if !errors.Is(err, context.Canceled) || !slices.Equal(calls, []string{ips[1], ips[0]}) {
		t.Fatal(err, calls)
	}
	h.tls(k, tlsLikely, now)
	if _, bad := h.split(k, ips, now); len(bad) > 0 {
		t.Fatal("cancellation or recovery", bad)
	}
	for i := 0; i < qualityLimit+1; i++ {
		k.target = string(rune(i))
		h.tls(k, tlsFailed, now)
	}
	if len(h.entries) > qualityLimit {
		t.Fatal(len(h.entries))
	}
}

func TestEpochChangeRetriesBeforeTunnel(t *testing.T) {
	p, e := hybridFixture()
	e.lifetime, e.cancel = context.WithCancel(t.Context())
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	calls := 0
	p.dnsResolver().systemLookup = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		calls++
		if calls == 1 {
			p.quality.history.invalidate()
			if ctx.Err() == nil {
				t.Fatal("old lookup not cancelled")
			}
			_, next := hybridFixture()
			next.id = "new"
			time.AfterFunc(30*time.Millisecond, func() { p.quality.history.current.Store(next) })
			return nil, ctx.Err()
		}
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	client, other := net.Pipe()
	defer client.Close()
	defer other.Close()
	c, _, err := p.proxyDial(client, "HTTP")("site.test", "site.test:"+port)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if calls != 2 {
		t.Fatal(calls)
	}
}

type publicPeer struct{ net.Conn }

func (publicPeer) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: 443} }

func TestPassiveTLSAddressFeedback(t *testing.T) {
	p, e := hybridFixture()
	client, other := net.Pipe()
	defer client.Close()
	defer other.Close()
	key := addressKey{"site.test:443", "wifi", "192.0.2.1"}
	meter := func() *transferMeter {
		return p.quality.record(time.Now(), qualityKey{Target: key.target, Entry: "HTTP", Rule: "Default"}, dialTrace{epoch: e, route: key.route}, publicPeer{client}, nil)
	}
	hello := append([]byte{22, 3, 1, 0, 42, 1, 0, 0, 38}, make([]byte, 38)...)
	for _, delay := range []time.Duration{0, 5 * time.Second, 5 * time.Second} {
		m := meter()
		o := tlsObserver{report: m.reportTLS, slowHello: m.slowHello}
		o.feed(true, hello, false)
		o.helloAt = time.Now().Add(-delay)
		o.feed(true, nil, true)
		if m.tlsResult.Load() != tlsUnknown {
			t.Fatal("client close trained route")
		}
	}
	h := e.health(key.route)
	if _, bad := h.split(key, []string{key.ip}, time.Now()); len(bad) != 1 {
		t.Fatal("no IP feedback")
	}
	meter().reportTLS(tlsLikely)
	if _, bad := h.split(key, []string{key.ip}, time.Now()); len(bad) != 0 {
		t.Fatal("successful TLS did not clear penalty")
	}
}
