//go:build !windows

package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func networkAttributes() ([]string, []adapterProfile, error) {
	var profiles []adapterProfile
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, nil, err
	}
	var parts []string
	for _, i := range ifaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			return nil, nil, err
		}
		active := false
		for _, a := range addrs {
			if ip, ok := a.(*net.IPNet); ok && ip.IP.To4() != nil && ip.IP.IsGlobalUnicast() {
				active = true
				parts = append(parts, i.Name+" ip "+a.String())
			}
		}
		if active {
			profiles = append(profiles, classifyAdapter(i.Name, "", 0))
		}
	}
	if len(parts) == 0 {
		return nil, nil, nil
	}
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--dns").Output()
		if err != nil {
			return nil, nil, err
		}
		for _, line := range strings.Split(string(out), "\n") {
			field := strings.TrimSpace(line)
			if strings.HasPrefix(field, "nameserver[") || strings.HasPrefix(field, "if_index") || strings.HasPrefix(field, "domain ") {
				parts = append(parts, field)
			}
		}
		route, err := exec.CommandContext(ctx, "/sbin/route", "-n", "get", "default").Output()
		if err != nil {
			return nil, nil, err
		}
		for _, line := range strings.Split(string(route), "\n") {
			field := strings.TrimSpace(line)
			if strings.HasPrefix(field, "gateway:") || strings.HasPrefix(field, "interface:") {
				parts = append(parts, field)
			}
		}
	} else if data, err := os.ReadFile("/etc/resolv.conf"); err == nil {
		parts = append(parts, string(data))
	}
	return parts, profiles, nil
}
