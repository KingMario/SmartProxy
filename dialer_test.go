package main

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestPrivateDialPreservesPortalPriority(t *testing.T) {
	for _, entry := range []string{"HTTP", "Fixed HTTP", "SOCKS5"} {
		t.Run(entry, func(t *testing.T) {
			p, e := portalFixture()
			const host = "192.168.254.253"
			e.portal.apply(portalResult{state: portalRequired, host: host}, time.Now())
			called := false
			p.interfaceCache = newInterfaceCache(func(name string) (int, string, error) {
				called = name == e.physical
				return 0, "", errors.New("offline")
			})
			// The invalid port keeps the test offline even if the guard regresses.
			_, _, err := p.proxyDial(nil, entry)(host, host+":65536")
			if !called || err == nil || !strings.Contains(err.Error(), "Captive portal") || len(p.quality.samples) != 0 {
				t.Fatalf("portal protection lost: called=%v err=%v", called, err)
			}
		})
	}
}

func TestPrivateDialAccounting(t *testing.T) {
	// Exercise the private routing decision against a controlled loopback
	// destination, without contacting any device on the developer's LAN.
	origin, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer origin.Close()
	for _, entry := range []string{"HTTP", "Fixed HTTP", "SOCKS5"} {
		t.Run(entry, func(t *testing.T) {
			p, _ := portalFixture()
			client, other := net.Pipe()
			defer client.Close()
			defer other.Close()
			dial := p.proxyDial(client, entry)
			if _, _, err := dial("10.0.0.1", "127.0.0.1:17890"); !errors.Is(err, errProxyLoop) {
				t.Fatalf("self dial: %v", err)
			}
			conn, meter, err := dial("10.0.0.1", origin.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			peer, err := origin.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			if meter == nil {
				t.Fatal("missing transfer meter")
			}
			meter.finish(17, 31)
			rows := p.quality.snapshot(time.Now())
			if len(rows) != 1 || rows[0].Entry != entry || rows[0].Rule != "Private IP · system" ||
				rows[0].Route != "System" || rows[0].DNSCount != 0 || rows[0].Success != 1 ||
				rows[0].Uploaded != 17 || rows[0].Downloaded != 31 {
				t.Fatalf("unexpected private dial statistics: %+v", rows)
			}
		})
	}
}

func TestDialRemoteHandlesInterfaceAvailabilityWithoutRestart(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	loopback := ""
	for _, iface := range interfaces {
		if iface.Flags&net.FlagLoopback != 0 && iface.Flags&net.FlagUp != 0 {
			loopback = iface.Name
			break
		}
	}
	if loopback == "" {
		t.Fatal("no active loopback interface")
	}

	for _, route := range []string{"company", "gfw", "default"} {
		t.Run(route, func(t *testing.T) {
			p := &ProxyServer{interfaceCache: newInterfaceCache(getInterfaceInfo), Config: Config{
				CompanyDomains:  []string{"company.test"},
				ExtraGFWDomains: []string{"gfw.test"},
			}}
			host := route + ".test"
			setInterface := func(name string) {
				switch route {
				case "company":
					p.Config.CompanyIface = name
				case "gfw":
					p.Config.GFWIface = name
				default:
					p.Config.DefaultIface = name
				}
			}
			for _, name := range []string{"sp-missing-vpn", loopback, "sp-missing-vpn", loopback, ""} {
				setInterface(name)
				conn, err := p.dialRemote(host, listener.Addr().String())
				if conn != nil {
					conn.Close()
				}
				if name == "sp-missing-vpn" {
					if err == nil || !strings.Contains(err.Error(), name) {
						t.Fatalf("missing interface: got %v, want an error naming %s", err, name)
					}
				} else if err != nil {
					t.Fatalf("interface %q without restart: %v", name, err)
				}
			}
		})
	}
}

func TestUsesSystemRoute(t *testing.T) {
	for _, tc := range []struct {
		host string
		want bool
	}{
		{"10.0.0.0", true},
		{"172.15.255.255", false},
		{"172.16.0.0", true},
		{"172.31.255.255", true},
		{"172.32.0.0", false},
		{"192.168.255.255", true},
		{"192.169.0.0", false},
		{"::ffff:172.16.9.1", true},
		{"internal.example", false},
	} {
		t.Run(tc.host, func(t *testing.T) {
			if got := usesSystemRoute(tc.host); got != tc.want {
				t.Errorf("usesSystemRoute(%q) = %v, want %v", tc.host, got, tc.want)
			}
		})
	}
}
