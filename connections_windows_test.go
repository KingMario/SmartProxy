package main

import (
	"encoding/binary"
	"testing"
)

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

func TestLocalClientCountedBeforeListener(t *testing.T) {
	for _, ip := range []byte{0, 127} {
		data := make([]byte, 4+3*24)
		data[0] = 3
		for i, p := range [][4]uint16{{5, 8000, 51000, 1}, {5, 51000, 8000, 2}, {2, 8000, 0, 1}} {
			row := data[4+i*24:]
			row[0], row[4], row[7], row[12], row[15], row[20] = byte(p[0]), 127, 1, 127, 1, byte(p[3])
			if i == 2 && ip == 0 {
				row[4], row[7] = 0, 0
			}
			binary.BigEndian.PutUint16(row[8:], p[1])
			binary.BigEndian.PutUint16(row[16:], p[2])
		}
		owners, err := parseOwnerTable(data)
		if err != nil || len(owners) != 2 {
			t.Fatal(owners, err)
		}
		rows := new(ProxyServer).describeConnections(owners, nil, nil)
		for _, r := range rows {
			if r.Excluded != (r.PID == 1) {
				t.Fatal(rows)
			}
		}
	}
}
