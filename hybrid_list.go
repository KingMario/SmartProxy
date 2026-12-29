package main

import (
	"context"
	_ "embed"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

//go:embed gfwlist.txt
var bundledList []byte

// Use a distinct cache so an old custom subscription cannot become active.
// Both listeners can use the embedded rules before any network operation.
func (p *ProxyServer) startHybridList() func() {
	path := filepath.Join(filepath.Dir(p.configPath), "hybrid-gfwlist.txt")
	data, err := os.ReadFile(path)
	cached := err == nil && validList(data)
	if !cached || p.installDomains(parseDomains(data)) != nil {
		if err := p.installDomains(parseDomains(bundledList)); err != nil {
			p.addLog(err.Error())
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if info, err := os.Stat(path); cached && err == nil {
					age := time.Since(info.ModTime())
					if age >= 0 && age < 24*time.Hour {
						timer.Reset(24*time.Hour - age)
						continue
					}
				}
				e := p.quality.history.epoch()
				if e == nil || e.quarantine(e.physical) {
					timer.Reset(5 * time.Minute)
					continue
				}
				if err := p.refreshHybridList(ctx, path); err != nil {
					p.addLog("GFWList update failed, keeping current list: " + err.Error())
					timer.Reset(time.Hour)
				} else {
					cached = true
					timer.Reset(24 * time.Hour)
				}
			}
		}
	}()
	return func() { cancel(); <-stopped }
}

func (p *ProxyServer) downloadOnExit(ctx context.Context, name string) ([]byte, error) {
	info, err := p.resolveInterface(name, true)
	if err != nil {
		return nil, err
	}
	if info.index <= 0 || net.ParseIP(info.ip).To4() == nil {
		return nil, errors.New("missing subscription exit")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, err := p.lookupFixedDNS(ctx, host, info, Config{})
		if err != nil {
			return nil, err
		}
		var public []string
		for _, ip := range ips {
			if !internalIP(ip) {
				public = append(public, ip)
			}
		}
		if len(public) == 0 {
			return nil, errors.New("no public subscription address")
		}
		dialer := newInterfaceDialer(info, 5*time.Second)
		return raceAddresses(ctx, public, func(c context.Context, ip string) (net.Conn, error) {
			return dialer.DialContext(c, "tcp4", net.JoinHostPort(ip, port))
		})
	}}
	defer transport.CloseIdleConnections()
	return downloadList(ctx, officialGFWListURL, &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
}

func (p *ProxyServer) refreshHybridList(ctx context.Context, path string) error {
	return p.updateFromExits(ctx, path, p.downloadOnExit)
}

func (p *ProxyServer) updateFromExits(parent context.Context, path string, download func(context.Context, string) ([]byte, error)) error {
	e := p.quality.history.epoch()
	if e == nil || e.quarantine(e.physical) {
		return errors.New("waiting for network sign-in check")
	}
	names := e.candidates(false)
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	results := make(chan []byte, len(names))
	for _, name := range names {
		go func() {
			data, err := download(ctx, name)
			if err != nil {
				data = nil
			}
			results <- data
		}()
	}
	for range names {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case data := <-results:
			if len(data) == 0 {
				continue
			}
			if ctx.Err() != nil || p.quality.history.epoch() != e || e.portal.status(time.Now()) == portalRequired {
				return errors.New("network changed during subscription update")
			}
			cancel()
			changed, err := storeList(path, data)
			if err != nil {
				return err
			}
			if !changed {
				now := time.Now()
				if err := os.Chtimes(path, now, now); err != nil {
					return err
				}
			}
			return p.installDomains(parseDomains(data))
		}
	}
	return errors.New("subscription unreachable on current exits")
}
