package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const endpointName = "console.json"

type consoleEndpoint struct {
	Port int
	Key  string
}

func (e consoleEndpoint) host() string { return fmt.Sprintf("127.0.0.1:%d", e.Port) }
func (e consoleEndpoint) base() string { return "http://" + e.host() }

func serviceConsole(path string, port int, mux *http.ServeMux) (http.Handler, error) {
	return publishConsole(path, consoleEndpoint{port, rand.Text()}, mux)
}
func publishConsole(path string, e consoleEndpoint, mux *http.ServeMux) (http.Handler, error) {
	b, _ := json.Marshal(e)
	// Parent directory ACL grants the designated operator read access.
	if err := os.WriteFile(path, b, 0640); err != nil {
		return nil, err
	}
	session := rand.Text()
	var mu sync.Mutex
	var ticket string
	var expires time.Time
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deny := func() { http.Error(w, "Open the console from the SmartProxy tray.", http.StatusForbidden) }
		if r.Host != e.host() || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != e.base()) {
			deny()
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/service/ticket":
			if r.Method != "POST" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+e.Key)) != 1 {
				deny()
				return
			}
			mu.Lock()
			ticket = rand.Text()
			expires = time.Now().Add(time.Minute)
			next := ticket
			mu.Unlock()
			io.WriteString(w, next)
			return
		case "/service/session":
			mu.Lock()
			ok := r.Method == "POST" && ticket != "" && time.Now().Before(expires) && r.Header.Get("X-SmartProxy-Ticket") == ticket
			if ok {
				ticket = ""
			}
			mu.Unlock()
			if !ok {
				deny()
				return
			}
			io.WriteString(w, session)
			return
		}
		// Authenticate by matched handler, including escaped paths.
		handler, pattern := mux.Handler(r)
		if pattern != "/" {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+session)) != 1 {
				deny()
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		}
		handler.ServeHTTP(w, r)
	}), nil
}

func readConsole(dir string) (consoleEndpoint, error) {
	var e consoleEndpoint
	b, err := os.ReadFile(filepath.Join(dir, endpointName))
	if err != nil {
		return e, err
	}
	if json.Unmarshal(b, &e) != nil || e.Port < 1 || e.Port > 65535 || e.Key == "" {
		return e, errors.New("invalid service endpoint")
	}
	return e, nil
}

func consoleLogin(dir string) (string, error) {
	e, err := readConsole(dir)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest("POST", e.base()+"/service/ticket", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+e.Key)
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 128))
	if err != nil || res.StatusCode != 200 || len(b) != len(rand.Text()) {
		return "", errors.New("service login unavailable")
	}
	return e.base() + "/#ticket=" + string(b), nil
}
