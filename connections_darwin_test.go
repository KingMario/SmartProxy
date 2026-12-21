//go:build darwin && cgo

package main

import (
	"net"
	"os"
	"testing"
)

func TestDarwinConnectionSnapshot(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.Dial("tcp4", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	duplicate, err := client.(*net.TCPConn).File()
	if err != nil {
		t.Fatal(err)
	}
	defer duplicate.Close()
	udp, err := net.Dial("udp4", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	rows, err := new(ProxyServer).connectionSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	clients, peers := 0, 0
	for _, row := range rows {
		if row.PID != uint32(os.Getpid()) {
			continue
		}
		switch row.Local {
		case client.LocalAddr().String():
			if row.Remote != listener.Addr().String() || row.Adapter != "Loopback" || row.App == "" || row.Entry != "" {
				t.Fatalf("unexpected direct socket: %+v", row)
			}
			clients++
		case listener.Addr().String():
			if row.Remote != client.LocalAddr().String() {
				t.Fatalf("unexpected listener: %+v", row)
			}
			peers++
		default:
			if row.Local == udp.LocalAddr().String() {
				t.Fatal("UDP socket reported as TCP")
			}
		}
	}
	if clients != 1 || peers != 1 {
		t.Fatalf("client rows %d, peer rows %d", clients, peers)
	}
}
