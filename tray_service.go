//go:build !headless

package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/getlantern/systray"
)

func runServiceTray(dir string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	base := filepath.Join(home, ".smart-proxy")
	if os.MkdirAll(base, 0700) != nil {
		return
	}
	release, err := acquireInstanceLock(filepath.Join(base, "smart-proxy.lock"))
	if err != nil {
		return
	}
	defer release()
	m := &proxyControl{path: filepath.Join(base, "config.json.system-proxy.json"), osProxy: desktopProxyPlatform()}
	if m.osProxy.scope == nil {
		return
	}
	if err := m.loadPreference(); err != nil {
		log.Print(err)
		return
	}
	agent := trayAgent{control: m}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	console, closeConsole, err := startTrayConsole(dir, controlService)
	if err != nil {
		log.Print(err)
		return
	}
	defer closeConsole()
	done := make(chan struct{})
	systray.Run(func() {
		setPlatformTrayIcon()
		open := systray.AddMenuItem("Open Configuration", "Manage the system service")
		manage := systray.AddMenuItemCheckbox("Manage system proxy automatically", "Use 127.0.0.1:17890 while the service is ready", m.lease.Enabled)
		systray.AddSeparator()
		quit := systray.AddMenuItem("Quit Tray", "Restore proxy settings and leave the service running")
		go func() {
			defer close(done)
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				err := agent.poll(ctx, dir)
				if err != nil {
					log.Print(err)
					systray.SetTooltip(err.Error())
				} else if agent.ready {
					systray.SetTooltip("SmartProxy service ready")
				} else {
					systray.SetTooltip("SmartProxy service unavailable")
				}
				if m.lease.Enabled != manage.Checked() {
					if m.lease.Enabled {
						manage.Check()
					} else {
						manage.Uncheck()
					}
				}
				select {
				case <-open.ClickedCh:
					if url, err := consoleLogin(console); err == nil {
						openBrowser(url)
					} else {
						log.Print(err)
					}
				case <-manage.ClickedCh:
					if m.lease.Enabled {
						err = m.restore(false)
					} else if agent.ready && agent.misses == 0 {
						err = m.enable()
					} else {
						err = m.store(proxyLease{Enabled: true})
					}
					m.setWatch(agent.ready && m.lease.Enabled)
					if err != nil {
						log.Print(err)
						systray.SetTooltip(err.Error())
					}
				case <-quit.ClickedCh:
					systray.Quit()
					return
				case <-tick.C:
				case <-ctx.Done():
					systray.Quit()
					return
				}
			}
		}()
	}, func() {
		cancel()
		<-done
		if err := m.quit(); err != nil {
			log.Print(err)
		}
	})
}
