package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const (
	historyTTL      = 7 * 24 * time.Hour
	historyFresh    = 24 * time.Hour
	historyLimit    = 4096 // hourly aggregates, across all environments
	historyVersion  = 1
	historyMaxBytes = 8 << 20
)

type networkEpoch struct {
	lifetime     context.Context
	cancel       context.CancelFunc
	choices      *exitCache
	hardware     []string
	privateNames *privateDNSNames
	portal       *portalState
	paths        routeTopology
	physical     string
	id           string
	profiles     []adapterProfile
}

type historyKey struct {
	Environment string `json:"environment"`
	qualityKey
}

type historyIndex struct {
	historyKey
	Hour int64 `json:"hour"`
}

type historyStats struct {
	tlsCounts
	tlsEvidence
	Attempts   uint64        `json:"attempts"`
	Success    uint64        `json:"success"`
	Timeouts   uint64        `json:"timeouts"`
	DNSCount   uint64        `json:"dnsCount"`
	SetupTotal time.Duration `json:"setupNs"`
	DNSTotal   time.Duration `json:"dnsNs"`
	TCPTotal   time.Duration `json:"tcpNs"`
	LastFailed bool          `json:"lastFailed,omitempty"`
	LastSeen   time.Time     `json:"lastSeen"`
}

type historyBucket struct {
	historyIndex
	historyStats
}

type historyFile struct {
	Version int             `json:"version"`
	Buckets []historyBucket `json:"buckets"`
}

type historyRow struct {
	historyKey
	historyStats
	Stale bool `json:"stale"`
}

type historyActivity struct {
	Attempts uint64 `json:"attempts"`
	Failed   uint64 `json:"failed"`
}

type historyView struct {
	selected     []historyBucket            // scoped hourly observations for local diagnostics only
	Activity     map[string]historyActivity `json:"-"`
	Insights     *routeInsights             `json:"insights,omitempty"`
	Current      string                     `json:"current"`
	Environments []string                   `json:"environments"`
	Rows         []historyRow               `json:"rows"`
	Warning      string                     `json:"warning,omitempty"`
	Saved        time.Time                  `json:"saved"`
}

type routeHistory struct {
	path       string
	current    atomic.Pointer[networkEpoch]
	changes    chan struct{}
	disk       sync.Mutex // serialize saves and deletes, never held by a dial
	mu         sync.Mutex
	buckets    map[historyIndex]historyStats
	dirty      bool
	unreadable bool
	warning    string
	saved      time.Time
}

func newRouteHistory(path string) *routeHistory {
	return &routeHistory{path: path, buckets: make(map[historyIndex]historyStats), changes: make(chan struct{}, 1)}
}

func (h *routeHistory) epoch() *networkEpoch {
	if h == nil {
		return nil
	}
	e := h.current.Load()
	if e == nil || e.id == "" {
		return nil
	}
	return e
}

func (h *routeHistory) learn(epoch *networkEpoch, s qualitySample) {
	if h == nil || epoch == nil || s.key.Target == "Unknown" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	// Do not train on a dial that crossed a network change or a clear.
	if h.current.Load() != epoch {
		return
	}
	key := historyIndex{historyKey{epoch.id, s.key}, s.at.Unix() / 3600}
	a, ok := h.buckets[key]
	if !ok && len(h.buckets) >= historyLimit {
		var oldest historyIndex
		var seen time.Time
		for k, v := range h.buckets {
			if seen.IsZero() || v.LastSeen.Before(seen) {
				oldest, seen = k, v.LastSeen
			}
		}
		delete(h.buckets, oldest)
	}
	a.Attempts++
	if s.at.After(a.LastSeen) {
		a.LastSeen = s.at.UTC()
		a.LastFailed = s.failure != ""
	}
	if s.failure == "" {
		a.Success++
		a.SetupTotal += s.elapsed
		a.TCPTotal += s.tcp
		if s.hasDNS {
			a.DNSCount++
			a.DNSTotal += s.dns
		}
	} else if s.timeout {
		a.Timeouts++
	}
	h.buckets[key] = a
	h.dirty = true
}

// Drop the partial hour at the left edge rather than keep any expired data.
func (h *routeHistory) pruneLocked(now time.Time) {
	cutoff := now.Add(-historyTTL).Unix()
	for k, v := range h.buckets {
		if k.Hour*3600 < cutoff || v.LastSeen.After(now.Add(time.Minute)) {
			delete(h.buckets, k)
			h.dirty = true
		}
	}
}

func (h *routeHistory) view(now time.Time, requested string) historyView {
	return h.viewHours(now, requested, 0, 0)
}

// Bounds are inclusive UTC hours since epoch. An unbounded view also computes insights.
func (h *routeHistory) viewHours(now time.Time, requested string, first, last int64) historyView {
	h.mu.Lock()
	h.pruneLocked(now)
	v := historyView{Rows: []historyRow{}, Environments: []string{}, Warning: h.warning, Saved: h.saved}
	e := h.epoch()
	if e != nil {
		v.Current = e.id
	}
	if requested == "" {
		requested = v.Current
	}
	envs := map[string]bool{}
	if last != 0 {
		v.Activity = make(map[string]historyActivity)
	}
	var selected []historyBucket
	for k, b := range h.buckets {
		if last != 0 {
			if k.Hour < first || k.Hour > last {
				continue
			}
			activity := v.Activity[k.Environment]
			activity.Attempts += b.Attempts
			activity.Failed += b.Attempts - b.Success
			v.Activity[k.Environment] = activity
		}
		envs[k.Environment] = true
		if k.Environment == requested {
			selected = append(selected, historyBucket{k, b})
		}
	}
	h.mu.Unlock()
	if last == 0 && e != nil && requested == e.id && len(e.profiles) > 0 {
		v.Insights = analyzeRoutes(now, e.profiles, selected)
	}
	if last != 0 {
		v.selected = selected
	}
	// Keep aggregation and sorting off the dialers' critical path.
	groups := map[historyKey]*historyRow{}
	for _, b := range selected {
		r := groups[b.historyKey]
		if r == nil {
			r = &historyRow{historyKey: b.historyKey}
			groups[b.historyKey] = r
		}
		r.TLSLikely += b.TLSLikely
		r.TLSFailed += b.TLSFailed
		r.Attempts += b.Attempts
		r.Success += b.Success
		r.Timeouts += b.Timeouts
		r.DNSCount += b.DNSCount
		r.SetupTotal += b.SetupTotal
		r.DNSTotal += b.DNSTotal
		r.TCPTotal += b.TCPTotal
		if b.LastSeen.After(r.LastSeen) {
			r.LastSeen = b.LastSeen
		}
	}
	for id := range envs {
		v.Environments = append(v.Environments, id)
	}
	sort.Slice(v.Environments, func(i, j int) bool {
		a, b := v.Environments[i], v.Environments[j]
		if v.Activity[a].Failed != v.Activity[b].Failed {
			return v.Activity[a].Failed > v.Activity[b].Failed
		}
		return a < b
	})
	for _, row := range groups {
		row.Stale = !row.LastSeen.After(now.Add(-historyFresh))
		v.Rows = append(v.Rows, *row)
	}
	sort.Slice(v.Rows, func(i, j int) bool { return v.Rows[i].LastSeen.After(v.Rows[j].LastSeen) })
	return v
}

func (h *routeHistory) load(now time.Time) error {
	f, err := os.Open(h.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, historyMaxBytes+1))
	if err != nil {
		return err
	}
	var file historyFile
	if len(data) > historyMaxBytes || json.Unmarshal(data, &file) != nil || file.Version != historyVersion || file.Buckets == nil || len(file.Buckets) > historyLimit {
		return errors.New("invalid or unsupported route history")
	}
	loaded := make(map[historyIndex]historyStats, len(file.Buckets))
	for _, b := range file.Buckets {
		if len(b.Environment) != 16 || qualityTarget(b.Target) != b.Target || b.Target == "Unknown" ||
			b.Hour != b.LastSeen.Unix()/3600 || b.Attempts == 0 || b.Success > b.Attempts ||
			b.TLSLikely > b.Success || b.TLSFailed > b.Success-b.TLSLikely || b.Timeouts > b.Attempts-b.Success || b.DNSCount > b.Success ||
			b.SetupTotal < 0 || b.TCPTotal < 0 || b.DNSTotal < 0 {
			return errors.New("invalid route history bucket")
		}
		loaded[b.historyIndex] = b.historyStats
	}
	h.buckets = loaded
	h.pruneLocked(now)
	if info, err := f.Stat(); err == nil {
		h.saved = info.ModTime()
	}
	return nil
}

func writeHistory(path string, data historyFile) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".route-history-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (h *routeHistory) flush(now time.Time) error {
	h.disk.Lock()
	defer h.disk.Unlock()
	h.mu.Lock()
	h.pruneLocked(now)
	if !h.dirty || h.unreadable {
		h.mu.Unlock()
		return nil
	}
	file := historyFile{Version: historyVersion, Buckets: make([]historyBucket, 0, len(h.buckets))}
	for key, v := range h.buckets {
		file.Buckets = append(file.Buckets, historyBucket{key, v})
	}
	h.dirty = false
	h.mu.Unlock()
	err := writeHistory(h.path, file)
	h.mu.Lock()
	defer h.mu.Unlock()
	if err != nil {
		h.warning = "History save failed. Retrying automatically."
		h.dirty = true
		return err
	}
	h.warning = ""
	h.saved = now
	return nil
}

func (h *routeHistory) clear() error {
	h.disk.Lock()
	defer h.disk.Unlock()
	if err := os.Remove(h.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.epoch(); e != nil {
		fresh := *e
		fresh.choices = &exitCache{}
		h.current.CompareAndSwap(e, &fresh)
	}
	clear(h.buckets)
	h.dirty, h.unreadable = false, false
	h.warning = ""
	h.saved = time.Time{}
	return nil
}

func (p *ProxyServer) handleHistory(w http.ResponseWriter, r *http.Request) {
	if !allowObservation(w, r) {
		return
	}
	h := p.quality.history
	if h == nil {
		http.Error(w, "History unavailable", http.StatusServiceUnavailable)
		return
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodDelete:
		if err := h.clear(); err != nil {
			http.Error(w, "Cannot clear route history", http.StatusInternalServerError)
			return
		}
	default:
		w.Header().Set("Allow", "GET, DELETE")
		http.Error(w, "GET or DELETE only", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	v := h.view(time.Now(), r.URL.Query().Get("environment"))
	if v.Insights != nil && connectionMonitorSupported {
		v.Insights.VPNEnabled = p.zeroConfig
		e := h.epoch()
		if e == nil || e.id != v.Current {
			v.Insights.Unavailable = true
			json.NewEncoder(w).Encode(v)
			return
		}
		v.Insights.VPNExit = e.physical
		v.Insights.Alternative = e.paths.alternative
		rows, err := p.connectionSnapshot()
		if err != nil {
			v.Insights.Unavailable = true
		} else {
			v.Insights.Tunnels = tunnelPaths(rows, v.Insights.Adapters, e.paths)
		}
	}
	json.NewEncoder(w).Encode(v)
}
