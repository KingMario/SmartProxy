//go:build !windows && !darwin

package main

func desktopProxyPlatform() proxyPlatform { return proxyPlatform{} }
