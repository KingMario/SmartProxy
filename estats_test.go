package main

import (
	"context"
	"testing"
	"unsafe"
)

type fakeEStats struct {
	overflow              bool
	enabled               bool
	reads, sets           int
	readStatus, setStatus uint32
}

func (f *fakeEStats) read(*mibTCPRow) (tcpDataStats, bool, uint32) {
	f.reads++
	if f.overflow {
		return tcpDataStats{ThruBytesAcked: 1 << 63}, true, 0
	}
	return tcpDataStats{DataBytesOut: 1 << 35, DataBytesIn: 1 << 36, ThruBytesAcked: 1<<34 + 123, ThruBytesReceived: 1<<35 + 456}, f.enabled, f.readStatus
}
func (f *fakeEStats) enable(*mibTCPRow) uint32 {
	f.sets++
	f.enabled = f.setStatus == 0
	return f.setStatus
}

func TestEStatsLayout(t *testing.T) {
	key, ok := establishedRow("127.0.0.1:50000", "192.0.2.1:443")
	if !ok || key != (mibTCPRow{5, 0x0100007f, 0x50c3, 0x010200c0, 0xbb01}) || unsafe.Sizeof(key) != 20 || unsafe.Sizeof(tcpDataStats{}) != 96 {
		t.Fatalf("invalid Windows TCP row %#v", key)
	}
	var d tcpDataStats
	if unsafe.Offsetof(d.DataBytesOut) != 0 || unsafe.Offsetof(d.DataBytesIn) != 16 || unsafe.Offsetof(d.ThruBytesAcked) != 72 || unsafe.Offsetof(d.ThruBytesReceived) != 88 || unsafe.Offsetof(key.remotePort) != 16 {
		t.Fatal("invalid TCP counter offsets")
	}
	if _, ok := establishedRow("[::1]:80", "192.0.2.1:443"); ok {
		t.Fatal("IPv6 accepted")
	}
}

func TestEStatsAccess(t *testing.T) {
	for _, tc := range []struct {
		name        string
		api         fakeEStats
		admin       bool
		reads, sets int
		issue       string
		measured    bool
	}{
		{"signed overflow", fakeEStats{overflow: true}, false, 1, 0, "unavailable", false},
		{"standard enabled", fakeEStats{enabled: true}, false, 1, 0, "", true},
		{"standard disabled", fakeEStats{}, false, 1, 0, "permission", false},
		{"admin enabled", fakeEStats{enabled: true}, true, 1, 0, "", true},
		{"admin disabled", fakeEStats{}, true, 2, 1, "", true},
		{"admin denied", fakeEStats{setStatus: statsDenied}, true, 1, 1, "permission", false},
		{"read denied", fakeEStats{readStatus: statsDenied}, false, 1, 0, "permission", false},
		{"unsupported", fakeEStats{readStatus: statsUnsupported}, true, 1, 0, "unsupported", false},
		{"closed", fakeEStats{readStatus: statsNotFound}, true, 1, 0, "", false},
		{"API error", fakeEStats{readStatus: 87}, true, 1, 0, "unavailable", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []observedConnection{{Local: "192.0.2.1:10000", Remote: "192.0.2.2:443"}}
			collectEStats(context.Background(), rows, &tc.api, tc.admin)
			r := rows[0]
			if tc.api.reads != tc.reads || tc.api.sets != tc.sets || r.TrafficIssue != tc.issue || (r.TrafficBytes != nil) != tc.measured {
				t.Fatalf("unexpected result %+v, API %+v", r, tc.api)
			}
			if tc.measured && *r.TrafficBytes != (TrafficBytes{1<<34 + 123, 1<<35 + 456}) {
				t.Fatal(r.TrafficBytes)
			}
		})
	}
}

func TestEStatsProtectsSessionCounters(t *testing.T) {
	a := &fakeEStats{}
	row := observedConnection{Local: "127.0.0.1:51000", Remote: "127.0.0.1:17891", Entry: "Fixed HTTP", TrafficBytes: &TrafficBytes{101, 202}}
	rows := []observedConnection{row, {Local: row.Remote, Remote: row.Local, Excluded: true}}
	collectEStats(context.Background(), rows, a, true)
	if a.reads != 1 || a.sets != 0 || rows[0].Uploaded != 101 || rows[0].Downloaded != 202 || rows[1].TrafficBytes != nil {
		t.Fatal("proxy counters must stay independent")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	collectEStats(ctx, rows, a, true)
	if a.reads != 1 {
		t.Fatal("canceled sampling still queried the OS")
	}
}
