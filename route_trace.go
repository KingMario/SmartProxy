package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const traceLimit = 256
const stepLimit = 48

var tracePrefix = rand.Text()[:6]
var traceSequence atomic.Uint64

type routeStep struct {
	Start    int64    `json:"startMs"`
	Duration int64    `json:"durationMs"`
	Kind     string   `json:"kind"`
	Route    string   `json:"route"`
	Source   string   `json:"source,omitempty"`
	IPs      []string `json:"ips,omitempty"`
	Result   string   `json:"result"`
	Cached   bool     `json:"cached,omitempty"`
}

// One shared recorder per proxy dial. Losing race workers may complete after
// the winner is published, so snapshots copy the slice under its own lock.
type routeRecorder struct {
	id        string
	start     time.Time
	mu        sync.Mutex
	steps     []routeStep
	truncated bool
}

func newRouteRecorder(start time.Time) *routeRecorder {
	return &routeRecorder{id: fmt.Sprintf("%s-%06x", tracePrefix, traceSequence.Add(1)), start: start}
}

func traceResult(err error) string {
	var dns *net.DNSError
	var timeout interface{ Timeout() bool }
	switch {
	case err == nil:
		return "OK"
	case errors.Is(err, context.Canceled):
		return "Canceled"
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout():
		return "Timeout"
	case errors.As(err, &dns) && dns.IsNotFound:
		return "Not found"
	case strings.Contains(strings.ToLower(err.Error()), "refused"):
		return "Refused"
	default:
		return "Failed"
	}
}

func (rec *routeRecorder) add(start time.Time, step routeStep) {
	if rec == nil {
		return
	}
	step.Start = start.Sub(rec.start).Milliseconds()
	step.Duration = time.Since(start).Milliseconds()
	if step.Route == "" {
		step.Route = "System"
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.steps) >= stepLimit {
		rec.truncated = true
		return
	}
	if len(step.IPs) > 12 {
		step.IPs = step.IPs[:12]
		rec.truncated = true
	}
	step.IPs = append([]string(nil), step.IPs...)
	rec.steps = append(rec.steps, step)
}

func (rec *routeRecorder) tcp(start time.Time, route, ip string, err error) {
	if rec != nil {
		rec.add(start, routeStep{Kind: "TCP", Route: route, IPs: []string{ip}, Result: traceResult(err)})
	}
}

type dnsScopeKey struct{}
type dnsScope struct {
	recorder      *routeRecorder
	route, source string
}

func (d *dialTrace) dnsContext(ctx context.Context, source string) context.Context {
	if d.recorder == nil && d.route == "" && source != "Supplemental DoH" {
		return ctx
	}
	return context.WithValue(ctx, dnsScopeKey{}, dnsScope{d.recorder, d.route, source})
}
func noteDNS(ctx context.Context, start time.Time, source string, ips []string, err error, cached bool) {
	scope, ok := ctx.Value(dnsScopeKey{}).(dnsScope)
	if !ok || scope.recorder == nil {
		return
	}
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		err = context.Canceled
	}
	if source == "" {
		source = scope.source
	}
	scope.recorder.add(start, routeStep{Kind: "DNS", Route: scope.route, Source: source, IPs: ips, Result: traceResult(err), Cached: cached})
}

type routeReport struct {
	qualityKey
	ID        string      `json:"id"`
	At        time.Time   `json:"at"`
	Duration  int64       `json:"durationMs"`
	IP        string      `json:"ip,omitempty"`
	Failure   string      `json:"failure,omitempty"`
	TLS       string      `json:"tls,omitempty"`
	Steps     []routeStep `json:"steps"`
	Truncated bool        `json:"truncated,omitempty"`
}

func (q *qualityLog) reports(now time.Time) []routeReport {
	samples := q.copySamples()
	sort.Slice(samples, func(i, j int) bool { return samples[i].at.After(samples[j].at) })
	out := []routeReport{}
	for _, s := range samples {
		rec := s.recorder
		if rec == nil || s.at.Before(now.Add(-qualityWindow)) || diagnosticHost(s.key.Target) == "" {
			continue
		}
		r := routeReport{qualityKey: s.key, ID: rec.id, At: rec.start, Duration: s.at.Sub(rec.start).Milliseconds(), IP: s.remote, Failure: s.failure}
		if s.timeout {
			r.Failure += " timeout"
		}
		if s.meter != nil {
			switch s.meter.tlsResult.Load() {
			case tlsLikely:
				r.TLS = "Likely established"
			case tlsFailed:
				r.TLS = "Possible failure"
			}
		}
		rec.mu.Lock()
		r.Steps = append([]routeStep{}, rec.steps...)
		r.Truncated = rec.truncated
		rec.mu.Unlock()
		sort.SliceStable(r.Steps, func(i, j int) bool { return r.Steps[i].Start < r.Steps[j].Start })
		out = append(out, r)
		if len(out) == traceLimit {
			break
		}
	}
	return out
}

func (p *ProxyServer) handleTraces(w http.ResponseWriter, r *http.Request) {
	if !allowObservation(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(p.quality.reports(time.Now()))
}

// Use request-local IP aliases. Never pass the local request ID, resolver
// addresses, raw route names, URLs or IP literals to a model.
func traceEvidence(reports []routeReport, selected map[string]bool, alias func(string) string) []map[string]any {
	routeName := func(route string) string {
		if route == "System" {
			return "System"
		}
		return alias(route)
	}
	var out []map[string]any
	for _, r := range reports {
		host := diagnosticHost(r.Target)
		if !selected[host] {
			continue
		}
		names := map[string]string{}
		name := func(ip string) string {
			if ip == "" {
				return ""
			}
			if names[ip] == "" {
				names[ip] = fmt.Sprintf("IP%d", len(names)+1)
			}
			return names[ip]
		}
		var steps []routeStep
		for _, s := range r.Steps {
			if len(steps) >= 20 {
				r.Truncated = true
				break
			}
			s.Route = routeName(s.Route)
			s.Source, _, _ = strings.Cut(s.Source, " · ")
			ips := []string{}
			for _, ip := range s.IPs {
				ips = append(ips, name(ip))
			}
			s.IPs = ips
			steps = append(steps, s)
		}
		out = append(out, map[string]any{"domain": host, "entry": r.Entry, "route": routeName(r.Route), "winner": name(r.IP), "failure": r.Failure, "tls": r.TLS, "steps": steps, "truncated": r.Truncated})
		if len(out) == 8 {
			break
		}
	}
	return out
}
