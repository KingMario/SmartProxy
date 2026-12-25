package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestLocalObservationScope(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	event := historySample(now)
	event.elapsed = 4 * time.Second
	event.failure = "TCP"
	event.environment = "one"
	other := event
	other.environment = "two"
	expired := event
	expired.at = now.Add(-qualityWindow - time.Second)
	private := event
	private.key.Target = "127.0.0.1:443"
	events := liveObservations(now, []qualitySample{event, other, expired, private})
	if len(events) != 2 || events[0].At != now.Unix()-4 || !events[0].Failed || events[0].Network == events[1].Network {
		t.Fatal(events)
	}
	a := observedConnection{PID: 98765, App: "private-process", Entry: "HTTP", Target: "example.test:443"}
	b := a
	b.Target = "cdn.test:443"
	events[1].Domain = "cdn.test"
	annotateActiveClients(events, []observedConnection{a, b})
	if events[0].Client == 0 || events[0].Client != events[1].Client {
		t.Fatal("missing common client")
	}
	encoded, _ := json.Marshal(events)
	if strings.Contains(string(encoded), "98765") || strings.Contains(string(encoded), "private-process") {
		t.Fatal("raw client identity exposed")
	}
	b.PID++
	b.Target = a.Target
	annotateActiveClients(events, []observedConnection{a, b})
	if events[0].Client != 0 {
		t.Fatal("ambiguous owner")
	}
}
