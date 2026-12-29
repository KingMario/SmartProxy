package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// The service never writes a user's proxy. The signed loopback heartbeat
// proves that the current service owns the actual HTTP listener, even when
// a crash leaves console.json behind. No credential travels to that port.
const trayPath = "/.smartproxy/tray"

var trayHost = fmt.Sprintf("%s:%d", localProxyHost, httpProxyPortConst)
var errNoTray = errors.New("Start the SmartProxy tray in your login session.")

type trayCommand struct {
	ID      string
	Enabled *bool
}
type trayReport struct {
	Nonce string
	ID    string
	View  proxyView
}
type trayBridge struct {
	key      string
	stopping atomic.Bool
	mu       sync.Mutex
	pending  *trayCommand
	result   chan proxyView
}

func newTrayBridge(key string) *trayBridge { return &trayBridge{key: key} }

func (b *trayBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	proxyControlRequest(w, r, func(enabled *bool) (proxyView, error) {
		b.mu.Lock()
		if b.pending != nil || b.stopping.Load() {
			b.mu.Unlock()
			return proxyView{}, errors.New("Proxy control busy")
		}
		result := make(chan proxyView, 1)
		b.pending = &trayCommand{rand.Text(), enabled}
		b.result = result
		b.mu.Unlock()
		defer func() { b.mu.Lock(); b.pending = nil; b.result = nil; b.mu.Unlock() }()
		select {
		case view := <-result:
			return view, nil
		case <-time.After(12 * time.Second):
			return proxyView{}, errNoTray
		case <-r.Context().Done():
			return proxyView{}, errNoTray
		}
	})
}

func trayMAC(key, label string, data []byte) string {
	h := hmac.New(sha256.New, []byte(key))
	h.Write([]byte(label))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

func (b *trayBridge) heartbeat(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Connection", "close")
	if r.Method != "POST" || r.ContentLength < 1 || r.ContentLength > 4096 || b.stopping.Load() {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Second))
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4097))
	var report trayReport
	if err != nil || !hmac.Equal([]byte(r.Header.Get("X-Tray-MAC")), []byte(trayMAC(b.key, "request:", raw))) || json.Unmarshal(raw, &report) != nil || report.Nonce == "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	b.mu.Lock()
	var command trayCommand
	if b.pending != nil {
		if b.pending.ID == report.ID {
			select {
			case b.result <- report.View:
			default:
			}
		} else {
			command = *b.pending
		}
	}
	b.mu.Unlock()
	data, _ := json.Marshal(command)
	w.Header().Set("X-Tray-MAC", trayMAC(b.key, "response:"+report.Nonce, data))
	w.Write(data)
}

var trayClient = http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 800 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func contactService(ctx context.Context, host, key string, report trayReport) (trayCommand, error) {
	report.Nonce = rand.Text()
	raw, _ := json.Marshal(report)
	req, err := http.NewRequestWithContext(ctx, "POST", "http://"+host+trayPath, bytes.NewReader(raw))
	if err != nil {
		return trayCommand{}, err
	}
	req.Header.Set("X-Tray-MAC", trayMAC(key, "request:", raw))
	res, err := trayClient.Do(req)
	if err != nil {
		return trayCommand{}, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1024))
	var cmd trayCommand
	if err != nil || res.StatusCode != 200 || !hmac.Equal([]byte(res.Header.Get("X-Tray-MAC")), []byte(trayMAC(key, "response:"+report.Nonce, data))) || json.Unmarshal(data, &cmd) != nil {
		return trayCommand{}, errors.New("Service heartbeat unavailable")
	}
	return cmd, nil
}

type trayAgent struct {
	control *proxyControl
	misses  int
	ready   bool
	report  trayReport
	retry   time.Time
}

// A normal stop removes the endpoint immediately. An unexpected disconnect
// requires two misses, avoiding flapping on a single busy tick.
func (a *trayAgent) sync(healthy, removed bool) error {
	m := a.control
	defer func() { m.setWatch(a.ready && m.lease.Enabled && !m.closing) }()
	if !healthy {
		a.misses++
		if !removed && a.misses < 2 {
			return nil
		}
		a.ready = false
		a.retry = time.Time{}
		if m.lease.Previous != nil {
			return m.restore(true)
		}
		return nil
	}
	a.misses = 0
	a.ready = true
	if m.lease.Enabled && (m.lease.Previous == nil || len(m.lease.Added) > 0) && !time.Now().Before(a.retry) {
		a.retry = time.Now().Add(10 * time.Second)
		if m.lease.Previous != nil {
			current, err := m.osProxy.read(m.lease.Scope)
			if err != nil {
				return err
			}
			if !m.owns(current) {
				return m.restore(false)
			}
			return m.releaseLegacyBypass(current)
		}
		return m.enable()
	}
	return nil
}

func (a *trayAgent) poll(ctx context.Context, dir string) error {
	endpoint, err := readConsole(dir)
	if err != nil {
		return a.sync(false, errors.Is(err, os.ErrNotExist))
	}
	cmd, err := contactService(ctx, trayHost, endpoint.Key, a.report)
	if err != nil {
		return a.sync(false, false)
	}
	a.report = trayReport{}
	if err = a.sync(true, false); err != nil {
		return err
	}
	if cmd.ID != "" {
		a.report = trayReport{ID: cmd.ID, View: a.control.update(cmd.Enabled)}
		if _, err = contactService(ctx, trayHost, endpoint.Key, a.report); err == nil {
			a.report = trayReport{}
		}
	}
	return nil
}
