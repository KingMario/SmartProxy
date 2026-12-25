package main

import (
	"errors"
	"os/exec"
	"strings"
)

const credentialManager = "Passwords"

func promptDiagnosticKey() (string, error) {
	// Use a separate native dialog so the tray event loop remains responsive.
	const script = `activate
 try
 set resultDialog to display dialog "Enter your OpenAI API key to save it in Keychain." default answer "" with title "SmartProxy" buttons {"Cancel", "Save"} default button "Save" cancel button "Cancel" with hidden answer
 return "saved:" & (text returned of resultDialog)
 on error number -128
 return "cancelled"
 end try`
	data, err := exec.Command("/usr/bin/osascript", "-e", script).Output()
	defer clear(data)
	if err != nil {
		return "", err
	}
	result := strings.TrimSpace(string(data))
	if result == "cancelled" {
		return "", errPromptCancelled
	}
	value, ok := strings.CutPrefix(result, "saved:")
	if !ok {
		return "", errors.New("unexpected prompt result")
	}
	return value, nil
}

func saveDiagnosticKey(value string) error {
	// security -i accepts commands on stdin. Only pass the restricted key
	// alphabet so user input cannot become an option or a second command.
	if !validDiagnosticKey(value) {
		return errors.New("invalid key")
	}
	cmd := exec.Command("/usr/bin/security", "-i")
	cmd.Stdin = strings.NewReader("add-generic-password -U -s SmartProxy.OpenAI -a SmartProxy -w " + value + "\n")
	return cmd.Run()
}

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
