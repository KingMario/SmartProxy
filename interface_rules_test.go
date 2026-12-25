package main

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestInterfaceRules(t *testing.T) {
	e := &networkEpoch{physical: "wifi"}
	e.paths.alternative = "fast"
	rules := []InterfaceRule{{" Site.TEST.", "vpn", false}, {"sub.site.test", "other", true}}
	if err := normalizeRules(rules); err != nil {
		t.Fatal(err)
	}
	p := &ProxyServer{configPath: filepath.Join(t.TempDir(), "config.json"), Config: Config{InterfaceRules: rules, Port: 1080}, zeroConfig: true}
	if err := p.saveConfig(); err != nil {
		t.Fatal(err)
	}
	p.Config = Config{}
	if err := p.loadConfig(); err != nil {
		t.Fatal(err)
	}
	p.interfaceCache = newInterfaceCache(func(string) (int, string, error) { return 0, "", errors.New("offline") })
	for host, want := range map[string]string{"site.test": "vpn", "WWW.Site.Test.": "vpn", "notsite.test": "wifi", "site.test.example": "wifi", "sub.site.test": "wifi", "localhost": "", "127.0.0.1": ""} {
		if r := p.routeWithRules(host, e); r.iface != want || want == "vpn" && r.alternative != "" {
			t.Fatal(host, r)
		}
	}
	if r := p.routeWithRules("site.test", nil); r.iface != "vpn" {
		t.Fatal(r)
	}
	p.interfaceCache = newInterfaceCache(func(string) (int, string, error) { return 7, "192.0.2.5", nil })
	if r := p.routeWithRules("x.sub.site.test", e); r.iface != "other" {
		t.Fatal(r)
	}
	e.paths.hosts = map[string]string{"site.test": "wifi"}
	if r := p.routeWithRules("site.test", e); r.rule != "VPN protection" {
		t.Fatal(r)
	}
}
func TestInvalidInterfaceRules(t *testing.T) {
	for _, d := range []string{"https://site.test", "*.site.test", "site.test:443", "localhost", "x.local", "1.2.3.4", "bad..test", "-a.test", "SITE.TEST."} {
		if normalizeRules([]InterfaceRule{{"site.test", "vpn", false}, {d, "wifi", true}}) == nil {
			t.Fatal(d)
		}
	}
	if normalizeRules([]InterfaceRule{{"site.test", " ", true}}) == nil {
		t.Fatal("blank interface")
	}
}
