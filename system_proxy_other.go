//go:build !windows

package main

import (
	"net"
	"os/exec"
	"runtime"
	"strings"
)

func detectSystemProxy() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	out, err := exec.Command("/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		return ""
	}
	fields := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if ok {
			fields[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	if fields["HTTPEnable"] != "1" || fields["HTTPProxy"] == "" || fields["HTTPPort"] == "" {
		return ""
	}
	return net.JoinHostPort(strings.Trim(fields["HTTPProxy"], "[]"), fields["HTTPPort"])
}
