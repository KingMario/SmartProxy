package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAutomaticIgnoresLegacy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"port":1081,"autoStart":true,"defaultIface":"offline","gfwProxy":"localhost:17890","companyDomains":["test"],"httpProxyDoHEnabled":true,"defaultDNS":"bad","autoUpdateGfwList":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	p := &ProxyServer{zeroConfig: true, configPath: path}
	if err := p.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.Config, Config{AutoStart: true, Port: 1081}) {
		t.Fatal(p.Config)
	}
	p.Config.VerboseLog = true
	if err := p.saveConfig(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "offline") || !strings.Contains(string(data), `"verboseLog": true`) {
		t.Fatal(err, string(data))
	}
}

func TestAutomaticPaths(t *testing.T) {
	e := &networkEpoch{physical: "wifi", profiles: []adapterProfile{{"wifi", "Wi-Fi"}, {"corp", "Enterprise tunnel"}, {"vm", "Virtual"}}}
	if r := automaticRoute("site.test", e); r.iface != "wifi" || r.alternative != "" {
		t.Fatal(r)
	}
	e.paths.alternative = "tunnel"
	e.profiles = append(e.profiles, adapterProfile{"tunnel", "VPN / tunnel"})
	if r := automaticRoute("site.test", e); r.iface != "wifi" || r.alternative != "tunnel" || r.upstream != "" {
		t.Fatal(r)
	}
	for _, host := range []string{"127.0.0.1", "10.1.1.1", "100.64.0.1", "server", "printer.local.", "::1", "169.254.2.3"} {
		if r := automaticRoute(host, e); r.rule != "System" {
			t.Fatal(host, r)
		}
	}
	if !reflect.DeepEqual(internalAnswers([]string{"203.0.113.1", "10.0.0.1"}, e.paths), []string{"10.0.0.1"}) {
		t.Fatal("split DNS")
	}
	e.physical = ""
	if automaticRoute("site.test", e).rule != "System" {
		t.Fatal("missing hardware")
	}
}

func TestRecentAutomaticFallback(t *testing.T) {
	h := newRouteHistory("")
	e := &networkEpoch{id: "network", physical: "wifi", profiles: []adapterProfile{{"wifi", "Wi-Fi"}, {"other", "Other"}}, paths: routeTopology{alternative: "other"}}
	h.current.Store(e)
	now := time.Now()
	key := qualityKey{"public.test:443", "HTTP", "Default", "wifi"}
	route := automaticRoute("public.test", e)
	h.learn(e, qualitySample{key: key, at: now.Add(-time.Second), failure: "TCP"})
	key.Route = "other"
	h.learn(e, qualitySample{key: key, at: now})
	if _, prefer := h.chooseAlternative(e, now, key, route); !prefer {
		t.Fatal("missed fallback")
	}
	if _, prefer := h.chooseAlternative(e, now.Add(6*time.Minute), key, route); prefer {
		t.Fatal("expired fallback")
	}
}
func TestClientIndependentPaths(t *testing.T) {
	entries := macRoutes("default 192.168.0.1 UGSc en0\n0/1 link#14 UCS utun3\n128.0/1 link#14 UCS utun3\n203.0.113.4 192.168.0.1 UGHS en0\n10/8 link#15 UCS utun4\n203.0.113.5 link#2 UHLWI en0")
	paths := discoverPaths("en0", entries)
	e := &networkEpoch{physical: "en0", paths: paths}
	if paths.alternative != "utun3" || len(paths.hosts) != 1 || !paths.specific("10.1.2.3") {
		t.Fatal(paths)
	}
	if r := automaticRoute("203.0.113.4", e); r.rule != "VPN protection" || r.alternative != "" {
		t.Fatal(r)
	}
	if r := automaticRoute("other.test", e); r.alternative != "utun3" {
		t.Fatal(r)
	}
	if discoverPaths("en0", entries[:2]).alternative != "" {
		t.Fatal("partial coverage")
	}
}
