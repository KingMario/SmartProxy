//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework ServiceManagement -framework Foundation
int spVPNService(int install);
*/
import "C"

func vpnService(install bool) int {
	if install {
		return int(C.spVPNService(1))
	}
	return int(C.spVPNService(0))
}
