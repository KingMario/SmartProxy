package main

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	winInet            = windows.NewLazySystemDLL("wininet.dll")
	queryInternet      = winInet.NewProc("InternetQueryOptionW")
	setInternet        = winInet.NewProc("InternetSetOptionW")
	freeInternetString = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
)

// INTERNET_PER_CONN_OPTIONW has an eight-byte value union (DWORD, LPWSTR or FILETIME).
type connectionOption struct {
	code  uint32
	value [8 / unsafe.Sizeof(uintptr(0))]uintptr
}
type connectionOptions struct {
	size          uint32
	connection    *uint16
	count, failed uint32
	options       *connectionOption
}

func winProxySettings(next *proxySettings) (proxySettings, error) {
	// Never write the machine-wide profile.
	if policy, err := registry.OpenKey(registry.LOCAL_MACHINE, `Software\Policies\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE); err == nil {
		defer policy.Close()
		if v, _, err := policy.GetIntegerValue("ProxySettingsPerUser"); err == nil && v == 0 {
			return proxySettings{}, errProxyRead
		}
	}
	opts := [2]connectionOption{{code: 10}, {code: 2}} // FLAGS_UI, PROXY_SERVER
	list := connectionOptions{count: 2, options: &opts[0]}
	list.size = uint32(unsafe.Sizeof(list))
	const perConnection = 75
	if next == nil {
		n := list.size
		ok, _, _ := queryInternet.Call(0, perConnection, uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&n)))
		server := *(**uint16)(unsafe.Pointer(&opts[1].value))
		if server != nil {
			defer freeInternetString.Call(uintptr(unsafe.Pointer(server)))
		}
		if ok == 0 {
			return proxySettings{}, errProxyRead
		}
		flags := uint32(opts[0].value[0])
		return proxySettings{Flags: flags, HTTP: webProxy{Enabled: flags&2 != 0, Server: windows.UTF16PtrToString(server)}}, nil
	}
	server, err := windows.UTF16PtrFromString(next.HTTP.Server)
	if err != nil {
		return proxySettings{}, errProxyWrite
	}
	opts[0].code = 1 // FLAGS is required when setting the user's options.
	opts[0].value[0] = uintptr(next.Flags)
	opts[1].value[0] = uintptr(unsafe.Pointer(server))
	ok, _, _ := setInternet.Call(0, perConnection, uintptr(unsafe.Pointer(&list)), uintptr(list.size))
	runtime.KeepAlive(server)
	if ok == 0 {
		return proxySettings{}, errProxyWrite
	}
	setInternet.Call(0, 95, 0, 0) // INTERNET_OPTION_PROXY_SETTINGS_CHANGED
	setInternet.Call(0, 37, 0, 0) // INTERNET_OPTION_REFRESH
	return *next, nil
}

func desktopProxyPlatform() proxyPlatform {
	return proxyPlatform{
		scope: func() (string, error) { return "Windows · current user", nil },
		local: proxySettings{Flags: 3, HTTP: webProxy{Enabled: true, Server: fmt.Sprintf("%s:%d", localProxyHost, httpProxyPortConst)}},
		read:  func(string) (proxySettings, error) { return winProxySettings(nil) },
		write: func(_ string, from, to proxySettings) error {
			current, err := winProxySettings(nil)
			if err != nil {
				return err
			}
			if current != from {
				return errProxyChanged
			}
			if _, err = winProxySettings(&to); err != nil {
				return err
			}
			if actual, err := winProxySettings(nil); err != nil || actual != to {
				return errProxyWrite
			}
			return nil
		},
	}
}
