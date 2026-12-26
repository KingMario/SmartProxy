//go:build !windows

package main

import (
	"context"
	"net"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func systemRoutes() []routeEntry {
	if runtime.GOOS != "darwin" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/netstat", "-rn", "-f", "inet").Output()
	if err != nil {
		return nil
	}
	return macRoutes(string(out))
}

func physicalExits() []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/networksetup", "-listallhardwareports").Output()
	if err != nil {
		return nil
	}
	var exits []string
	for _, line := range strings.Split(string(out), "\n") {
		name, ok := strings.CutPrefix(line, "Device: ")
		if !ok || !strings.HasPrefix(name, "en") {
			continue
		}
		iface, err := net.InterfaceByName(name)
		if err != nil || iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			if ip, ok := addr.(*net.IPNet); ok && ip.IP.To4() != nil && ip.IP.IsGlobalUnicast() {
				exits = append(exits, name)
				break
			}
		}
	}
	return exits
}

func hardwareExits() ([]string, []string) {
	exits := physicalExits()
	return exits, exits
}
