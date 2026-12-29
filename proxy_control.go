package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const localProxyHost = "127.0.0.1"

var (
	errNoProxyService = errors.New("No active physical network service found.")
	errProxyRead      = errors.New("Could not read the system proxy settings.")
	errProxyWrite     = errors.New("Could not change the system proxy. Check network permissions and settings.")
	errProxySave      = errors.New("Could not save the proxy recovery settings.")
	errProxyChanged   = errors.New("System settings changed outside SmartProxy. Your changes were kept.")
)

type webProxy struct {
	Enabled bool
	Server  string
	Port    int
}

type proxySettings struct {
	HTTP, HTTPS webProxy
	Flags       uint32
	Bypass      string
}

type proxyPlatform struct {
	scope     func() (string, error)
	read      func(string) (proxySettings, error)
	write     func(string, proxySettings, proxySettings) error
	local     proxySettings
	watch     func() func()
	effective func(*proxyView)
	bypassSep string
}

// A separate user-only file survives forced upgrades. The previous endpoints
// never appear in API responses, logs or the shared routing configuration.
type proxyLease struct {
	Enabled  bool
	Scope    string
	Previous *proxySettings
	Added    []string `json:",omitempty"` // Only present in older recovery files.
}

type proxyControl struct {
	mu        sync.Mutex
	path      string
	osProxy   proxyPlatform
	lease     proxyLease
	closing   bool
	stopWatch func()
}

type proxyView struct {
	Enabled bool   `json:"enabled"`
	Active  bool   `json:"active"`
	Scope   string `json:"scope"`
	Error   string `json:"error,omitempty"`
}

func (m *proxyControl) store(next proxyLease) error {
	f, err := os.CreateTemp(filepath.Dir(m.path), ".proxy-*")
	if err != nil {
		return errProxySave
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(next)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil || os.Rename(f.Name(), m.path) != nil {
		return errProxySave
	}
	m.lease = next
	return nil
}

func (m *proxyControl) syncWatch() {
	m.setWatch(m.lease.Enabled && !m.closing)
}

func (m *proxyControl) setWatch(active bool) {
	if m.osProxy.watch == nil {
		return
	}
	if active {
		if m.stopWatch == nil {
			m.stopWatch = m.osProxy.watch()
		}
	} else if m.stopWatch != nil {
		m.stopWatch()
		m.stopWatch = nil
	}
}

func (m *proxyControl) loadPreference() error {
	data, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var saved proxyLease
	if err != nil || json.Unmarshal(data, &saved) != nil {
		return errProxySave
	}
	m.lease = saved
	return nil
}

func (m *proxyControl) start() error {
	defer m.syncWatch()
	if err := m.loadPreference(); err != nil {
		return err
	}
	if !m.lease.Enabled {
		return nil
	}
	if m.lease.Previous != nil {
		current, err := m.osProxy.read(m.lease.Scope)
		if err != nil {
			return err
		}
		if m.owns(current) {
			return m.releaseLegacyBypass(current)
		}
		if current != *m.lease.Previous {
			return m.restore(false)
		}
	}
	err := m.enable()
	if errors.Is(err, errNoProxyService) {
		time.AfterFunc(10*time.Second, m.retryOffline)
	}
	return err
}

// The desktop can launch before Wi-Fi obtains an address. Retry discovery
// only while the saved preference is on and no service has been acquired.
func (m *proxyControl) retryOffline() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing || !m.lease.Enabled || m.lease.Previous != nil {
		return
	}
	defer m.syncWatch()
	if errors.Is(m.enable(), errNoProxyService) {
		time.AfterFunc(10*time.Second, m.retryOffline)
	}
}

func (m *proxyControl) previous(before proxySettings) proxySettings {
	// A pre-existing manual pointer to our own listener must not be
	// restored as an enabled proxy after this process quits.
	local := m.osProxy.local
	if before.HTTP == local.HTTP {
		before.HTTP.Enabled = false
		before.Flags &^= 2
	}
	if before.HTTPS == local.HTTPS {
		before.HTTPS.Enabled = false
	}
	return before
}

func (m *proxyControl) owns(settings proxySettings) bool {
	settings.Bypass = ""
	return settings == m.osProxy.local
}

// Retire an older managed list once. Never reapply an exception that the
// user removed, even when recovering after an unclean shutdown.
func (m *proxyControl) releaseLegacyBypass(current proxySettings) error {
	lease := m.lease
	if len(lease.Added) == 0 {
		return nil
	}
	next := current
	next.Bypass = lease.unmanagedBypass(current.Bypass, m.osProxy.bypassSep)
	if next != current {
		if err := m.osProxy.write(lease.Scope, current, next); err != nil {
			return err
		}
	}
	lease.Added = nil
	return m.store(lease)
}

func (m *proxyControl) enable() error {
	scope, err := m.osProxy.scope()
	if err != nil {
		return err
	}
	before, err := m.osProxy.read(scope)
	if err != nil {
		return err
	}
	if strings.ContainsAny(before.HTTP.Server+before.HTTPS.Server, "@\r\n") {
		return errors.New("Authenticated proxies cannot be managed here.")
	}
	previous := m.previous(before)
	target := m.osProxy.local
	target.Bypass = before.Bypass
	if err = m.store(proxyLease{Enabled: true, Scope: scope, Previous: &previous}); err != nil {
		return err
	}
	if before == target {
		return nil
	}
	if err = m.osProxy.write(scope, before, target); err != nil {
		// Keep recovery information if the OS only applied part of a change.
		if actual, readErr := m.osProxy.read(scope); readErr == nil && actual == before {
			if saveErr := m.store(proxyLease{}); saveErr != nil {
				return saveErr
			}
		}
		return err
	}
	return nil
}

func (m *proxyControl) restore(onQuit bool) error {
	lease := m.lease
	if lease.Previous != nil {
		current, err := m.osProxy.read(lease.Scope)
		if err != nil {
			return err
		}
		// A user can change one protocol without changing the other.
		// Only restore endpoints that are still pointing to this listener.
		next := current
		next.Bypass = lease.unmanagedBypass(current.Bypass, m.osProxy.bypassSep)
		if current.HTTP == m.osProxy.local.HTTP {
			next.HTTP = lease.Previous.HTTP
			if current.Flags == m.osProxy.local.Flags {
				next.Flags = lease.Previous.Flags
			} else {
				next.Flags = (current.Flags &^ 2) | (lease.Previous.Flags & 2)
			}
		}
		if current.HTTPS == m.osProxy.local.HTTPS {
			next.HTTPS = lease.Previous.HTTPS
		}
		if current != next {
			if err = m.osProxy.write(lease.Scope, current, next); err != nil {
				return err
			}
		}
		if !m.owns(current) {
			if err = m.store(proxyLease{}); err != nil {
				return err
			}
			return errProxyChanged
		}
	}
	return m.store(proxyLease{Enabled: onQuit && lease.Enabled})
}

func (m *proxyControl) quit() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closing = true
	m.syncWatch()
	if !m.lease.Enabled {
		return nil
	}
	return m.restore(true)
}

func (m *proxyControl) view() proxyView {
	v := proxyView{Enabled: m.lease.Enabled, Scope: m.lease.Scope}
	var err error
	if v.Scope == "" {
		v.Scope, err = m.osProxy.scope()
	}
	if err == nil {
		var current proxySettings
		current, err = m.osProxy.read(v.Scope)
		v.Active = current.HTTP == m.osProxy.local.HTTP && current.HTTPS == m.osProxy.local.HTTPS && err == nil
	}
	if m.osProxy.effective != nil {
		m.osProxy.effective(&v)
		return v
	}
	if err != nil {
		v.Error = err.Error()
	} else if v.Enabled && !v.Active {
		v.Error = "Proxy inactive. Turn off automatic management before trying again."
	}
	return v
}

func (m *proxyControl) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	proxyControlRequest(w, r, func(enabled *bool) (proxyView, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.closing {
			return proxyView{}, errors.New("SmartProxy is quitting")
		}
		return m.update(enabled), nil
	})
}

func (m *proxyControl) update(enabled *bool) proxyView {
	var err error
	if enabled != nil && *enabled != m.lease.Enabled {
		if *enabled {
			err = m.enable()
		} else {
			err = m.restore(false)
		}
	}
	m.syncWatch()
	v := m.view()
	if err != nil {
		v.Error = err.Error()
	}
	return v
}

func proxyControlRequest(w http.ResponseWriter, r *http.Request, apply func(*bool) (proxyView, error)) {
	if !allowObservation(w, r) {
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "GET or POST only", 405)
		return
	}
	var update struct {
		Enabled *bool `json:"enabled"`
	}
	if r.Method == http.MethodPost {
		if r.Header.Get("Origin") != "http://"+r.Host {
			http.Error(w, "Local console only", 403)
			return
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 128)).Decode(&update) != nil || update.Enabled == nil {
			http.Error(w, "Expected an enabled flag", 400)
			return
		}
	}
	v, err := apply(update.Enabled)
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
