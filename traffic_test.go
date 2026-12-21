package main

import (
	"net/netip"
	"testing"
	"time"
)

func TestTrafficSample(t *testing.T) {
	var sampler trafficSampler
	start := time.Now()
	sample := func(ms int, up, down int64) *TrafficRate {
		rows := []observedConnection{{TrafficBytes: &TrafficBytes{up, down}}}
		sampler.update(rows, start.Add(time.Duration(ms)*time.Millisecond))
		return rows[0].TrafficRate
	}
	if sample(0, 100, 200) != nil {
		t.Fatal("first sample should have no rate")
	}
	if got := sample(1500, 1600, 3200); got == nil || *got != (TrafficRate{1000, 2000}) {
		t.Fatal(got)
	}
	if got := sample(2500, 1600, 3200); got == nil || *got != (TrafficRate{}) {
		t.Fatal(got)
	}
	if sample(3500, 1, 2) != nil || sample(10000, 22, 33) != nil {
		t.Fatal("counter reset or stale baseline")
	}
	sampler.update(nil, start.Add(11*time.Second))
	if sample(12000, 50, 60) != nil {
		t.Fatal("closed socket retained")
	}
}

func TestTrafficCountsProxyOnce(t *testing.T) {
	a := netip.MustParseAddrPort
	in := socketPair{a("127.0.0.1:50400"), a("127.0.0.1:17891")}
	out := socketPair{a("192.0.2.1:50401"), a("192.0.2.2:443")}
	p := &ProxyServer{}
	meter := &transferMeter{}
	meter.uploaded.Store(300)
	meter.downloaded.Store(500)
	p.sessions.Store(in, proxySession{entry: "Fixed HTTP", outbound: out, meter: meter})
	rows := p.describeConnections([]tcpOwner{
		{socketPair{in.remote, in.local}, 1}, {out, 1}, {in, 2}, {socketPair{out.remote, out.local}, 3}, {in, 4},
	}, nil, nil)
	counted := 0
	for _, r := range rows {
		if r.Excluded {
			continue
		}
		counted++
		if r.Entry != "Fixed HTTP" || r.Uploaded != 300 || r.Downloaded != 500 {
			t.Fatal(r)
		}
	}
	if counted != 1 {
		t.Fatalf("counted %d legs", counted)
	}
}
