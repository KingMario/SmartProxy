package main

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

const manualRule = "Interface rule"

type InterfaceRule struct {
	Domain    string `json:"domain"`
	Interface string `json:"interface"`
	Fallback  bool   `json:"fallback"`
}

var domainLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func normalizeRules(rules []InterfaceRule) error {
	seen := map[string]bool{}
	for i := range rules {
		r := &rules[i]
		host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.Domain), "."))
		r.Domain = host
		r.Interface = strings.TrimSpace(r.Interface)
		if r.Interface == "" || strings.ContainsAny(r.Interface, "\r\n\x00") {
			return fmt.Errorf("select an interface for rule %d", i+1)
		}
		if !strings.Contains(host, ".") || len(host) > 253 || net.ParseIP(host) != nil || strings.HasSuffix(host, ".local") || localHost(host) {
			return fmt.Errorf("enter a public domain for rule %d", i+1)
		}
		for _, label := range strings.Split(host, ".") {
			if !domainLabel.MatchString(label) {
				return fmt.Errorf("invalid domain in rule %d", i+1)
			}
		}
		if seen[host] {
			return fmt.Errorf("duplicate domain %s", host)
		}
		seen[host] = true
	}
	return nil
}

// Most specific match, with subdomains only at a label boundary.
func matchingInterfaceRule(host string, rules []InterfaceRule) InterfaceRule {
	var match InterfaceRule
	for _, r := range rules {
		if len(r.Domain) > len(match.Domain) && (host == r.Domain || strings.HasSuffix(host, "."+r.Domain)) {
			match = r
		}
	}
	return match
}

func (p *ProxyServer) routeWithRules(host string, e *networkEpoch) outboundRoute {
	base := automaticRoute(host, e)
	if base.rule == "VPN protection" || net.ParseIP(host) != nil {
		return base
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if !strings.Contains(host, ".") || localHost(host) || strings.HasSuffix(host, ".local") {
		return base
	}
	p.mu.RLock()
	match := matchingInterfaceRule(host, p.Config.InterfaceRules)
	settings := p.Config.Hybrid
	gfw := p.isGFWDomainLocked(host)
	p.mu.RUnlock()
	if e != nil && e.privateNames.known(host, false) {
		return outboundRoute{rule: "System"}
	}
	switch match.Interface {
	case "@physical":
		if e != nil && e.physical != "" {
			return outboundRoute{rule: manualRule, iface: e.physical, autoPhysical: true}
		}
		if !match.Fallback {
			return outboundRoute{rule: manualRule, exits: []string{}}
		}
	case "@vpn":
		gfw = true
	case "":
	default:
		if !match.Fallback {
			return outboundRoute{rule: manualRule, iface: match.Interface}
		}
		info, err := p.resolveInterface(match.Interface, true)
		if err == nil && info.index > 0 && info.ip != "" {
			return outboundRoute{rule: manualRule, iface: match.Interface}
		}
	}
	route := outboundRoute{rule: "Default", iface: base.iface, exits: e.candidates(gfw)}
	dns := settings.Default
	if gfw {
		route.rule = "GFW"
		route.fallback = true
		dns = settings.GFW
		if match.Interface == "@vpn" {
			route.rule = manualRule
			route.fallback = match.Fallback
		} else if settings.UseUpstream {
			route.upstream = settings.Upstream
		}
		if route.exits == nil {
			route.exits = []string{}
		}
	} else if len(route.exits) == 0 {
		return base
	}
	if settings.UseDNS {
		route.dns, route.bootstrap = dns.Endpoint, dns.Bootstrap
	}
	return route
}
