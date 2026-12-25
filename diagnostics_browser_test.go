package main

import (
	"testing"
	"time"
)

func TestBrowserEvidenceScope(t *testing.T) {
	now := time.Unix(72000, 0)
	found := map[string]bool{"app.example": true}
	base := browserObservation{Domain: "app.example", Kind: "script", Status: 403, Protocol: "h2", Issue: "none", At: now.UnixMilli()}
	valid := func(r browserObservation, w *diagnosticWindow) bool {
		return validBrowserReport([]browserObservation{r}, found, w, now)
	}
	if !valid(base, nil) {
		t.Fatal("rejected valid sample")
	}
	for _, change := range []func(*browserObservation){
		func(r *browserObservation) { r.Domain = "other.example" },
		func(r *browserObservation) { r.Issue = "cookie" },
		func(r *browserObservation) { r.Kind = "https://app.example/private" },
		func(r *browserObservation) { r.Protocol = "raw" },
		func(r *browserObservation) { r.At++ },
		func(r *browserObservation) { r.Status = 999 },
		func(r *browserObservation) { v := -1; r.Wait = &v },
	} {
		r := base
		change(&r)
		if valid(r, nil) {
			t.Fatal("accepted invalid sample")
		}
	}
	w := &diagnosticWindow{First: 18, Last: 19}
	if valid(base, w) {
		t.Fatal("upper bound")
	}
	base.At -= 7200000
	if valid(base, nil) || !valid(base, w) {
		t.Fatal("history boundary")
	}
	if validBrowserReport(make([]browserObservation, 41), found, nil, now) {
		t.Fatal("size")
	}
}
