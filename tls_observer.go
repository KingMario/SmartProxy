package main

import (
	"encoding/binary"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// Passive observations only. In TLS 1.3 encrypted alerts, handshake and
// application data all use outer type 23. Never claim certificate validation.
const (
	tlsUnknown int32 = iota
	tlsLikely
	tlsFailed
	tlsIgnored
)

type tlsRecord struct {
	header       [5]byte
	n, remaining int
	first        byte
}

type tlsObserver struct {
	helloAt                            time.Time
	slowHello                          func()
	done                               atomic.Bool
	mu                                 sync.Mutex
	client, server                     tlsRecord
	hello, reply, serverCCS, clientCCS bool
	clientData                         int
	records                            int
	report                             func(int32)
}

type observedReader struct {
	io.Reader
	observer *tlsObserver
	client   bool
}

func (r observedReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if !r.observer.done.Load() {
		r.observer.feed(r.client, b[:n], err != nil)
	}
	return n, err
}

func (o *tlsObserver) feed(client bool, p []byte, end bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done.Load() {
		return
	}
	r := &o.server
	if client {
		r = &o.client
	}
	for len(p) > 0 {
		if r.n < 5 {
			n := copy(r.header[r.n:], p)
			p = p[n:]
			r.n += n
			if r.n < 5 {
				break
			}
			r.remaining = int(binary.BigEndian.Uint16(r.header[3:]))
			if r.header[0] < 20 || r.header[0] > 23 || r.header[1] != 3 || r.header[2] > 3 || r.remaining < 1 || r.remaining > 18432 || o.records >= 64 {
				o.finish(tlsIgnored)
				return
			}
		}
		if len(p) == 0 {
			break
		}
		if r.remaining == int(binary.BigEndian.Uint16(r.header[3:])) {
			r.first = p[0]
		}
		n := min(len(p), r.remaining)
		p = p[n:]
		r.remaining -= n
		if r.remaining > 0 {
			break
		}
		r.n = 0
		o.records++
		if result := o.record(client, r); result != tlsUnknown {
			o.finish(result)
			return
		}
	}
	// Only a remote close after a complete ClientHello and before any
	// server reply is negative evidence. A client cancellation is ambiguous.
	if end {
		// Long client waits without even a ServerHello are a weak IP hint,
		// never a confirmed TLS failure in the route statistics.
		if client && o.hello && !o.reply && o.slowHello != nil && time.Since(o.helloAt) >= 4*time.Second {
			o.slowHello()
		}
		if !client && o.hello && !o.reply && o.server.n == 0 {
			o.finish(tlsFailed)
		} else {
			o.finish(tlsIgnored)
		}
	}
}

func (o *tlsObserver) finish(result int32) {
	o.done.Store(true)
	if result == tlsLikely || result == tlsFailed {
		o.report(result)
	}
}

func (o *tlsObserver) record(client bool, r *tlsRecord) int32 {
	kind := r.header[0]
	size := binary.BigEndian.Uint16(r.header[3:])
	if !o.hello {
		if !client || kind != 22 || r.first != 1 || size < 38 {
			return tlsIgnored
		}
		o.hello = true
		o.helloAt = time.Now()
		return tlsUnknown
	}
	if kind == 21 {
		if !client && !o.serverCCS && size == 2 && r.first == 2 {
			return tlsFailed
		}
		return tlsIgnored
	}
	if !o.reply {
		if client {
			return tlsUnknown
		} // possible 0-RTT
		if kind != 22 || r.first != 2 || size < 38 {
			return tlsIgnored
		}
		o.reply = true
		return tlsUnknown
	}
	switch kind {
	case 20:
		if client {
			o.clientCCS = true
		} else {
			o.serverCCS = true
		}
	case 22:
		if client && o.clientCCS {
			o.clientData = 1
		} // TLS 1.2 encrypted Finished
	case 23:
		if client {
			o.clientData++
		} else if o.clientData >= 2 {
			// TLS 1.2 Finished + request or TLS 1.3 encrypted Finished + request,
			// followed by a server record. A lone encrypted alert is insufficient.
			return tlsLikely
		}
	}
	return tlsUnknown
}

type tlsCounts struct {
	TLSLikely uint64 `json:"tlsLikely,omitempty"`
	TLSFailed uint64 `json:"tlsFailed,omitempty"`
}

func (c *tlsCounts) count(outcome int32) {
	switch outcome {
	case tlsLikely:
		c.TLSLikely++
	case tlsFailed:
		c.TLSFailed++
	}
}

// Retain only the last two failure times and the latest recovery, scoped
// to the same network, entry, rule, target, port and interface as the dial.
type tlsEvidence struct {
	LastOK   int64 `json:"tlsLastOK,omitempty"`
	LastFail int64 `json:"tlsLastFail,omitempty"`
	PrevFail int64 `json:"tlsPrevFail,omitempty"`
}

func (e *tlsEvidence) failure(at int64) {
	if at >= e.LastFail {
		e.PrevFail, e.LastFail = e.LastFail, at
	} else if at > e.PrevFail {
		e.PrevFail = at
	}
}
func (e *tlsEvidence) merge(b tlsEvidence) {
	e.LastOK = max(e.LastOK, b.LastOK)
	e.failure(b.PrevFail)
	e.failure(b.LastFail)
}
func (e tlsEvidence) degraded(now time.Time) bool {
	return e.PrevFail > e.LastOK && e.PrevFail > now.Add(-10*time.Minute).UnixMilli() && e.LastFail <= now.UnixMilli()
}

func (h *routeHistory) observeTLS(epoch *networkEpoch, key historyIndex, result int32, now time.Time) {
	if h == nil || epoch == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	b, ok := h.buckets[key]
	if !ok || h.current.Load() != epoch || b.TLSLikely+b.TLSFailed >= b.Success {
		return
	}
	b.count(result)
	if result == tlsFailed {
		b.failure(now.UnixMilli())
	} else if result == tlsLikely {
		b.LastOK = max(b.LastOK, now.UnixMilli())
	}
	h.buckets[key] = b
	h.dirty = true
}
