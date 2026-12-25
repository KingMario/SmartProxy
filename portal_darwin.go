package main

import (
	"context"
	"os/exec"
)

// DHCP option 114 advertises an RFC 8908 HTTPS API, not a login page.
func platformPortalCheck(ctx context.Context, iface string) portalCheck {
	out, err := exec.CommandContext(ctx, "/usr/sbin/ipconfig", "getoption", iface, "114").Output()
	if err != nil {
		return portalCheck{}
	}
	return dhcpPortalCheck(string(out))
}
