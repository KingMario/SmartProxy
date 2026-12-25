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

func TestDiagnosisAfterRestart(t *testing.T) {
	now := time.Now()
	h := testHistory(t)
	a, b := &networkEpoch{id: "aaaaaaaaaaaaaaaa"}, &networkEpoch{id: "bbbbbbbbbbbbbbbb"}
	for _, epoch := range []*networkEpoch{a, b} {
		h.current.Store(epoch)
		for _, offset := range []int{-5, -4, -3, -2} {
			sample := historySample(now.Add(time.Duration(offset) * time.Hour))
			if offset == -4 {
				sample.failure = "DNS"
				sample.timeout = true
			}
			h.learn(epoch, sample)
		}
	}
	if err := h.flush(now); err != nil {
		t.Fatal(err)
	}
	restored := newRouteHistory(h.path)
	if err := restored.load(now); err != nil {
		t.Fatal(err)
	}
	restored.current.Store(a)
	p := &ProxyServer{}
	p.quality.history = restored
	live, err := p.diagnosticSnapshot(now, nil)
	if err != nil || len(live.Rows) != 0 {
		t.Fatal("expected empty live snapshot")
	}
	hour := now.Unix() / 3600
	window := diagnosticWindow{hour - 4, hour - 3, a.id}
	snap, err := p.diagnosticSnapshot(now, &window)
	if err != nil || len(snap.Rows) != 1 || len(snap.Environments) != 2 {
		t.Fatalf("unexpected snapshot %+v %v", snap, err)
	}
	if snap.Activity[a.id] != (historyActivity{Attempts: 2, Failed: 1}) {
		t.Fatal("activity not limited to requested hours")
	}
	if len(snap.Observations) != 2 || snap.Observations[0].Failed == snap.Observations[1].Failed {
		t.Fatal("missing per-hour observations", snap.Observations)
	}
	row := snap.Rows[0]
	if row.Attempts != 2 || row.Success != 1 || row.Timeouts != 1 || row.Failures["Unclassified"] != 1 || row.SetupMS != 30 {
		t.Fatalf("wrong range or mixed environments: %+v", row)
	}
	for _, bad := range []diagnosticWindow{{hour, hour - 1, a.id}, {hour - 168, hour, a.id}, {hour, hour + 1, b.id}} {
		if _, err := p.diagnosticSnapshot(now, &bad); err == nil {
			t.Fatal("invalid window accepted")
		}
	}
	if len(restored.view(now, a.id).Rows) != 1 || restored.view(now, a.id).Rows[0].Attempts != 4 {
		t.Fatal("history modified")
	}
}

func TestHistoricalRuleContext(t *testing.T) {
	p := &ProxyServer{logBuffer: []string{"HTTP api.example.test:443: timeout"}}
	p.Config.InterfaceRules = []InterfaceRule{
		{"example.test", "Wi-Fi", false},
		{"dev.example.test", "vpn", false},
		{"fallback.example.test", "Wi-Fi", true},
		{"private.test", "unrelated", false},
	}
	h := testHistory(t)
	p.quality.history = h
	a, b := &networkEpoch{id: "aaaaaaaaaaaaaaaa"}, &networkEpoch{id: "bbbbbbbbbbbbbbbb"}
	now := time.Now().Add(-2 * time.Hour)
	domains := []string{"example.test", "api.example.test", "api.dev.example.test", "fallback.example.test", "notexample.test"}
	var proposals []suggestion
	for _, host := range domains {
		proposals = append(proposals, suggestion{host, "R7", "test"})
		for _, epoch := range []*networkEpoch{b, a} {
			h.current.Store(epoch)
			s := historySample(now)
			s.key.Target = host + ":443"
			h.learn(epoch, s)
		}
	}
	d := newDiagnostics(p)
	d.readKey = func() string { return "sk-fake-synthetic-only" }
	d.interfaces = func() ([]net.Interface, error) {
		return []net.Interface{{Name: "Wi-Fi", Flags: net.FlagUp, Index: 7}, {Name: "vpn", Flags: net.FlagUp, Index: 8}}, nil
	}
	d.client.Transport = diagnosisTransport(func(r *http.Request) (*http.Response, error) {
		var envelope struct{ Input string }
		if err := json.NewDecoder(r.Body).Decode(&envelope); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"private.test", "Wi-Fi", "vpn", "logCounts", "observations", a.id, b.id} {
			if strings.Contains(envelope.Input, bad) {
				t.Fatal("unrelated data", bad)
			}
		}
		var context struct {
			CurrentRuleByHost          map[string]InterfaceRule
			FromUTC, UntilExclusiveUTC time.Time
		}
		if err := json.Unmarshal([]byte(envelope.Input), &context); err != nil {
			t.Fatal(err)
		}
		rules := context.CurrentRuleByHost
		if len(rules) != 4 || rules["api.example.test"].Domain != "example.test" || rules["api.dev.example.test"].Interface != "R8" || context.FromUTC != now.UTC().Truncate(time.Hour) || context.UntilExclusiveUTC.Sub(context.FromUTC) != time.Hour {
			t.Fatal("incorrect rule or time context")
		}
		data, _ := json.Marshal(diagnosis{"result", proposals})
		out, _ := json.Marshal(map[string]any{"status": "completed", "output": []any{map[string]any{"content": []any{map[string]string{"type": "output_text", "text": string(data)}}}}})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(out)))}, nil
	})
	for _, epoch := range []*networkEpoch{a, b} {
		data, _ := json.Marshal(diagnosticRequest{Action: "ask", Domains: domains, Question: "why?", Window: &diagnosticWindow{now.Unix() / 3600, now.Unix() / 3600, epoch.id}})
		r := httptest.NewRequest("POST", "http://127.0.0.1:5100/api/diagnostics", strings.NewReader(string(data)))
		r.RemoteAddr = "127.0.0.1:1100"
		r.Header.Set("X-SmartProxy-Observe", "1")
		w := httptest.NewRecorder()
		d.ServeHTTP(w, r)
		var result diagnosis
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		if epoch == b {
			if len(result.Suggestions) != 0 {
				t.Fatal("historical network should not apply suggestions")
			}
		} else {
			if len(result.Suggestions) != 3 {
				t.Fatal(result)
			}
			for i, s := range result.Suggestions {
				if s.Domain != domains[i+2] {
					t.Fatal("incorrectly filtered", s)
				}
			}
		}
	}
}
