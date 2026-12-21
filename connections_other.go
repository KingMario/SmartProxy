//go:build !windows && (!darwin || !cgo)

package main

const connectionMonitorSupported = false

func (p *ProxyServer) connectionSnapshot() ([]observedConnection, error) { return nil, nil }
