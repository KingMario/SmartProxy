package main

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

func controlService(ctx context.Context, action string) error {
	verb := map[string]string{"start": "Start", "stop": "Stop", "restart": "Restart"}[action]
	if verb == "" {
		return errors.New("invalid service operation")
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	shell := filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe")
	// Only the fixed service operation is elevated. Do not inherit user profiles.
	script := "$ErrorActionPreference='Stop'; $p=Start-Process -FilePath ($PSHOME+'\\powershell.exe') -Verb RunAs -WindowStyle Hidden -Wait -PassThru -ArgumentList '-NoProfile -NonInteractive -Command Microsoft.PowerShell.Management\\" + verb + "-Service -Name SmartProxy -ErrorAction Stop'; exit $p.ExitCode"
	cmd := exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}
