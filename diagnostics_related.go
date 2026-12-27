package main

import (
	"net"
	"time"
)

// Local hints for the domain picker. Never include them in model input.
// A history observation describes an entire bucket at its last seen time.
type domainObservation struct {
	rule    string
	Route   string `json:"route,omitempty"`
	Policy  string `json:"policy,omitempty"`
	Domain  string `json:"domain"`
	Entry   string `json:"entry"`
	At      int64  `json:"at"`
	Failed  bool   `json:"failed,omitempty"`
	Network int    `json:"network,omitempty"`
	Client  int    `json:"client,omitempty"`
}

func diagnosticHost(target string) string {
	host, _, err := net.SplitHostPort(target)
	if err != nil || normalizeRules([]InterfaceRule{{Domain: host, Interface: "check"}}) != nil {
		return ""
	}
	return host
}

func liveObservations(now time.Time, samples []qualitySample) []domainObservation {
	cutoff := now.Add(-qualityWindow)
	var out []domainObservation
	networks := map[string]int{}
	for _, s := range samples {
		if s.at.Before(cutoff) {
			continue
		}
		host := diagnosticHost(s.key.Target)
		if host == "" {
			continue
		}
		if networks[s.environment] == 0 {
			networks[s.environment] = len(networks) + 1
		}
		out = append(out, domainObservation{
			rule: s.key.Rule, Route: s.key.Route, Domain: host, Entry: s.key.Entry, At: s.at.Add(-s.elapsed).Unix(), Network: networks[s.environment],
			Failed: s.failure != "" || s.meter != nil && s.meter.tlsResult.Load() == tlsFailed,
		})
	}
	return out
}

// Active sockets provide supporting evidence only. Never infer ownership
// when different processes currently access the same host on this entry.
func annotateActiveClients(events []domainObservation, connections []observedConnection) {
	type endpoint struct{ domain, entry string }
	clients := map[uint32]int{}
	owners := map[endpoint]int{}
	for _, c := range connections {
		if c.PID == 0 || c.Entry == "" {
			continue
		}
		host := diagnosticHost(c.Target)
		if host == "" {
			continue
		}
		if clients[c.PID] == 0 {
			clients[c.PID] = len(clients) + 1
		}
		key := endpoint{host, c.Entry}
		if previous, ok := owners[key]; ok && previous != clients[c.PID] {
			owners[key] = 0
		} else {
			owners[key] = clients[c.PID]
		}
	}
	for i, e := range events {
		events[i].Client = owners[endpoint{e.Domain, e.Entry}]
	}
}

// Compare the current list with the policy actually observed. Historical
// traffic may predate a list update or a change to manual rules.
func (p *ProxyServer) annotateCoverage(s *diagnosticSnapshot) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if !p.zeroConfig || len(p.GFWDomains) == 0 {
		return
	}
	s.Coverage = make(map[string]string)
	for i := range s.Observations {
		o := &s.Observations[i]
		status := s.Coverage[o.Domain]
		if status == "" {
			listed, excluded := listCoverage(p.GFWDomains, o.Domain)
			status = "unlisted"
			if listed {
				status = "listed"
			} else if excluded {
				status = "exception"
			}
			s.Coverage[o.Domain] = status
		}
		if (o.Entry != "HTTP" && o.Entry != "SOCKS5") || o.Route == "" || o.Route == "System" || o.Route == "Upstream" {
			continue
		}
		if o.rule == "GFW" && status == "listed" && !o.Failed {
			o.Policy = "vpn"
		} else if o.rule == "Default" && status == "unlisted" && matchingInterfaceRule(o.Domain, p.Config.InterfaceRules).Interface == "" {
			o.Policy = "candidate"
		}
	}
}
