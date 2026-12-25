//go:build !headless

package main

import (
	"github.com/getlantern/systray"
	"time"
)

func runServiceTray(dir string) {
	done := make(chan struct{})
	systray.Run(func() {
		setPlatformTrayIcon()
		open := systray.AddMenuItem("Open Configuration", "Manage the system service")
		systray.AddSeparator()
		quit := systray.AddMenuItem("Quit Tray", "Leave the proxy service running")
		go func() {
			tick := time.NewTicker(5 * time.Second)
			defer tick.Stop()
			for {
				_, err := readConsole(dir)
				if err == nil {
					systray.SetTooltip("SmartProxy service")
				} else {
					systray.SetTooltip("SmartProxy service unavailable")
				}
				select {
				case <-open.ClickedCh:
					if url, err := consoleLogin(dir); err == nil {
						openBrowser(url)
					} else {
						systray.SetTooltip("Cannot connect to SmartProxy service")
					}
				case <-quit.ClickedCh:
					systray.Quit()
					return
				case <-tick.C:
				case <-done:
					return
				}
			}
		}()
	}, func() { close(done) })
}
