package main

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type liveStats struct {
	windowsTCPStats
	sets int
	t    *testing.T
}

func (s *liveStats) enable(row *mibTCPRow) uint32 {
	s.sets++
	status := s.windowsTCPStats.enable(row)
	s.t.Logf("SetPerTcpConnectionEStats status=%d", status)
	return status
}

func TestWindowsEStatsABI(t *testing.T) {
	var rw byte
	var data tcpDataStats
	if unsafe.Sizeof(rw) != 1 || unsafe.Alignof(data) != unsafe.Alignof(uint64(0)) || unsafe.Alignof(mibTCPRow{}) != 4 {
		t.Fatal("unexpected EStats alignment")
	}
	t.Logf("MIB_TCPROW=%d RW=%d ROD=%d alignment=%d", unsafe.Sizeof(mibTCPRow{}), unsafe.Sizeof(rw), unsafe.Sizeof(data), unsafe.Alignof(data))
}

// Run under both a standard token and an elevated token on Windows.
func TestWindowsEStatsLive(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err := net.DialTimeout("tcp4", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	peer, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	elevated := windows.GetCurrentProcessToken().IsElevated()
	api := &liveStats{t: t}
	key, ok := establishedRow(client.LocalAddr().String(), client.RemoteAddr().String())
	if !ok {
		t.Fatal("invalid socket pair")
	}
	_, enabled, status := api.read(&key)
	t.Logf("elevated=%t GetPerTcpConnectionEStats status=%d enabled=%t", elevated, status, enabled)
	read := func() observedConnection {
		rows := []observedConnection{{Local: client.LocalAddr().String(), Remote: client.RemoteAddr().String()}}
		collectEStats(context.Background(), rows, api, elevated)
		return rows[0]
	}
	first := read()
	initialSets := api.sets
	if (enabled || !elevated) && initialSets != 0 {
		t.Fatal("unexpected enable")
	}
	t.Logf("first=%v issue=%q sets=%d", first.TrafficBytes, first.TrafficIssue, initialSets)
	if first.TrafficIssue == "permission" && !windows.GetCurrentProcessToken().IsElevated() {
		if first.TrafficBytes != nil {
			t.Fatal("restricted counters must be absent")
		}
		return
	}
	if first.TrafficBytes == nil {
		t.Fatalf("no EStats counters: %s", first.TrafficIssue)
	}
	deadline := time.Now().Add(3 * time.Second)
	client.SetDeadline(deadline)
	peer.SetDeadline(deadline)
	send := func(from, to net.Conn, n int) {
		if _, err := from.Write(make([]byte, n)); err != nil {
			t.Fatal(err)
		}
		if _, err := io.CopyN(io.Discard, to, int64(n)); err != nil {
			t.Fatal(err)
		}
	}
	send(client, peer, 8192)
	send(peer, client, 16384)
	for time.Now().Before(deadline) {
		r := read()
		if r.TrafficBytes != nil && r.Uploaded-first.Uploaded >= 8192 && r.Downloaded-first.Downloaded >= 16384 {
			if api.sets != initialSets {
				t.Fatal("re-enabled active counters")
			}
			raw, on, code := api.read(&key)
			t.Logf("read=%d enabled=%t DataBytesOut=%d DataBytesIn=%d", code, on, raw.DataBytesOut, raw.DataBytesIn)
			t.Logf("enabled, sent=%d received=%d sets=%d", r.Uploaded-first.Uploaded, r.Downloaded-first.Downloaded, api.sets)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("live EStats counters did not reflect the loopback transfer")
}
