package main

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
)

// Forward immediately; inspect at most one status line and Location header.
// No form, response body or URL is kept in the network epoch.
type portalHeaderWriter struct {
	publish    func()
	dst        io.Writer
	host       string
	state      *portalState
	wake       func()
	line       []byte
	size, code int
	done       bool
}

func (w *portalHeaderWriter) Write(b []byte) (int, error) {
	if !w.done {
		w.inspect(b)
		if w.done && w.publish != nil {
			w.publish()
		}
	}
	return w.dst.Write(b)
}

func (w *portalHeaderWriter) inspect(b []byte) {
	for len(b) > 0 {
		end := bytes.IndexByte(b, '\n')
		n := end + 1
		if end < 0 {
			n = len(b)
		}
		w.size += n
		if w.size > 16384 {
			w.done = true
			w.line = nil
			return
		}
		w.line = append(w.line, b[:n]...)
		b = b[n:]
		if end < 0 {
			return
		}
		line := strings.TrimSpace(string(w.line))
		w.line = nil
		if line == "" {
			w.done = true
			return
		}
		if w.code == 0 {
			f := strings.Fields(line)
			if len(f) < 2 || !strings.HasPrefix(f[0], "HTTP/1.") {
				w.done = true
				return
			}
			w.code, _ = strconv.Atoi(f[1])
			switch w.code {
			case 301, 302, 303, 307, 308:
			case 511:
				w.done = true
				if w.state.observe(w.host, "", true, time.Now()) {
					w.wake()
				}
				return
			default:
				w.done = true
				return
			}
		} else if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(k, "Location") {
			w.done = true
			raw := strings.TrimSpace(v)
			if strings.HasPrefix(raw, "//") {
				raw = "http:" + raw
			}
			if u := parsePortalURL(raw); u != nil {
				if w.state.observe(w.host, u.Hostname(), false, time.Now()) {
					w.wake()
				}
			}
			return
		}
	}
}

// Called only from the HTTP handler goroutine.
func (m *transferMeter) publishHTTP() {
	if m != nil && m.pendingHTTP != nil {
		m.pendingHTTP()
		m.pendingHTTP = nil
	}
}

func site(host string) string {
	if name, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return name
	}
	return host
}

// A normal redirect is not a portal. Require two distinct sites redirecting
// to the same third site in a short window, or an explicit HTTP 511.
func (s *portalState) observe(host, to string, required bool, now time.Time) bool {
	host, to = portalHost(host), portalHost(to)
	if host == "" || len(host) > 253 || len(to) > 253 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current(now) == portalRequired && s.hosts[host] {
		s.remember(to)
		return false
	}
	if !required {
		if to == "" || site(host) == site(to) {
			return false
		}
		if s.redirectTo != to || now.Sub(s.redirectAt) > 30*time.Second {
			s.redirectTo, s.redirectFrom, s.redirectAt = to, site(host), now
			return false
		}
		if s.redirectFrom == site(host) {
			return false
		}
	}
	s.generation++
	s.apply(portalResult{state: portalRequired, host: to}, now)
	if required {
		s.remember(host)
	}
	return true
}
