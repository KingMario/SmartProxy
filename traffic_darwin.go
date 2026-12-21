package main

import (
	"context"
	"net/netip"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func fillSystemTraffic(ctx context.Context, rows []observedConnection) {
	ctx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/nettop", "-n", "-m", "tcp", "-L", "1", "-x", "-J", "bytes_in,bytes_out").Output()
	if err != nil {
		return
	}
	system := parseTraffic(string(out))
	for i := range rows {
		row := &rows[i]
		if row.TrafficBytes == nil {
			row.TrafficBytes = system[trafficKey{row.PID, row.Local, row.Remote, ""}]
		}
	}
}

func parseTraffic(data string) map[trafficKey]*TrafficBytes {
	result := map[trafficKey]*TrafficBytes{}
	var pid uint32
	for line := range strings.SplitSeq(data, "\n") {
		name, fields, ok := strings.Cut(line, ",")
		if !ok {
			continue
		}
		if !strings.HasPrefix(name, "tcp4 ") {
			if !strings.HasPrefix(name, "tcp6 ") {
				id, _ := strconv.ParseUint(name[strings.LastIndexByte(name, '.')+1:], 10, 32)
				pid = uint32(id)
			}
			continue
		}
		local, remote, ok := strings.Cut(strings.TrimPrefix(name, "tcp4 "), "<->")
		if !ok || pid == 0 {
			continue
		}
		if _, err := netip.ParseAddrPort(remote); err != nil {
			continue
		}
		down, fields, _ := strings.Cut(fields, ",")
		up, _, _ := strings.Cut(fields, ",")
		received, e1 := strconv.ParseInt(down, 10, 64)
		sent, e2 := strconv.ParseInt(up, 10, 64)
		if e1 == nil && e2 == nil && sent >= 0 && received >= 0 {
			result[trafficKey{pid, local, remote, ""}] = &TrafficBytes{sent, received}
		}
	}
	return result
}
