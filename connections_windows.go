package main

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

const connectionMonitorSupported = true

var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

func (p *ProxyServer) connectionSnapshot() ([]observedConnection, error) {
	const tcpTableOwnerPIDConnections = 4
	size := uint32(16384)
	for attempt := 0; attempt < 4; attempt++ {
		buf := make([]byte, size)
		status, _, _ := getExtendedTCPTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, tcpTableOwnerPIDConnections, 0)
		if windows.Errno(status) == windows.ERROR_INSUFFICIENT_BUFFER {
			continue
		}
		if status != 0 {
			return nil, windows.Errno(status)
		}
		rows, err := parseOwnerTable(buf)
		if err != nil {
			return nil, err
		}
		return p.describeConnections(rows, processNames(), adapterNames()), nil
	}
	return nil, windows.ERROR_INSUFFICIENT_BUFFER
}

// Read all assignments in one call instead of enumerating Windows adapters
// again for each interface. Missing metadata must not hide the socket itself.
func adapterNames() map[netip.Addr]string {
	names := map[netip.Addr]string{}
	size := uint32(16384)
	for attempt := 0; attempt < 3; attempt++ {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET, 0, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			break
		}
		for adapter := first; adapter != nil; adapter = adapter.Next {
			name := windows.UTF16PtrToString(adapter.FriendlyName)
			for a := adapter.FirstUnicastAddress; a != nil; a = a.Next {
				addr, ok := netip.AddrFromSlice(a.Address.IP().To4())
				if !ok {
					continue
				}
				if prior, exists := names[addr]; exists && prior != name {
					names[addr] = "Ambiguous"
				} else {
					names[addr] = name
				}
			}
		}
		break
	}
	return names
}

// MIB_TCPROW_OWNER_PID has six DWORDs. Address and port bytes use network order.
func parseOwnerTable(buf []byte) ([]tcpOwner, error) {
	const rowSize = 24
	if len(buf) < 4 || uint64(binary.LittleEndian.Uint32(buf)) > uint64((len(buf)-4)/rowSize) {
		return nil, fmt.Errorf("truncated TCP table")
	}
	n := int(binary.LittleEndian.Uint32(buf))
	rows := make([]tcpOwner, 0, n)
	endpoint := func(b []byte) netip.AddrPort {
		return netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[:4])), binary.BigEndian.Uint16(b[4:6]))
	}
	for i := 0; i < n; i++ {
		b := buf[4+i*rowSize:]
		if binary.LittleEndian.Uint32(b) != 5 {
			continue
		} // MIB_TCP_STATE_ESTAB
		rows = append(rows, tcpOwner{socketPair{endpoint(b[4:]), endpoint(b[12:])}, binary.LittleEndian.Uint32(b[20:])})
	}
	return rows, nil
}

func processNames() map[uint32]string {
	names := map[uint32]string{}
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return names
	}
	defer windows.CloseHandle(h)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		names[e.ProcessID] = windows.UTF16ToString(e.ExeFile[:])
	}
	return names
}
