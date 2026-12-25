package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type diagnosisTransport func(*http.Request) (*http.Response, error)

func (f diagnosisTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDiagnosticPrivacyAndRules(t *testing.T) {
	p := &ProxyServer{logBuffer: []string{"HTTP CONNECT site.test:443: timeout secret-value", "[DNS] hidden.test -> 192.0.2.20"}}
	for _, host := range []string{"site.test", "hidden.test", "192.0.2.20", "internal.local"} {
		p.quality.add(qualitySample{meter: &transferMeter{}, key: qualityKey{Target: host + ":443", Route: "private-name", Entry: "HTTP"}, at: time.Now(), source: "192.0.2.20"})
	}
	d := newDiagnostics(p)
	d.interfaces = func() ([]net.Interface, error) {
		return []net.Interface{{Name: "private-name", Index: 7, Flags: net.FlagUp}, {Name: "unused", Index: 8, Flags: net.FlagUp}}, nil
	}
	const key = "sk-test-123456789012345678"
	const chat = `{"action":"ask","domains":["site.test"],"question":"why?"}`
	calls, reads := 0, 0
	configured := false
	d.readKey = func() string {
		reads++
		if configured {
			return key
		}
		return ""
	}
	d.client.Transport = diagnosisTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		b, _ := io.ReadAll(r.Body)
		if r.URL.String() != "https://api.openai.com/v1/responses" || r.Header.Get("Authorization") != "Bearer "+key {
			t.Fatal("wrong destination or credential")
		}
		for _, bad := range []string{"private-name", "hidden.test", "secret-value", "192.0.2.20", key} {
			if strings.Contains(string(b), bad) {
				t.Fatal("unselected or sensitive data sent")
			}
		}
		var payload struct {
			Input string
			Store *bool
		}
		if json.Unmarshal(b, &payload) != nil || payload.Store == nil || *payload.Store || !strings.Contains(payload.Input, "timeout\":1") || !strings.Contains(payload.Input, "R7") {
			t.Fatal("missing evidence or storage setting")
		}
		if calls > 1 {
			return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader(key))}, nil
		}
		data, _ := json.Marshal(diagnosis{"mixed routes", []suggestion{{"hidden.test", "R7", "outside"}, {"site.test", "R8", "unused"}, {"site.test", "R7", "ok"}, {"site.test", "R7", "duplicate"}}})
		out, _ := json.Marshal(map[string]any{"status": "completed", "output": []any{map[string]any{"content": []any{map[string]string{"type": "output_text", "text": string(data)}}}}})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(out)))}, nil
	})
	request := func(body, origin string, code int) string {
		r := httptest.NewRequest("POST", "http://127.0.0.1:5533/api/diagnostics", strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1100"
		r.Header.Set("X-SmartProxy-Observe", "1")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		d.ServeHTTP(w, r)
		if w.Code != code || strings.Contains(w.Body.String(), key) {
			t.Fatalf("unexpected response code or key disclosure: %d", w.Code)
		}
		return w.Body.String()
	}
	request(chat, "https://external.test", 403)
	if reads != 0 {
		t.Fatal("unexpected credential read")
	}
	request(chat, "", 412)
	configured = true
	check := request(`{"action":"check"}`, "", 200)
	if !strings.Contains(check, `"configured":true`) || strings.Contains(check, "internal.local") || strings.Contains(check, "192.0.2.20") {
		t.Fatal("incorrect snapshot")
	}
	request(strings.Replace(chat, "why?", key, 1), "", 400)
	request(strings.Replace(chat, "site.test", "missing.test", 1), "", 409)
	if calls != 0 {
		t.Fatal("network call before valid question")
	}
	var reply diagnosis
	if json.Unmarshal([]byte(request(chat, "", 200)), &reply) != nil || len(reply.Suggestions) != 1 || reply.Suggestions[0] != (suggestion{"site.test", "private-name", "ok"}) || len(p.Config.InterfaceRules) != 0 {
		t.Fatal("unsafe suggestion")
	}
	request(chat, "", 502)
	configured = false
	request(chat, "", 412)
	if calls != 2 {
		t.Fatal("credential was cached")
	}
}

func TestNoServiceDiagnostics(t *testing.T) {
	p := &ProxyServer{serviceMode: true}
	mux := http.NewServeMux()
	registerAPI(mux, p)
	_, pattern := mux.Handler(httptest.NewRequest("POST", "/api/diagnostics", nil))
	if pattern != "/" || desktopManager(p) != "" {
		t.Fatal("service must not access desktop secrets")
	}
}
