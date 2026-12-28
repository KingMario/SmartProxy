//go:build darwin && !cgo

package main

func vpnService(bool) int { return -1 }
