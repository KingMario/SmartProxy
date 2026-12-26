package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
)

// Config represents the proxy configuration
type Config struct {
	Hybrid              hybridSettings  `json:"hybrid"`
	InterfaceRules      []InterfaceRule `json:"interfaceRules,omitempty"`
	Port                int             `json:"port"`
	DefaultIface        string          `json:"defaultIface"`
	AutoAlternative     string          `json:"autoAlternative,omitempty"`
	GFWIface            string          `json:"gfwIface"`
	CompanyIface        string          `json:"companyIface"`
	GFWListURL          string          `json:"gfwlistUrl"`
	CompanyDomains      []string        `json:"companyDomains"`
	BypassDomains       []string        `json:"bypassDomains"`
	ExtraGFWDomains     []string        `json:"extraGfwDomains"`
	AutoStart           bool            `json:"autoStart"`
	HTTPProxyIface      string          `json:"httpProxyIface"`
	HTTPProxyDNS        []string        `json:"httpProxyDNS"`
	GFWProxy            string          `json:"gfwProxy"`
	VerboseLog          bool            `json:"verboseLog"`
	AutoUpdateGFWList   bool            `json:"autoUpdateGfwList"`
	DefaultDNS          string          `json:"defaultDNS"`
	DefaultDNSBootstrap []string        `json:"defaultDNSBootstrap"`
	GFWDNS              string          `json:"gfwDNS"`
	GFWDNSBootstrap     []string        `json:"gfwDNSBootstrap"`
	CompanyDNS          string          `json:"companyDNS"`
	CompanyDNSBootstrap []string        `json:"companyDNSBootstrap"`

	HTTPProxyDoHEnabled   bool     `json:"httpProxyDoHEnabled"`
	HTTPProxyDoH          string   `json:"httpProxyDoH"`
	HTTPProxyDoHBootstrap []string `json:"httpProxyDoHBootstrap"`
}

func (p *ProxyServer) saveConfig() error {
	p.mu.RLock()
	cfg := p.Config
	p.mu.RUnlock()
	if p.zeroConfig {
		return saveOperationalConfig(p.configPath, cfg)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p.configPath, data, 0644)
}

func (p *ProxyServer) loadConfig() error {
	data, err := os.ReadFile(p.configPath)
	if err != nil {
		return err
	}
	cfg := p.Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	if p.zeroConfig {
		cfg = operationalConfig(cfg)
	}
	if err := validateDNSConfig(cfg); err != nil {
		return fmt.Errorf("invalid DNS configuration: %w", err)
	}
	if (proxyPorts{configured: cfg.Port}).self(proxyAddress(cfg.GFWProxy)) {
		p.addLog("Ignored SmartProxy's own listener as GFW upstream")
		cfg.GFWProxy = ""
	}
	if err := validateHTTPProxyConfig(cfg); err != nil {
		return err
	}
	p.Config = cfg
	return nil
}

func validateHTTPProxyConfig(cfg Config) error {
	if err := cfg.Hybrid.validate(cfg.Port); err != nil {
		return err
	}
	if err := normalizeRules(cfg.InterfaceRules); err != nil {
		return err
	}
	if (proxyPorts{configured: cfg.Port}).self(proxyAddress(cfg.GFWProxy)) {
		return errProxyLoop
	}
	if cfg.Port == httpProxyPortConst || cfg.Port == directHTTPProxyPortConst {
		return fmt.Errorf("SOCKS5 port must differ from HTTP ports 17890 and 17891")
	}
	if cfg.HTTPProxyDoHEnabled {
		if err := validateFixedDoH(cfg.HTTPProxyDoH, cfg.HTTPProxyDoHBootstrap); err != nil {
			return err
		}
	}
	for _, server := range cfg.HTTPProxyDNS {
		ip := net.ParseIP(strings.TrimSpace(server))
		if ip == nil || ip.To4() == nil || ip.IsUnspecified() {
			return fmt.Errorf("HTTP proxy DNS servers must be IPv4 addresses")
		}
	}
	return nil
}

func validateFixedDoH(endpoint string, bootstrap []string) error {
	u, err := parseDNSEndpoint(endpoint)
	if err != nil || u == nil {
		return fmt.Errorf("port 17891 requires an HTTPS DoH URL")
	}
	if len(bootstrap) == 0 {
		return fmt.Errorf("port 17891 requires at least one DoH Bootstrap IPv4 address")
	}
	for _, addr := range bootstrap {
		ip := net.ParseIP(strings.TrimSpace(addr))
		if ip.To4() == nil || ip.IsUnspecified() {
			return fmt.Errorf("port 17891 DoH Bootstrap entries must be IPv4 addresses")
		}
	}
	return nil
}
