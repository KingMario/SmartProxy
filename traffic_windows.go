package main

import (
	"context"
	"unsafe"

	"golang.org/x/sys/windows"
)

const tcpConnectionEstatsData = 1

var (
	ipHelper    = windows.NewLazySystemDLL("iphlpapi.dll")
	getTCPStats = ipHelper.NewProc("GetPerTcpConnectionEStats")
	setTCPStats = ipHelper.NewProc("SetPerTcpConnectionEStats")
)

type windowsTCPStats struct{}

func (windowsTCPStats) read(row *mibTCPRow) (tcpDataStats, bool, uint32) {
	var data tcpDataStats
	var enabled byte // TCP_ESTATS_DATA_RW_v0.EnableCollection is a BOOLEAN.
	if getTCPStats.Find() != nil {
		return data, false, statsUnsupported
	}
	status, _, _ := getTCPStats.Call(
		uintptr(unsafe.Pointer(row)), tcpConnectionEstatsData,
		uintptr(unsafe.Pointer(&enabled)), 0, unsafe.Sizeof(enabled),
		0, 0, 0,
		uintptr(unsafe.Pointer(&data)), 0, unsafe.Sizeof(data))
	return data, enabled == 1, uint32(status)
}

func (windowsTCPStats) enable(row *mibTCPRow) uint32 {
	if setTCPStats.Find() != nil {
		return statsUnsupported
	}
	enabled := byte(1)
	status, _, _ := setTCPStats.Call(uintptr(unsafe.Pointer(row)), tcpConnectionEstatsData,
		uintptr(unsafe.Pointer(&enabled)), 0, unsafe.Sizeof(enabled), 0)
	return uint32(status)
}

func fillSystemTraffic(ctx context.Context, rows []observedConnection) {
	collectEStats(ctx, rows, windowsTCPStats{}, windows.GetCurrentProcessToken().IsElevated())
}
