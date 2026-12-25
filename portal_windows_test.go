package main

import (
	"context"
	"net/http/httptrace"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPortalWindowsLive(t *testing.T) {
	if os.Getenv("SMARTPROXY_PORTAL_LIVE") != "1" {
		t.Skip("opt-in live physical interface check")
	}
	iface := chooseVPNExit(physicalExits())
	if iface == "" {
		t.Skip("no unique physical exit")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	p := &ProxyServer{zeroConfig: true}
	var answers, attempts atomic.Int32
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		DNSDone: func(d httptrace.DNSDoneInfo) { answers.Add(int32(len(d.Addrs))) },
		ConnectDone: func(network, addr string, err error) {
			if strings.HasSuffix(addr, ":80") {
				attempts.Add(1)
			}
		},
		GotConn: func(httptrace.GotConnInfo) { t.Log("TCP connected") },
	})
	r := p.probePortal(ctx, iface)
	t.Logf("interface=%q state=%s DNS answers=%d completed TCP attempts=%d", iface, r.state, answers.Load(), attempts.Load())
	if r.state == portalUnknown {
		t.Skip("inconclusive probe")
	}
}
