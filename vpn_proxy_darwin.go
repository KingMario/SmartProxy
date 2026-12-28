package main

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type vpnWatcher struct {
	mu      sync.Mutex
	problem string
}

func scValue(command string) map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/scutil")
	cmd.Stdin = strings.NewReader(command + "\n")
	data, err := cmd.Output()
	if err != nil {
		return nil
	}
	return globalFields(string(data))
}

// The dynamic store also embeds per-interface dictionaries in __SCOPED__.
// Only top-level entries describe the default path used by URLSession.
func globalFields(data string) map[string]string {
	fields := map[string]string{}
	for _, line := range strings.Split(data, "\n") {
		if !strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "   ") {
			continue
		}
		if k, v, ok := strings.Cut(strings.TrimSpace(line), " : "); ok {
			fields[k] = v
		}
	}
	return fields
}

func primaryTunnel() string {
	for _, family := range []string{"IPv4", "IPv6"} {
		device := scValue("show State:/Network/Global/" + family)["PrimaryInterface"]
		if strings.HasPrefix(device, "utun") {
			return device
		}
		if device != "" {
			break
		}
	}
	return ""
}

func (v *vpnWatcher) status(view *proxyView) {
	tunnel := primaryTunnel()
	if tunnel != "" {
		view.Scope = tunnel
	}
	settings := scValue("show State:/Network/Global/Proxies")
	view.Active = true
	for _, scheme := range []string{"HTTP", "HTTPS"} {
		if settings[scheme+"Enable"] != "1" || settings[scheme+"Proxy"] != localProxyHost || settings[scheme+"Port"] != "17890" {
			view.Active = false
		}
	}
	if view.Enabled {
		v.mu.Lock()
		view.Error = v.problem
		v.mu.Unlock()
		if !view.Active && view.Error == "" {
			view.Error = "System proxy inactive. Check VPN proxy settings and authorization."
		}
	}
}

func (v *vpnWatcher) message(s string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.problem = s
}

func (v *vpnWatcher) start() func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	v.message("")
	go func() {
		defer close(done)
		exe, err := os.Executable()
		if err != nil {
			v.message("Cannot locate SmartProxy.")
			return
		}
		helper := filepath.Join(filepath.Dir(exe), "..", "Helpers", "SmartProxyVPN")
		if _, err = os.Stat(helper); err != nil {
			v.message("Install the complete SmartProxy app to manage VPN proxies.")
			return
		}
		install := true
		for ctx.Err() == nil {
			switch vpnService(install) {
			case 1:
				v.message("")
				err = runVPNClient(ctx, helper)
				if ctx.Err() != nil {
					if err != nil {
						log.Printf("VPN helper release: %v", err)
					}
					return
				}
				v.message("Cannot connect to the VPN helper. Check SmartProxy in Login Items & Extensions.")
			case 2:
				v.message("Allow SmartProxy in System Settings → General → Login Items & Extensions.")
			default:
				v.message("Could not register the VPN helper. Check the app signature and installation.")
				return
			}
			install = false
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
		}
	}()
	return func() { cancel(); <-done }
}

// Stdin closes on exit or a crash. Wait for the daemon's restoration
// reply before the desktop stops its listener.
func runVPNClient(ctx context.Context, helper string) error {
	cmd := exec.Command(helper, "--client")
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer pipe.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	select {
	case err = <-finished:
		return err
	case <-ctx.Done():
		pipe.Close()
		select {
		case err = <-finished:
			return err
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			return <-finished
		}
	}
}
