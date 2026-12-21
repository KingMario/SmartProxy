package main

import "testing"

func TestParseOwnerTable(t *testing.T) {
	data := []byte{2, 0, 0, 0, 5, 0, 0, 0, 127, 0, 0, 1, 0xc3, 0x50, 0, 0, 192, 0, 2, 1, 1, 187, 0, 0, 42, 0, 0, 0}
	if _, err := parseOwnerTable(data); err == nil {
		t.Fatal("accepted truncated table")
	}
	data = append(data, make([]byte, 24)...)
	rows, err := parseOwnerTable(data)
	if err != nil || len(rows) != 1 || rows[0].pid != 42 || rows[0].pair.local.String() != "127.0.0.1:50000" || rows[0].pair.remote.String() != "192.0.2.1:443" {
		t.Fatal(rows, err)
	}
}
