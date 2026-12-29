package main

import "strings"

// Only an exact match proves the old list is still intact. A changed list
// belongs to the user, including any manually re-added private ranges.
func (l proxyLease) unmanagedBypass(current, sep string) string {
	if l.Previous == nil || len(l.Added) == 0 || sep == "" {
		return current
	}
	before := l.Previous.Bypass
	prefix := before
	if prefix != "" && !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	if current == prefix+strings.Join(l.Added, sep) {
		return before
	}
	return current
}
