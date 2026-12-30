package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	qualityWindow = 30 * time.Minute
	qualityLimit  = 2048
)

type qualityKey struct {
	Target string `json:"target"`
	Entry  string `json:"entry"`
	Rule   string `json:"rule"`
	Route  string `json:"route"`
}

// One trace per logical dial. Retries add time, never extra outcomes.
type dialTrace struct {
	recorder *routeRecorder
	final    bool
	// Shared only between interface attempts for this one target.
	fallback      *fallbackState
	systemDNSErr  error
	portalAnswers []string // freshly checked physical answers for this dial only
	systemChecked bool
	systemAnswers []string // immutable, shared only within this dial
	shortAttempt  bool
	epoch         *networkEpoch
	route         string
	dns, tcp      time.Duration
	hasDNS        bool
	stage         string
}

func (d *dialTrace) startDNS() func() {
	d.stage = "DNS"
	d.hasDNS = true
	start := time.Now()
	return func() { d.dns += time.Since(start) }
}

func (d *dialTrace) startTCP() func() {
	d.stage = "TCP"
	start := time.Now()
	return func() { d.tcp += time.Since(start) }
}

type transferTotals struct {
	up, down int64
	elapsed  time.Duration
}

type transferMeter struct {
	requestID            string
	portal               *portalState
	portalPeer           string
	pendingHTTP          func()
	tlsResult            atomic.Int32
	reportTLS            func(int32)
	slowHello            func()
	uploaded, downloaded atomic.Int64
	started              time.Time
	result               atomic.Pointer[transferTotals]
}

func (m *transferMeter) finish(up, down int64) {
	m.result.Store(&transferTotals{up, down, time.Since(m.started)})
}

type qualitySample struct {
	recorder          *routeRecorder
	remote            string
	environment       string
	key               qualityKey
	at                time.Time
	elapsed, dns, tcp time.Duration
	hasDNS, timeout   bool
	failure, source   string
	meter             *transferMeter
}

// Bounded across all destinations. No credentials, paths, raw errors or payloads.
type qualityLog struct {
	history *routeHistory
	mu      sync.Mutex
	samples []qualitySample
	next    int
}

func qualityTarget(target string) string {
	host, port, err := net.SplitHostPort(target)
	if err != nil || host == "" || len(host) > 255 || port == "" || len(port) > 5 || strings.ContainsAny(host, "/?#@\\ \t\r\n") {
		return "Unknown"
	}
	for _, c := range port {
		if c < '0' || c > '9' {
			return "Unknown"
		}
	}
	host = strings.ToLower(strings.TrimRight(host, "."))
	if host == "" || len(host) > 255 {
		return "Unknown"
	}
	return net.JoinHostPort(host, port)
}

func (q *qualityLog) record(start time.Time, key qualityKey, d dialTrace, conn net.Conn, err error) *transferMeter {
	now := time.Now()
	if key.Rule == "Captive portal" || d.epoch.quarantine(d.route) {
		if err != nil {
			return nil
		}
		return &transferMeter{started: now}
	}
	key.Target = qualityTarget(key.Target)
	key.Route = d.route
	if key.Route == "" {
		key.Route = "System"
	}
	s := qualitySample{key: key, at: now, elapsed: now.Sub(start), dns: d.dns, tcp: d.tcp, hasDNS: d.hasDNS}
	if d.final {
		s.recorder = d.recorder
	}
	if d.epoch != nil {
		s.environment = d.epoch.id
	}
	if err != nil {
		s.failure = d.stage
		if s.failure == "" {
			s.failure = "Interface"
		}
		var timeout interface{ Timeout() bool }
		s.timeout = errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout())
	} else {
		if a, ok := conn.LocalAddr().(*net.TCPAddr); ok {
			s.source = a.IP.String()
		}
		s.meter = &transferMeter{started: now}
	}
	if s.meter != nil {
		m := s.meter
		if s.recorder != nil {
			m.requestID = s.recorder.id
			if a, ok := conn.RemoteAddr().(*net.TCPAddr); ok && key.Route != "Upstream" {
				s.remote = a.IP.String()
			}
		}
		epoch, fallback := d.epoch, d.fallback
		var health *addressHealth
		var address addressKey
		if a, ok := conn.RemoteAddr().(*net.TCPAddr); ok && epoch != nil && key.Route != "Upstream" && publicVPNAddress(a.AddrPort().Addr()) && !epoch.paths.specific(a.IP.String()) {
			health = epoch.health(key.Route)
			address = addressKey{key.Target, key.Route, a.IP.String()}
			if health != nil {
				m.slowHello = func() {
					if !epoch.quarantine(key.Route) {
						health.tls(address, tlsFailed, time.Now())
					}
				}
			}
		}
		m.reportTLS = func(result int32) {
			m.tlsResult.Store(result)
			if epoch != nil && !epoch.quarantine(key.Route) {
				health.tls(address, result, time.Now())
				if fallback != nil {
					epoch.choices.fallbackTLS(fallback, result, time.Now())
				}
				q.history.observeTLS(epoch, historyIndex{historyKey{epoch.id, key}, now.Unix() / 3600}, result, time.Now())
			}
		}
	}
	// A successful TCP connection may still deliver a portal interception.
	if s.meter != nil && d.epoch != nil && d.epoch.portal != nil && key.Route == d.epoch.physical && (key.Entry == "HTTP" || key.Entry == "Fixed HTTP") {
		s.meter.pendingHTTP = func() {
			if !d.epoch.quarantine(key.Route) {
				q.add(s)
				q.history.learn(d.epoch, s)
			}
		}
	} else {
		q.add(s)
		q.history.learn(d.epoch, s)
	}
	return s.meter
}

func (q *qualityLog) add(s qualitySample) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.samples) < qualityLimit {
		q.samples = append(q.samples, s)
		return
	}
	q.samples[q.next] = s
	q.next = (q.next + 1) % qualityLimit
}

type qualityRow struct {
	tlsCounts
	qualityKey
	Attempts        int            `json:"attempts"`
	Success         int            `json:"success"`
	Timeouts        int            `json:"timeouts"`
	Failures        map[string]int `json:"failures"`
	LastSeen        time.Time      `json:"lastSeen"`
	LastSource      string         `json:"lastSource"`
	DNSCount        int            `json:"dnsCount"`
	DNSMs           float64        `json:"dnsMs"`
	TCPMs           float64        `json:"tcpMs"`
	MeanMs          float64        `json:"meanMs"`
	P50Ms           float64        `json:"p50Ms"`
	P95Ms           float64        `json:"p95Ms"`
	Completed       int            `json:"completed"`
	Uploaded        int64          `json:"uploaded"`
	Downloaded      int64          `json:"downloaded"`
	TransferSeconds float64        `json:"transferSeconds"`
	lastSuccess     time.Time
	times           []time.Duration
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func (q *qualityLog) snapshot(now time.Time) []qualityRow {
	return summarizeQuality(now, q.copySamples())
}

func (q *qualityLog) copySamples() []qualitySample {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]qualitySample(nil), q.samples...)
}

func summarizeQuality(now time.Time, samples []qualitySample) []qualityRow {
	groups := make(map[qualityKey]*qualityRow)
	cutoff := now.Add(-qualityWindow)
	for _, s := range samples {
		if s.at.Before(cutoff) {
			continue
		}
		r := groups[s.key]
		if r == nil {
			r = &qualityRow{qualityKey: s.key, Failures: map[string]int{}}
			groups[s.key] = r
		}
		r.Attempts++
		if s.at.After(r.LastSeen) {
			r.LastSeen = s.at
		}
		if s.failure != "" {
			r.Failures[s.failure]++
			if s.timeout {
				r.Timeouts++
			}
			continue
		}
		r.Success++
		if s.at.After(r.lastSuccess) {
			r.lastSuccess = s.at
			r.LastSource = s.source
		}
		r.times = append(r.times, s.elapsed)
		r.MeanMs += ms(s.elapsed)
		r.TCPMs += ms(s.tcp)
		if s.hasDNS {
			r.DNSCount++
			r.DNSMs += ms(s.dns)
		}
		r.count(s.meter.tlsResult.Load())
		if t := s.meter.result.Load(); t != nil {
			r.Completed++
			r.Uploaded += t.up
			r.Downloaded += t.down
			r.TransferSeconds += t.elapsed.Seconds()
		}
	}
	rows := make([]qualityRow, 0, len(groups))
	for _, r := range groups {
		if n := r.Success; n > 0 {
			sort.Slice(r.times, func(i, j int) bool { return r.times[i] < r.times[j] })
			r.MeanMs /= float64(n)
			r.TCPMs /= float64(n)
			if r.DNSCount > 0 {
				r.DNSMs /= float64(r.DNSCount)
			}
			r.P50Ms = (ms(r.times[(n-1)/2]) + ms(r.times[n/2])) / 2
			r.P95Ms = ms(r.times[(95*n-1)/100])
		}
		rows = append(rows, *r)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].LastSeen.After(rows[j].LastSeen) })
	return rows
}

func (p *ProxyServer) handleQuality(w http.ResponseWriter, r *http.Request) {
	if !allowObservation(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(p.quality.snapshot(time.Now()))
	case http.MethodDelete:
		p.quality.mu.Lock()
		p.quality.samples = nil
		p.quality.next = 0
		p.quality.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]qualityRow{})
	default:
		w.Header().Set("Allow", "GET, DELETE")
		http.Error(w, "GET or DELETE only", http.StatusMethodNotAllowed)
	}
}
