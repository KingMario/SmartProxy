package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProxySelfDetection(t *testing.T) {
	p := &ProxyServer{Config: Config{Port: 11880}}
	name, _ := os.Hostname()
	for _, addr := range []string{"http://LOCALHOST.:17890/", "[::1]:17891", "127.0.0.2:11880", "[::ffff:127.0.0.1]:17890", "0.0.0.0:17891", name + ":11880"} {
		if got := p.systemProxyInfo(addr); !got.Self || got.Proxy != "" {
			t.Errorf("%s: %+v", addr, got)
		}
		if _, err := p.dialViaProxy(addr, "example.test:443", &dialTrace{}); !errors.Is(err, errProxyLoop) {
			t.Errorf("%s: %v", addr, err)
		}
	}
	for _, addr := range []string{"127.0.0.1:7890", "localhost:1080", "192.0.2.1:17891", "example.test:11880"} {
		if got := p.systemProxyInfo(addr); got.Self || got.Proxy != addr {
			t.Errorf("%s: %+v", addr, got)
		}
	}
	if httpProxySetting("https=a:443; HTTP=localhost:17890") != "localhost:17890" || httpProxySetting("https=a:443") != "" {
		t.Fatal("protocol selection")
	}
	for _, entry := range []string{"SOCKS5", "HTTP", "Fixed HTTP"} {
		if _, _, err := p.proxyDial(nil, entry)("127.0.0.1", "127.0.0.1:17890"); err != errProxyLoop {
			t.Errorf("%s: %v", entry, err)
		}
	}
}

func TestLegacyLoopConfig(t *testing.T) {
	p := &ProxyServer{configPath: filepath.Join(t.TempDir(), "config.json")}
	const data = `{"port":11881,"gfwProxy":"localhost:11881","defaultIface":"keep"}`
	if err := os.WriteFile(p.configPath, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if p.Config.GFWProxy != "" || p.Config.DefaultIface != "keep" || p.Config.Port != 11881 {
		t.Fatal(p.Config)
	}
	if raw, err := os.ReadFile(p.configPath); err != nil || string(raw) != data {
		t.Fatal("file changed on load")
	}
}

func TestProxyPeerRecheck(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	p := &ProxyServer{listener: l, Config: Config{Port: 11880}}
	if !p.systemProxyInfo(l.Addr().String()).Self {
		t.Fatal("lost active port after config change")
	}
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	peer, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if p.rejectLoop(c) != errProxyLoop {
		t.Fatal("accepted own peer")
	}
	if _, err := c.Write([]byte("unexpected")); !errors.Is(err, net.ErrClosed) {
		t.Fatal("peer still open")
	}
}

func TestReturningConnect(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	p := &ProxyServer{}
	go func() {
		c, err := l.Accept()
		if err == nil {
			c.SetDeadline(time.Now().Add(2 * time.Second))
			p.handleHTTPConnection(c)
		}
	}()
	if _, err := p.dialViaProxy(l.Addr().String(), "example.test:443", &dialTrace{}); err == nil || !strings.Contains(err.Error(), "508") {
		t.Fatalf("expected returning CONNECT rejection, got %v", err)
	}
}
