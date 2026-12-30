package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// No browser sessions, static files or supervisor operations on the daemon.
func serviceAPI(e consoleEndpoint, mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nonce := r.Header.Get("X-Tray-Nonce")
		if r.Host != e.host() || nonce == "" || !hmac.Equal([]byte(r.Header.Get("X-Tray-MAC")), []byte(apiMAC(e, nonce, r))) {
			http.Error(w, "Tray required", 403)
			return
		}
		w.Header().Set("X-Tray-MAC", trayMAC(e.Key, "api-response:", []byte(nonce)))
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		mux.ServeHTTP(w, r)
	})
}

func apiMAC(e consoleEndpoint, nonce string, r *http.Request) string {
	return trayMAC(e.Key, "api-request:"+nonce+":"+r.Header.Get("X-Tray-Console")+":"+r.Method+":", []byte(r.URL.RequestURI()))
}

type serviceControl func(context.Context, string) error

func startTrayConsole(dir string, control serviceControl) (consoleEndpoint, func(), error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return consoleEndpoint{}, nil, err
	}
	e := consoleEndpoint{ln.Addr().(*net.TCPAddr).Port, rand.Text()}
	mux := http.NewServeMux()
	mux.HandleFunc("/", serveEmbeddedFrontend)
	var busy sync.Mutex
	for _, action := range []string{"start", "stop", "restart"} {
		mux.HandleFunc("/api/"+action, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" {
				http.Error(w, "POST required", 405)
				return
			}
			if !busy.TryLock() {
				http.Error(w, "Service control already in progress.", 409)
				return
			}
			defer busy.Unlock()
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
			defer cancel()
			before, _ := readConsole(dir)
			if err := control(ctx, action); err != nil {
				http.Error(w, "Service "+action+" failed. Check administrator approval and the service installation.", 500)
				return
			}
			// launchctl can return before the new process publishes its endpoint.
			wait, cancelWait := context.WithTimeout(ctx, 20*time.Second)
			defer cancelWait()
			tick := time.NewTicker(150 * time.Millisecond)
			defer tick.Stop()
			for {
				current, err := readConsole(dir)
				if action == "stop" && errors.Is(err, os.ErrNotExist) ||
					action != "stop" && err == nil && (action != "restart" || current.Key != before.Key) {
					w.WriteHeader(204)
					return
				}
				select {
				case <-wait.Done():
					http.Error(w, "Service transition not confirmed. Check service status and logs.", 504)
					return
				case <-tick.C:
				}
			}
		})
	}
	transport := &http.Transport{DialContext: (&net.Dialer{Timeout: time.Second}).DialContext, IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 16 * time.Second}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		clearLocal := r.Method == http.MethodDelete && (r.URL.Path == "/api/quality" || r.URL.Path == "/api/dns-cache")
		if r.Method != "GET" && r.Method != "POST" && !clearLocal {
			http.Error(w, "GET or POST required", 405)
			return
		}
		endpoint, err := readConsole(dir)
		if err == nil && relayAPI(transport, endpoint, w, r) {
			return
		}
		if r.URL.Path == "/api/status" && r.Method == "GET" {
			json.NewEncoder(w).Encode(map[string]any{"serviceMode": true, "running": false, "serviceUnavailable": !errors.Is(err, os.ErrNotExist), "logs": []string{}})
			return
		}
		http.Error(w, "SmartProxy service unavailable.", 503)
	})
	server := &http.Server{Handler: browserConsole(e, mux), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}
	go server.Serve(ln)
	return e, func() { server.Close(); transport.CloseIdleConnections() }, nil
}

// Never pass a browser token, proxy settings or redirects to the service.
// A stale console.json cannot turn an unrelated local server into the UI.
func relayAPI(t *http.Transport, e consoleEndpoint, w http.ResponseWriter, r *http.Request) bool {
	req, err := http.NewRequestWithContext(r.Context(), r.Method, e.base()+r.URL.RequestURI(), r.Body)
	if err != nil {
		return false
	}
	req.ContentLength = r.ContentLength
	req.Header.Set("Origin", e.base())
	req.Header.Set("X-Tray-Console", r.Host)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-SmartProxy-Observe", r.Header.Get("X-SmartProxy-Observe"))
	nonce := rand.Text()
	req.Header.Set("X-Tray-Nonce", nonce)
	req.Header.Set("X-Tray-MAC", apiMAC(e, nonce, req))
	res, err := t.RoundTrip(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	if !hmac.Equal([]byte(res.Header.Get("X-Tray-MAC")), []byte(trayMAC(e.Key, "api-response:", []byte(nonce)))) {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(res.StatusCode)
	io.Copy(w, res.Body)
	return true
}
