package main

import (
	"slices"
	"time"
)

// browserObservation deliberately has no URL, free-form error or header fields.
type browserObservation struct {
	Domain   string `json:"domain"`
	At       int64  `json:"at"`
	Kind     string `json:"kind"`
	Status   int    `json:"status"`
	Protocol string `json:"protocol"`
	Issue    string `json:"issue"`
	Duration *int   `json:"durationMs"`
	Wait     *int   `json:"waitMs"`
	DNS      *int   `json:"dnsMs"`
	Connect  *int   `json:"connectMs"`
	TLS      *int   `json:"tlsMs"`
}

func validBrowserReport(rows []browserObservation, found map[string]bool, window *diagnosticWindow, now time.Time) bool {
	if len(rows) > 40 {
		return false
	}
	first, last := now.Add(-qualityWindow).UnixMilli(), now.UnixMilli()
	if window != nil {
		first = window.First * 3600000
		last = min(last, (window.Last+1)*3600000-1)
	}
	for _, r := range rows {
		if !found[r.Domain] || r.At < first || r.At > last ||
			(r.Status != 0 && (r.Status < 100 || r.Status > 599)) ||
			!slices.Contains([]string{"document", "script", "stylesheet", "image", "font", "xhr", "fetch", "media", "other"}, r.Kind) ||
			!slices.Contains([]string{"http/1.0", "http/1.1", "h2", "h3", "unknown"}, r.Protocol) ||
			!slices.Contains([]string{"none", "unknown", "network", "timeout", "blocked", "aborted"}, r.Issue) {
			return false
		}
		for _, v := range []*int{r.Duration, r.Wait, r.DNS, r.Connect, r.TLS} {
			if v != nil && (*v < 0 || *v > 3600000) {
				return false
			}
		}
	}
	return true
}
