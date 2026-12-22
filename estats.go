package main

import (
	"context"
	"encoding/binary"
	"math/bits"
	"net/netip"
)

// MIB_TCPROW uses a native DWORD for state and network byte order for endpoints.
type mibTCPRow struct {
	state, localIP, localPort, remoteIP, remotePort uint32
}

func establishedRow(local, remote string) (mibTCPRow, bool) {
	a, err := netip.ParseAddrPort(local)
	if err != nil || !a.Addr().Is4() {
		return mibTCPRow{}, false
	}
	b, err := netip.ParseAddrPort(remote)
	if err != nil || !b.Addr().Is4() {
		return mibTCPRow{}, false
	}
	ip := func(a netip.AddrPort) uint32 { return binary.LittleEndian.Uint32(a.Addr().AsSlice()) }
	port := func(a netip.AddrPort) uint32 { return uint32(bits.ReverseBytes16(a.Port())) }
	return mibTCPRow{5, ip(a), port(a), ip(b), port(b)}, true
}

// TCP_ESTATS_DATA_ROD_v0 from tcpestats.h. Explicit padding keeps the
// ULONG64 offsets stable even on architectures with 4-byte Go alignment.
type tcpDataStats struct {
	DataBytesOut                                        uint64
	DataSegsOut                                         uint64
	DataBytesIn                                         uint64
	DataSegsIn, SegsOut, SegsIn                         uint64
	SoftErrors, SoftErrorReason, SndUna, SndNxt, SndMax uint32
	_                                                   uint32
	ThruBytesAcked                                      uint64
	RcvNxt                                              uint32
	_                                                   uint32
	ThruBytesReceived                                   uint64
}

type tcpStatsAPI interface {
	read(*mibTCPRow) (tcpDataStats, bool, uint32)
	enable(*mibTCPRow) uint32
}

const (
	statsDenied      = 5    // ERROR_ACCESS_DENIED
	statsUnsupported = 50   // ERROR_NOT_SUPPORTED
	statsNotFound    = 1168 // ERROR_NOT_FOUND
)

func collectEStats(ctx context.Context, rows []observedConnection, api tcpStatsAPI, elevated bool) {
	for i := range rows {
		if ctx.Err() != nil {
			return
		}
		r := &rows[i]
		if r.Entry != "" || r.TrafficBytes != nil {
			continue
		}
		key, ok := establishedRow(r.Local, r.Remote)
		if !ok {
			continue
		}
		data, enabled, status := api.read(&key)
		if status == 0 && !enabled {
			// Avoid changing collection on duplicate legs and local console sockets.
			if r.Excluded {
				continue
			}
			if !elevated {
				r.TrafficIssue = "permission"
				continue
			}
			status = api.enable(&key)
			if status == 0 {
				data, enabled, status = api.read(&key)
			}
		}
		switch status {
		case 0:
			if enabled {
				// Raw DataBytesOut can include retries. Use delivered stream bytes.
				if data.ThruBytesAcked > 1<<63-1 || data.ThruBytesReceived > 1<<63-1 {
					r.TrafficIssue = "unavailable"
					continue
				}
				r.TrafficBytes = &TrafficBytes{int64(data.ThruBytesAcked), int64(data.ThruBytesReceived)}
			} else {
				r.TrafficIssue = "unavailable"
			}
		case statsDenied:
			r.TrafficIssue = "permission"
		case statsUnsupported:
			r.TrafficIssue = "unsupported"
		case statsNotFound:
			// A socket may close between the TCP table and the counter query.
			continue
		default:
			r.TrafficIssue = "unavailable"
		}
	}
}
