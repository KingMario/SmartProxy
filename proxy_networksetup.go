package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type networkSetup func(...string) (string, error)

// Follow service order, not the VPN's default route. Only consider active
// physical devices. The service itself can have a user-defined name.
func (run networkSetup) physicalService(devices []string) (string, error) {
	out, err := run("-listnetworkserviceorder")
	if err != nil {
		return "", errProxyRead
	}
	name := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if label, rest, ok := strings.Cut(line, ") "); ok && strings.HasPrefix(label, "(") {
			name = ""
			if _, err := strconv.Atoi(label[1:]); err == nil {
				name = rest
			}
		} else if _, device, ok := strings.Cut(line, ", Device: "); ok && name != "" && !strings.HasPrefix(name, "-") && slices.Contains(devices, strings.TrimSuffix(device, ")")) {
			return name, nil
		}
	}
	return "", errNoProxyService
}

func (run networkSetup) readWeb(name, kind string) (webProxy, error) {
	raw, err := run("-get"+kind+"proxy", name)
	if err != nil {
		return webProxy{}, errProxyRead
	}
	fields := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	if fields["Authenticated Proxy Enabled"] != "0" {
		return webProxy{}, errors.New("Cannot manage authenticated or unknown network proxy settings.")
	}
	port, err := strconv.Atoi(fields["Port"])
	if err != nil || port < 0 || port > 65535 || (fields["Enabled"] != "Yes" && fields["Enabled"] != "No") {
		return webProxy{}, errProxyRead
	}
	return webProxy{Enabled: fields["Enabled"] == "Yes", Server: fields["Server"], Port: port}, nil
}

func (run networkSetup) read(name string) (proxySettings, error) {
	if name == "" || strings.HasPrefix(name, "-") {
		return proxySettings{}, errProxyRead
	}
	http, err := run.readWeb(name, "web")
	if err != nil {
		return proxySettings{}, err
	}
	https, err := run.readWeb(name, "secureweb")
	return proxySettings{HTTP: http, HTTPS: https}, err
}

func (run networkSetup) setWeb(name, kind string, to webProxy) error {
	flag := "-set" + kind + "proxy"
	if to.Server != "" && to.Port > 0 {
		if _, err := run(flag, name, to.Server, strconv.Itoa(to.Port), "off"); err != nil {
			return errProxyWrite
		}
	}
	if !to.Enabled {
		if _, err := run(flag+"state", name, "off"); err != nil {
			return errProxyWrite
		}
	}
	actual, err := run.readWeb(name, kind)
	// networksetup can leave an unused server value on a disabled service.
	if err != nil || (actual != to && (actual.Enabled || to.Enabled || to.Server != "")) {
		return errProxyWrite
	}
	return nil
}

func (run networkSetup) write(name string, from, to proxySettings) error {
	current, err := run.read(name)
	if err != nil {
		return err
	}
	if current != from {
		return errProxyChanged
	}
	if from.HTTP != to.HTTP {
		if err := run.setWeb(name, "web", to.HTTP); err != nil {
			_ = run.setWeb(name, "web", from.HTTP)
			return err
		}
	}
	if from.HTTPS != to.HTTPS {
		if err := run.setWeb(name, "secureweb", to.HTTPS); err != nil {
			_ = run.setWeb(name, "secureweb", from.HTTPS)
			if from.HTTP != to.HTTP {
				_ = run.setWeb(name, "web", from.HTTP)
			}
			return fmt.Errorf("HTTPS proxy: %w", err)
		}
	}
	return nil
}
