package main

import (
	"context"
	"fmt"
	"net"
	"runtime"
	"time"
)

func getInterfaceInfo(ifaceName string) (int, string, error) {
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return 0, "", err
	}
	if iface.Flags&net.FlagUp == 0 {
		return 0, "", fmt.Errorf("interface %s is down", ifaceName)
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return 0, "", err
	}
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && !ipnet.IP.IsLoopback() {
			if ipnet.IP.To4() != nil {
				return iface.Index, ipnet.IP.String(), nil
			}
		}
	}
	return iface.Index, "", nil
}

func (p *ProxyServer) AutoDetectGFWIface() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		p.addLog(fmt.Sprintf("Failed to list interfaces: %v", err))
		return ""
	}

	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}

		idx, ip, err := getInterfaceInfo(iface.Name)
		if err != nil || ip == "" {
			continue
		}

		p.addLog(fmt.Sprintf("Testing interface %s (%s)...", iface.Name, ip))

		conn, err := dialInterfaceProbe("www.google.com:80", idx, ip)
		if err == nil {
			p.logInterfaceProbeSuccess(iface.Name, "GFW", conn)
			conn.Close()
			return iface.Name
		}
		p.addLog(fmt.Sprintf("Interface %s failed: %v", iface.Name, err))
	}

	p.addLog("No interface can reach www.google.com, setting GFW Interface to None")
	return ""
}

func (p *ProxyServer) AutoDetectCompanyIface() string {
	p.mu.RLock()
	if len(p.Config.CompanyDomains) == 0 {
		p.mu.RUnlock()
		p.addLog("No Company Domains configured, cannot detect Company Interface")
		return ""
	}
	targetDomain := p.Config.CompanyDomains[0]
	p.mu.RUnlock()

	ifaces, err := net.Interfaces()
	if err != nil {
		p.addLog(fmt.Sprintf("Failed to list interfaces: %v", err))
		return ""
	}

	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}

		idx, ip, err := getInterfaceInfo(iface.Name)
		if err != nil || ip == "" {
			continue
		}

		p.addLog(fmt.Sprintf("Testing interface %s (%s) for company domain %s...", iface.Name, ip, targetDomain))

		conn, err := dialInterfaceProbe(net.JoinHostPort(targetDomain, "80"), idx, ip)
		if err == nil {
			p.logInterfaceProbeSuccess(iface.Name, "Company VPN", conn)
			conn.Close()
			return iface.Name
		}
		conn, err = dialInterfaceProbe(net.JoinHostPort(targetDomain, "443"), idx, ip)
		if err == nil {
			p.logInterfaceProbeSuccess(iface.Name, "Company VPN", conn)
			conn.Close()
			return iface.Name
		}
		p.addLog(fmt.Sprintf("Interface %s failed for %s: %v", iface.Name, targetDomain, err))
	}

	p.addLog(fmt.Sprintf("No interface can reach %s, setting Company Interface to None", targetDomain))
	return ""
}

func dialInterfaceProbe(target string, index int, ip string) (net.Conn, error) {
	info := interfaceInfo{index: index}
	// Keep macOS's original address-family selection. Windows probes also need
	// the IPv4 source address, matching the proxy's existing outbound behavior.
	if runtime.GOOS == "windows" {
		info.ip = ip
	}
	return dialInterfaceTCP(context.Background(), target, info, 3*time.Second)
}

func (p *ProxyServer) logInterfaceProbeSuccess(name, purpose string, conn net.Conn) {
	via := ""
	if local, ok := conn.LocalAddr().(*net.TCPAddr); runtime.GOOS == "windows" && ok && local.IP.IsLoopback() {
		via = " (local VPN redirect; selected interface verified against Windows route)"
	}
	p.addLog(fmt.Sprintf("Interface %s is working for %s%s", name, purpose, via))
}
