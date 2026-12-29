package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// The OS supervisor owns this process. No interactive profile or display is needed.
func serveProxy(ctx context.Context, dir string, ready func()) error {
	release, err := acquireInstanceLock(filepath.Join(dir, "service.lock"))
	if err != nil {
		return err
	}
	defer release()
	file, err := os.OpenFile(filepath.Join(dir, "service.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	prev := log.Writer()
	log.SetOutput(file)
	defer log.SetOutput(prev)
	err = runHeadless(ctx, dir, ready)
	if err != nil {
		log.Print(err)
	}
	return err
}

func runHeadless(ctx context.Context, dir string, ready func()) error {
	p := &ProxyServer{trayBridge: newTrayBridge(rand.Text()), serviceMode: true, zeroConfig: true, portalWake: make(chan struct{}, 1), configPath: filepath.Join(dir, "config.json"), Config: Config{Port: 1080, AutoStart: true}}
	if err := p.loadConfig(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	stopHistory := p.startRouteHistory(filepath.Join(dir, "route-history.json"))
	defer stopHistory()
	defer p.startHybridList()()
	stopMonitor := p.startInterfaceMonitor()
	defer stopMonitor()
	stopPortal := p.startPortalMonitor(p.probePortal)
	defer stopPortal()
	if err := p.startHTTPProxy(); err != nil {
		return err
	}
	defer p.httpListener.Close()
	if p.Config.Hybrid.FixedHTTP {
		if err := p.startDirectHTTPProxy(); err != nil {
			p.addLog("HTTP 17891 unavailable: " + err.Error())
		}
	}
	defer p.stopFixedHTTP()
	if p.Config.AutoStart {
		if err := p.Start(); err != nil {
			p.addLog("SOCKS5 unavailable: " + err.Error())
		}
	}
	defer p.Stop()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	mux := http.NewServeMux()
	registerAPI(mux, p)
	path := filepath.Join(dir, endpointName)
	e := consoleEndpoint{ln.Addr().(*net.TCPAddr).Port, p.trayBridge.key}
	handler := serviceAPI(e, mux)
	if err := writeEndpoint(path, e); err != nil {
		return err
	}
	defer os.Remove(path)
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	ready()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		p.trayBridge.stopping.Store(true)
		_ = os.Remove(path)
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			server.Close()
		}
		<-done
		return nil
	}
}
