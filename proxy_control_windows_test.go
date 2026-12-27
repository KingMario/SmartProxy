package main

import "testing"

// No writes to the interactive user's Internet settings.
func TestWinInternetRead(t *testing.T) {
	p := desktopProxyPlatform()
	value, err := p.read("")
	if err != nil {
		t.Skip("Windows user proxy unavailable", err)
	}
	t.Logf("Manual proxy enabled=%v, matches local listener=%v", value.HTTP.Enabled, value.HTTP == p.local.HTTP)
	if value.HTTP.Enabled && value.HTTP.Server == "" {
		t.Error("enabled proxy has no server")
	}
}
