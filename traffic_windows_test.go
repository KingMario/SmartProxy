package main

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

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
	read := func() observedConnection {
		rows := []observedConnection{{Local: client.LocalAddr().String(), Remote: client.RemoteAddr().String()}}
		fillSystemTraffic(context.Background(), rows)
		return rows[0]
	}
	first := read()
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
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("live EStats counters did not reflect the loopback transfer")
}
