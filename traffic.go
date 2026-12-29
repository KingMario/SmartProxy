package main

import (
	"context"
	"net"
	"sync"
	"time"
)

type TrafficBytes struct {
	Uploaded   int64 `json:"uploaded"`
	Downloaded int64 `json:"downloaded"`
}

type TrafficRate struct {
	UpRate   float64 `json:"upRate"`
	DownRate float64 `json:"downRate"`
}

type trafficKey struct {
	pid           uint32
	local, remote string
	entry         string
}

type trafficSampler struct {
	mu       sync.Mutex
	last     time.Time
	previous map[trafficKey]TrafficBytes
	rates    map[trafficKey]*TrafficRate
}

// Only the local Connections endpoint requests system counters.
func (s *trafficSampler) sample(ctx context.Context, rows []observedConnection, console net.Addr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if console != nil {
		excludeConsole(rows, console.String())
	}
	fillSystemTraffic(ctx, rows)
	if ctx.Err() != nil {
		return
	}
	s.update(rows, time.Now())
}

func excludeConsole(rows []observedConnection, endpoint string) {
	if endpoint == "" {
		return
	}
	for i := range rows {
		if rows[i].Local == endpoint || rows[i].Remote == endpoint {
			rows[i].Excluded = true
		}
	}
}

func (s *trafficSampler) update(rows []observedConnection, now time.Time) {
	elapsed := now.Sub(s.last)
	// Closely spaced refreshes from multiple tabs share a rate sample.
	advance := s.previous == nil || elapsed >= 400*time.Millisecond
	current := make(map[trafficKey]TrafficBytes, len(rows))
	rates := make(map[trafficKey]*TrafficRate, len(rows))
	for i := range rows {
		row := &rows[i]
		if row.TrafficBytes == nil {
			continue
		}
		k := trafficKey{row.PID, row.Local, row.Remote, row.Entry}
		if !advance {
			row.TrafficRate = s.rates[k]
			continue
		}
		current[k] = *row.TrafficBytes
		if old, ok := s.previous[k]; ok && elapsed <= 4*time.Second && row.Uploaded >= old.Uploaded && row.Downloaded >= old.Downloaded {
			row.TrafficRate = &TrafficRate{float64(row.Uploaded-old.Uploaded) / elapsed.Seconds(), float64(row.Downloaded-old.Downloaded) / elapsed.Seconds()}
			rates[k] = row.TrafficRate
		}
	}
	if advance {
		s.previous = current
		s.rates = rates
		s.last = now
	}
}
