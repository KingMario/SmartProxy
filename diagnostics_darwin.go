package main

import (
	"os/exec"
	"strings"
)

const credentialManager = "Passwords"

func openCredentials(keychain bool) error {
	if keychain {
		return openKeychain()
	}
	if exec.Command("/usr/bin/open", "-a", "Passwords").Run() == nil {
		return nil
	}
	return openKeychain()
}

func openKeychain() error { return exec.Command("/usr/bin/open", "-a", "Keychain Access").Run() }

// Only ask for the dedicated SmartProxy record, never a website login.
// Passwords may isolate iCloud entries from the login keychain.
func readDiagnosticKey() string {
	for _, args := range [][]string{
		{"find-generic-password", "-s", "SmartProxy.OpenAI", "-a", "SmartProxy", "-w"},
		{"find-internet-password", "-s", "smartproxy-openai.invalid", "-a", "SmartProxy", "-w"},
	} {
		if data, err := exec.Command("/usr/bin/security", args...).Output(); err == nil {
			return strings.TrimSpace(string(data))
		}
	}
	return ""
}
