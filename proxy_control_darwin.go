package main

import (
	"context"
	"os/exec"
	"time"
)

func desktopProxyPlatform() proxyPlatform {
	run := networkSetup(func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/sbin/networksetup", args...).Output()
		return string(out), err
	})
	local := webProxy{true, localProxyHost, httpProxyPortConst}
	vpn := &vpnWatcher{}
	return proxyPlatform{bypassSep: "\n", watch: vpn.start, effective: vpn.status, scope: func() (string, error) { return run.physicalService(physicalExits()) }, local: proxySettings{HTTP: local, HTTPS: local}, read: run.read, write: run.write}
}
