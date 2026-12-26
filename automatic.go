package main

import (
	"encoding/json"
	"net/netip"
	"os"
	"strings"
)

func operationalConfig(c Config) Config {
	return Config{Port: c.Port, AutoStart: c.AutoStart, VerboseLog: c.VerboseLog, InterfaceRules: c.InterfaceRules, Hybrid: c.Hybrid}
}

// Preserve dormant settings for rollback, including unrecognized fields.
func saveOperationalConfig(path string, c Config) error {
	fields := map[string]json.RawMessage{}
	data, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(data, &fields); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	fields["port"], _ = json.Marshal(c.Port)
	fields["autoStart"], _ = json.Marshal(c.AutoStart)
	fields["verboseLog"], _ = json.Marshal(c.VerboseLog)
	fields["interfaceRules"], _ = json.Marshal(c.InterfaceRules)
	fields["hybrid"], _ = json.Marshal(c.Hybrid)
	data, err = json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

func automaticRoute(host string, e *networkEpoch) outboundRoute {
	system := outboundRoute{rule: "System"}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if e == nil || e.physical == "" || !strings.Contains(host, ".") || strings.HasSuffix(host, ".local") || localHost(host) {
		return system
	}
	if ip, err := netip.ParseAddr(host); err == nil && !publicVPNAddress(ip) {
		return system
	}
	route := outboundRoute{rule: "Default", iface: e.physical}
	route.alternative = e.paths.alternative
	if e.paths.hosts[host] == e.physical {
		return outboundRoute{rule: "VPN protection", iface: e.physical}
	}
	if e.paths.specific(host) {
		return system
	}
	return route
}

func internalIP(s string) bool {
	ip, err := netip.ParseAddr(s)
	return err == nil && ip.Is4() && !publicVPNAddress(ip)
}

func internalAnswers(ips []string, paths routeTopology) []string {
	var internal []string
	for _, s := range ips {
		if internalIP(s) || paths.specific(s) {
			internal = append(internal, s)
		}
	}
	return internal
}
