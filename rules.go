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
	"regexp"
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
	domainRegex := regexp.MustCompile(`([A-Za-z0-9.-]+\.[A-Za-z]{2,})$`)
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "!") || strings.HasPrefix(line, "[") || strings.HasPrefix(line, "@@") {
			continue
		}
		line = strings.TrimLeft(line, "|.")
		line = strings.TrimPrefix(strings.TrimPrefix(line, "https://"), "http://")
		for _, sep := range []string{"/", "^", "*", "?"} {
			if idx := strings.Index(line, sep); idx != -1 {
				line = line[:idx]
			}
		}
		line = strings.Trim(line, ".")
		match := domainRegex.FindStringSubmatch(line)
		if len(match) > 1 {
			domains[strings.ToLower(match[1])] = true
		}
	}
	return domains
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
	if p.GFWDomains[host] {
		return true
	}
	for _, domain := range p.Config.ExtraGFWDomains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	parts := strings.Split(host, ".")
	for i := 0; i < len(parts)-1; i++ {
		suffix := strings.Join(parts[i:], ".")
		if p.GFWDomains[suffix] {
			return true
		}
	}
	return false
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
	exits       []string
	fallback    bool
	alternative string
	rule        string
	iface       string
	dns         string
	bootstrap   []string
	upstream    string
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
