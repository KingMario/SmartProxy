package main

import (
	"context"
	"errors"
	"os/exec"
)

func controlService(ctx context.Context, action string) error {
	const start = "/bin/launchctl bootstrap system /Library/LaunchDaemons/local.smartproxy.service.plist"
	const stop = "/bin/launchctl bootout system/local.smartproxy.service"
	script := map[string]string{"start": start, "stop": stop, "restart": stop + " && " + start}[action]
	if script == "" {
		return errors.New("invalid service operation")
	}
	return exec.CommandContext(ctx, "/usr/bin/osascript", "-e", `do shell script "`+script+`" with administrator privileges`).Run()
}
