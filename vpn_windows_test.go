package main

import (
	"golang.org/x/sys/windows"
	"testing"
)

func TestWindowsVPNObservation(t *testing.T) {
	_, profiles, err := networkAttributes()
	if err != nil {
		t.Fatal(err)
	}
	p := &ProxyServer{}
	rows, err := p.connectionSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	physical := chooseVPNExit(physicalExits())
	paths := discoverPaths(physical, systemRoutes())
	t.Logf("elevated=%t physical=%q alternative=%q host exceptions=%d candidate groups=%d", windows.GetCurrentProcessToken().IsElevated(), physical, paths.alternative, len(paths.hosts), len(tunnelPaths(rows, profiles, paths)))
}
