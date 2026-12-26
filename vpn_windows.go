package main

import (
	"encoding/binary"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

func systemRoutes() []routeEntry {
	var table *windows.MibIpForwardTable2
	if windows.GetIpForwardTable2(windows.AF_INET, &table) != nil {
		return nil
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	active := map[uint32]string{}
	_, _, err := inspectAdapters(func(a *windows.IpAdapterAddresses, name string) { active[a.IfIndex] = name })
	if err != nil {
		return nil
	}
	var routes []routeEntry
	for _, r := range table.Rows() {
		name := active[r.InterfaceIndex]
		if name == "" || r.Loopback != 0 || r.ValidLifetime == 0 {
			continue
		}
		var ip [4]byte
		binary.NativeEndian.PutUint32(ip[:], r.DestinationPrefix.Prefix.Data[0])
		prefix := netip.PrefixFrom(netip.AddrFrom4(ip), int(r.DestinationPrefix.PrefixLength))
		if prefix.IsValid() {
			routes = append(routes, routeEntry{name, prefix})
		}
	}
	return routes
}

func physicalExits() []string { _, best := hardwareExits(); return best }

func hardwareExits() ([]string, []string) {
	var all []string
	var names []string
	best := ^uint32(0)
	_, _, err := inspectAdapters(func(a *windows.IpAdapterAddresses, name string) {
		if name == "" || (a.IfType != 6 && a.IfType != 71) {
			return
		}
		row := windows.MibIfRow2{InterfaceIndex: a.IfIndex}
		// IF_TYPE alone cannot distinguish a TAP adapter from wired Ethernet.
		const hardwareInterface = 1
		if windows.GetIfEntry2Ex(windows.MibIfTableNormalWithoutStatistics, &row) != nil || row.InterfaceAndOperStatusFlags&hardwareInterface == 0 {
			return
		}
		for g := a.FirstGatewayAddress; g != nil; g = g.Next {
			if ip := g.Address.IP().To4(); ip != nil && ip.IsGlobalUnicast() {
				all = append(all, name)
				if a.Ipv4Metric < best {
					names = nil
					best = a.Ipv4Metric
				}
				if a.Ipv4Metric == best {
					names = append(names, name)
				}
				return
			}
		}
	})
	if err != nil {
		return nil, nil
	}
	return all, names
}
