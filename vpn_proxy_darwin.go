package main

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Pinned by build.sh after signing the nested executable.
var vpnHelperHash string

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
	wake := make(chan struct{}, 1)
	notify := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	stop, err := observeInterfaceChanges(notify)
	if err != nil {
		stop = func() {}
	}
	v.message("")
	go func() {
		defer close(done)
		defer stop()
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		notify()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-wake:
			}
			if primaryTunnel() == "" {
				continue
			}
			v.message("Waiting for macOS authorization to manage VPN proxies.")
			if v.runVPNHelper(ctx) != nil && ctx.Err() == nil {
				v.message("VPN proxy helper unavailable. Toggle automatic management off and on to authorize again.")
			}
			return
		}
	}()
	return func() { cancel(); <-done }
}

// Run only the pinned helper from a root-private copy. No network values
// or application paths are interpolated into the authorization script.
const authorizeVPN = `on run argv
 set sourceFile to quoted form of (item 1 of argv)
 set digest to quoted form of (item 2 of argv)
 set channel to quoted form of (item 3 of argv)
 set scriptText to "set -eu
d=$(/usr/bin/mktemp -d /private/var/run/SmartProxy.XXXXXX)
trap '/bin/rm -f \"$d/helper\"; /bin/rmdir \"$d\"' EXIT
/bin/cat " & sourceFile & " > \"$d/helper\"
sum=$(/usr/bin/openssl dgst -sha256 -r \"$d/helper\")
[ \"${sum%% *}\" = " & digest & " ]
/bin/chmod 700 \"$d/helper\"
\"$d/helper\" " & channel
 with timeout of 2147483 seconds
 do shell script scriptText with administrator privileges with prompt "SmartProxy needs permission to manage HTTP and HTTPS proxy settings while a VPN is primary."
 end timeout
end run`

func (v *vpnWatcher) runVPNHelper(ctx context.Context) error {
	exe, err := os.Executable()
	if err != nil || len(vpnHelperHash) != 64 {
		return errors.New("missing signed VPN helper")
	}
	helper := filepath.Join(filepath.Dir(exe), "..", "Helpers", "SmartProxyVPN")
	dir, err := os.MkdirTemp("/private/tmp", "smartproxy-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "control")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	cmd := exec.Command("/usr/bin/osascript", "-e", authorizeVPN, helper, vpnHelperHash, path)
	if err = cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait(); listener.Close() }()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	conn, err := listener.AcceptUnix()
	if err != nil {
		_ = cmd.Process.Kill()
		return err
	}
	defer conn.Close()
	listener.Close()
	v.message("")
	select {
	case <-ctx.Done():
		// EOF triggers restoration. Wait for the helper to finish before
		// releasing the physical service or shutting down the HTTP listener.
		conn.CloseWrite()
		select {
		case err = <-exited:
			return err
		case <-time.After(5 * time.Second):
			return errors.New("VPN proxy restoration timed out")
		}
	case <-exited:
		return errors.New("VPN helper stopped")
	}
}
