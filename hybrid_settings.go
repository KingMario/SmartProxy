package main

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Keep active overrides separate from retired configuration keys. Switching
// an override off preserves its value without applying it on the next launch.
type hybridDNS struct {
	Endpoint  string   `json:"endpoint"`
	Bootstrap []string `json:"bootstrap"`
}
type hybridSettings struct {
	UseDNS      bool      `json:"useDNS"`
	Default     hybridDNS `json:"default"`
	GFW         hybridDNS `json:"gfw"`
	UseUpstream bool      `json:"useUpstream"`
	Upstream    string    `json:"upstream"`
	FixedHTTP   bool      `json:"fixedHTTP"`
}

func (s hybridSettings) validate(port int) error {
	if s.UseDNS {
		for _, d := range []hybridDNS{s.Default, s.GFW} {
			if d.Endpoint == "" && len(d.Bootstrap) == 0 {
				continue
			}
			if err := validateFixedDoH(d.Endpoint, d.Bootstrap); err != nil {
				return fmt.Errorf("hybrid DoH requires an HTTPS URL and bootstrap IPv4 addresses")
			}
		}
	}
	if s.Upstream != "" || s.UseUpstream {
		addr := proxyAddress(s.Upstream)
		host, raw, err := net.SplitHostPort(addr)
		n, parseErr := strconv.Atoi(raw)
		if err != nil || parseErr != nil || n < 1 || n > 65535 || host == "" || strings.ContainsAny(host, " \t\r\n/@?#") {
			return fmt.Errorf("enter an HTTP proxy as host:port without credentials")
		}
		if s.UseUpstream && (proxyPorts{configured: port}).self(addr) {
			return errProxyLoop
		}
	}
	return nil
}
