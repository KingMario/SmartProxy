package main

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (p *ProxyServer) loadGFWList() error {
	p.mu.RLock()
	url := p.Config.GFWListURL
	p.mu.RUnlock()

	var raw []byte
	var err error

	if strings.HasPrefix(url, "@") || (!strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://")) {
		path := strings.TrimPrefix(url, "@")
		if !filepath.IsAbs(path) {
			path = filepath.Join(filepath.Dir(p.configPath), path)
		}
		raw, err = os.ReadFile(path)
		if err != nil {
			return err
		}
	} else {
		resp, err := http.Get(url)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		raw, err = io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
	}

	return p.installDomains(parseDomains(raw))
}

func parseDomains(raw []byte) map[string]bool {
	decoded, err := base64.StdEncoding.DecodeString(string(raw))
	content := ""
	if err == nil {
		content = string(decoded)
	} else {
		content = string(raw)
	}

	domains := make(map[string]bool)
	// A false entry is an explicit domain exception. Never widen a
	// path-specific exception to all traffic for its host.
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.ToLower(strings.TrimSpace(scanner.Text()))
		line, except := strings.CutPrefix(line, "@@")
		anchored := strings.HasPrefix(line, "||")
		if except && !anchored || anchored && strings.Contains(line, "://") {
			continue
		}
		line = strings.TrimLeft(line, "|.")
		line = strings.TrimPrefix(strings.TrimPrefix(line, "https://"), "http://")
		if except {
			line = strings.TrimSuffix(line, "^")
		} else {
			line = strings.TrimPrefix(line, "*.")
			if i := strings.IndexAny(line, "/^?"); i >= 0 {
				if !strings.Contains(line[:i], ".") && line[i:] != "^" {
					continue
				}
				line = line[:i]
			}
		}
		host := strings.TrimSuffix(line, ".")
		if !validListHost(host, anchored) {
			continue
		}
		if _, exists := domains[host]; !exists || except {
			domains[host] = !except
		}
	}
	for _, include := range domains {
		if include {
			return domains
		}
	}
	return nil
}

func validListHost(host string, anchored bool) bool {
	if len(host) > 253 || !anchored && !strings.Contains(host, ".") {
		return false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if !domainLabel.MatchString(label) {
			return false
		}
	}
	tld := labels[len(labels)-1]
	return len(tld) >= 2 && (strings.HasPrefix(tld, "xn--") || strings.Trim(tld, "abcdefghijklmnopqrstuvwxyz") == "")
}

// Include the last label for explicitly anchored TLD rules. Exceptions
// override positive matches, including those inherited from a parent.
func listCoverage(domains map[string]bool, host string) (listed, excepted bool) {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for {
		if include, ok := domains[host]; ok {
			if !include {
				return false, true
			}
			listed = true
		}
		_, rest, more := strings.Cut(host, ".")
		if !more {
			return listed, false
		}
		host = rest
	}
}

func (p *ProxyServer) installDomains(domains map[string]bool) error {
	if len(domains) == 0 {
		return fmt.Errorf("empty GFWList")
	}
	p.mu.Lock()
	p.GFWDomains = domains
	p.mu.Unlock()
	p.addLog(fmt.Sprintf("Loaded %d domains from GFWList", len(domains)))
	return nil
}

func (p *ProxyServer) isGFWDomain(host string) bool {
	host = strings.ToLower(host)
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.isGFWDomainLocked(host)
}

func (p *ProxyServer) isGFWDomainLocked(host string) bool {
	for _, domain := range p.Config.ExtraGFWDomains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	listed, _ := listCoverage(p.GFWDomains, host)
	return listed
}

func (p *ProxyServer) isBypassDomain(host string) bool {
	host = strings.ToLower(host)
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, domain := range p.Config.BypassDomains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func (p *ProxyServer) isCompanyDomain(host string) bool {
	host = strings.ToLower(host)
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, domain := range p.Config.CompanyDomains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func (p *ProxyServer) selectIface(host string) string {
	return p.selectRoute(host).iface
}

type outboundRoute struct {
	autoPhysical bool // Auto physical rule, distinct from pinning a named NIC
	exits        []string
	fallback     bool
	alternative  string
	rule         string
	iface        string
	dns          string
	bootstrap    []string
	upstream     string
}

func matchesDomains(host string, domains []string) bool {
	for _, domain := range domains {
		domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
		if domain != "" && (host == domain || strings.HasSuffix(host, "."+domain)) {
			return true
		}
	}
	return false
}

// Take one configuration snapshot so DNS and the connection choose the same route.
func (p *ProxyServer) selectRoute(host string) outboundRoute {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	p.mu.RLock()
	defer p.mu.RUnlock()
	cfg := p.Config
	route := outboundRoute{rule: "Default", iface: cfg.DefaultIface, dns: cfg.DefaultDNS, bootstrap: cfg.DefaultDNSBootstrap}
	switch {
	case matchesDomains(host, cfg.BypassDomains):
		route.rule = "Bypass"
	case matchesDomains(host, cfg.CompanyDomains) && cfg.CompanyIface != "":
		route = outboundRoute{rule: "Company", iface: cfg.CompanyIface, dns: cfg.CompanyDNS, bootstrap: cfg.CompanyDNSBootstrap}
	case net.ParseIP(host) != nil:
	case p.isGFWDomainLocked(host):
		route = outboundRoute{rule: "GFW", iface: cfg.GFWIface, dns: cfg.GFWDNS, bootstrap: cfg.GFWDNSBootstrap, upstream: cfg.GFWProxy}
	}
	// Only opt-in default domain traffic is eligible, even when a company
	// interface is temporarily unconfigured.
	if cfg.AutoAlternative != "" && route.rule == "Default" && cfg.DefaultIface != "" && cfg.AutoAlternative != cfg.DefaultIface && net.ParseIP(host) == nil && strings.Contains(host, ".") && !localHost(host) && !matchesDomains(host, cfg.CompanyDomains) {
		route.alternative = cfg.AutoAlternative
	}
	route.bootstrap = append([]string(nil), route.bootstrap...)
	return route
}
