package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestConsoleAccess(t *testing.T) {
	dir := t.TempDir()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	if err := writeEndpoint(filepath.Join(dir, endpointName), consoleEndpoint{12345, "test-key"}); err != nil {
		t.Fatal(err)
	}
	e, err := readConsole(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := browserConsole(e, mux)
	call := func(path, auth, ticket, origin string, want int) string {
		t.Helper()
		req := httptest.NewRequest("POST", e.base()+path, nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Authorization", "Bearer "+auth)
		req.Header.Set("X-SmartProxy-Ticket", ticket)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s got %d want %d", path, w.Code, want)
		}
		return w.Body.String()
	}
	call("/", "", "", "", 200)
	call("/api/status", "", "", "", 403)
	call("/%61pi/status", "", "", "", 403)
	call("/service/ticket", "", "", "", 403)
	ticket := call("/service/ticket", e.Key, "", "", 200)
	call("/service/session", "", ticket, "https://example.org", 403)
	key := call("/service/session", "", ticket, e.base(), 200)
	call("/service/session", "", ticket, e.base(), 403)
	call("/api/status", key, "", "", 204)
	call("/api/status", e.Key, "", "", 403)
	call("/api/status", key, "", "https://example.org", 403)
}
