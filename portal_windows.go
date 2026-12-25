package main

import (
	"context"
	"net/url"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func platformPortalCheck(_ context.Context, _ string) portalCheck {
	if policy, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Policies\Microsoft\Windows\NetworkConnectivityStatusIndicator`, registry.QUERY_VALUE); err == nil {
		defer policy.Close()
		if v, _, err := policy.GetIntegerValue("NoActiveProbe"); err == nil && v != 0 {
			return portalCheck{}
		}
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\NlaSvc\Parameters\Internet`, registry.QUERY_VALUE)
	if err != nil {
		return portalCheck{}
	}
	defer k.Close()
	if v, _, err := k.GetIntegerValue("EnableActiveProbing"); err != nil || v != 1 {
		return portalCheck{}
	}
	host, _, _ := k.GetStringValue("ActiveWebProbeHost")
	path, _, _ := k.GetStringValue("ActiveWebProbePath")
	expected, _, _ := k.GetStringValue("ActiveWebProbeContent")
	if host == "" || strings.ContainsAny(host, "/:@?#") || path == "" || strings.TrimSpace(expected) == "" {
		return portalCheck{}
	}
	u := url.URL{Scheme: "http", Host: host, Path: "/" + strings.TrimLeft(path, "/")}
	return portalCheck{parsePortalURL(u.String()), strings.TrimSpace(expected)}
}
