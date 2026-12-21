package main

import "testing"

func TestNettopCounters(t *testing.T) {
	rows := parseTraffic(",bytes_in,bytes_out,\nApp.Name.42,500,200,\ntcp4 127.0.0.1:80<->*:*,0,0,\ntcp4 127.0.0.1:80<->127.0.0.1:5566,500,200,\ntcp4 127.0.0.1:80<->127.0.0.1:6677,,,\n")
	r := rows[trafficKey{42, "127.0.0.1:80", "127.0.0.1:5566", ""}]
	if len(rows) != 1 || r == nil || r.Uploaded != 200 || r.Downloaded != 500 {
		t.Fatal(rows)
	}
}
