package main

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func networkAttributes() ([]string, []adapterProfile, error) {
	return inspectAdapters(nil)
}

func inspectAdapters(visit func(*windows.IpAdapterAddresses, string)) ([]string, []adapterProfile, error) {
	var profiles []adapterProfile
	size := uint32(16384)
	for range 4 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		var parts []string
		for a := first; a != nil; a = a.Next {
			if a.OperStatus != windows.IfOperStatusUp || a.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK {
				continue
			}
			name := windows.UTF16PtrToString(a.FriendlyName)
			active := false
			for u := a.FirstUnicastAddress; u != nil; u = u.Next {
				ip := u.Address.IP().To4()
				if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
					continue
				}
				active = true
				parts = append(parts, fmt.Sprintf("%s ip %s/%d", name, ip, u.OnLinkPrefixLength))
			}
			if !active {
				continue
			}
			if visit != nil {
				visit(a, name)
			}
			profiles = append(profiles, classifyAdapter(name, windows.UTF16PtrToString(a.Description), a.IfType))
			parts = append(parts, fmt.Sprintf("%s net %v metric %d", name, a.NetworkGuid, a.Ipv4Metric))
			for g := a.FirstGatewayAddress; g != nil; g = g.Next {
				parts = append(parts, name+" gw "+g.Address.IP().String())
			}
			var dns []string
			for d := a.FirstDnsServerAddress; d != nil; d = d.Next {
				dns = append(dns, d.Address.IP().String())
			}
			parts = append(parts, name+" dns "+strings.Join(dns, ","))
		}
		return parts, profiles, nil
	}
	return nil, nil, windows.ERROR_BUFFER_OVERFLOW
}
