package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
)

type dnsCacheRow struct {
	Domain    string   `json:"domain"`
	Interface string   `json:"interface"`
	Source    string   `json:"source"`
	IPs       []string `json:"ips"`
	ExpiresAt int64    `json:"expiresAt"`
}

// Expose only display metadata captured at lookup time. Endpoint paths and
// bootstrap configurations can contain private information.
func (r *routedDNSResolver) cacheRows(rows []dnsCacheRow, flush bool) []dnsCacheRow {
	r.mu.Lock()
	defer r.mu.Unlock()
	if flush {
		// Prevent an outstanding lookup from putting the old answer back.
		r.generation++
		clear(r.cache)
		return rows
	}
	now := r.now()
	for k, v := range r.cache {
		if !now.Before(v.expires) {
			continue
		}
		info := k.binding.info
		label := v.iface
		if info.index > 0 {
			if label == "" {
				label = fmt.Sprintf("#%d", info.index)
			}
		} else if label == "" {
			label = "System"
		}
		if info.ip != "" {
			label += " · " + info.ip
		}
		rows = append(rows, dnsCacheRow{Domain: k.host, Interface: label, Source: v.source, IPs: append([]string(nil), v.ips...), ExpiresAt: v.expires.UnixMilli()})
	}
	return rows
}

func (p *ProxyServer) handleDNSCache(w http.ResponseWriter, r *http.Request) {
	if !allowObservation(w, r) {
		return
	}
	flush := r.Method == http.MethodDelete
	if r.Method != http.MethodGet && !flush {
		w.Header().Set("Allow", "GET, DELETE")
		http.Error(w, "GET or DELETE only", http.StatusMethodNotAllowed)
		return
	}
	p.initDNS()
	rows := p.dns.cacheRows([]dnsCacheRow{}, flush)
	rows = p.fixedDNS.cacheRows(rows, flush)
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Domain != b.Domain {
			return a.Domain < b.Domain
		}
		if a.Interface != b.Interface {
			return a.Interface < b.Interface
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.ExpiresAt < b.ExpiresAt
	})
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(rows)
}
