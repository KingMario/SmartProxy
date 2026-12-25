package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"reflect"
	"testing"
	"time"
)

func TestAutomaticDNS(t *testing.T) {
	sysFail := &net.DNSError{Err: "no such host", IsNotFound: true}
	nicFail := errors.New("interface offline")
	for _, tc := range []struct {
		name           string
		system, iface  []string
		sysErr, nicErr error
		want           []string
		calls          int
	}{
		{"not found", nil, []string{"203.0.113.5"}, sysFail, nil, []string{"203.0.113.5"}, 1},
		{"timeout", nil, []string{"203.0.113.5"}, context.DeadlineExceeded, nil, []string{"203.0.113.5"}, 1},
		{"both fail", nil, nil, sysFail, nicFail, nil, 1},
		{"public", []string{"203.0.113.4"}, []string{"203.0.113.5"}, nil, nil, []string{"203.0.113.5"}, 1},
		{"private first", []string{"203.0.113.4", "10.2.3.4"}, nil, nil, nil, []string{"10.2.3.4"}, 0},
		{"specific route", []string{"198.51.100.7"}, nil, nil, nil, []string{"198.51.100.7"}, 0},
		{"private fallback", nil, []string{"203.0.113.4", "10.0.0.4"}, sysFail, nil, []string{"10.0.0.4"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRoutedDNSResolver()
			e := &networkEpoch{privateNames: &privateDNSNames{}, paths: routeTopology{split: []netip.Prefix{netip.MustParsePrefix("198.51.100.0/24")}}}
			d := dialTrace{epoch: e, route: "nic"}
			r.systemLookup = func(ctx context.Context, _ string) ([]net.IPAddr, error) {
				if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > 1200*time.Millisecond {
					t.Fatal("unbounded lookup")
				}
				var ips []net.IPAddr
				for _, ip := range tc.system {
					ips = append(ips, net.IPAddr{IP: net.ParseIP(ip)})
				}
				return ips, tc.sysErr
			}
			calls := 0
			nic := func() ([]string, error) { calls++; return tc.iface, tc.nicErr }
			got, err := r.resolveAutomatic(context.Background(), "Site.test.", &d, nic)
			if !reflect.DeepEqual(got, tc.want) || calls != tc.calls || d.route != "nic" || (err != nil) != (tc.nicErr != nil) {
				t.Fatal(got, err, calls, d.route)
			}
			if tc.nicErr != nil && (!errors.Is(err, tc.sysErr) || !errors.Is(err, tc.nicErr)) {
				t.Fatal(err)
			}
			if len(internalAnswers(tc.want, e.paths)) > 0 {
				d = dialTrace{epoch: e, route: "nic"}
				r.systemLookup = func(context.Context, string) ([]net.IPAddr, error) { return nil, sysFail }
				if _, err := r.resolveAutomatic(context.Background(), "site.test", &d, nic); !errors.Is(err, sysFail) || calls != tc.calls || d.route != "System" {
					t.Fatal("internal name escaped", err, calls, d.route)
				}
				d = dialTrace{epoch: &networkEpoch{paths: e.paths, privateNames: &privateDNSNames{}}}
				r.resolveAutomatic(context.Background(), "site.test", &d, nic)
				if calls != tc.calls+1 {
					t.Fatal("cross-network state")
				}
			}
		})
	}
}

func TestAutomaticDNSRetry(t *testing.T) {
	p := &ProxyServer{zeroConfig: true}
	h := newRouteHistory("")
	p.quality.history = h
	e := &networkEpoch{id: "test", physical: "nic", profiles: []adapterProfile{{"tunnel", "Other"}}, paths: routeTopology{alternative: "tunnel", hosts: map[string]string{"203.0.113.4": "nic"}}}
	h.current.Store(e)
	trace := dialTrace{epoch: e}
	start := time.Now()
	sysCalls := 0
	r := newRoutedDNSResolver()
	r.systemLookup = func(context.Context, string) ([]net.IPAddr, error) { sysCalls++; return nil, context.DeadlineExceeded }
	var attempts []string
	dial := func(host, target string, route outboundRoute, d *dialTrace) (net.Conn, error) {
		d.route = route.iface
		_, err := r.resolveAutomatic(context.Background(), host, d, func() ([]string, error) {
			attempts = append(attempts, route.iface)
			if route.iface == "nic" {
				return nil, errors.New("unavailable")
			}
			return []string{"203.0.113.5"}, nil
		})
		return nil, err
	}
	_, err, used := p.adaptiveDial("HTTP", "site.test", "site.test:443", automaticRoute("site.test", e), &trace, &start, dial)
	if err != nil || !used || sysCalls != 1 || !reflect.DeepEqual(attempts, []string{"nic", "tunnel"}) {
		t.Fatal(err, used, sysCalls, attempts)
	}
}

func TestAutomaticDNSCancellation(t *testing.T) {
	r := newRoutedDNSResolver()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.systemLookup = func(context.Context, string) ([]net.IPAddr, error) { cancel(); return nil, context.Canceled }
	trace := dialTrace{epoch: &networkEpoch{paths: routeTopology{hosts: map[string]string{"203.0.113.3": "nic"}}}}
	_, err := r.resolveAutomatic(ctx, "public.test", &trace, func() ([]string, error) { t.Fatal("query after cancellation"); return nil, nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
