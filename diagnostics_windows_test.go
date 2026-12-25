package main

import (
	"golang.org/x/sys/windows"
	"os"
	"testing"
	"unsafe"
)

// Opt in explicitly. Never touch the actual SmartProxy target.
func TestSessionDiagnosticCredential(t *testing.T) {
	if os.Getenv("SMARTPROXY_TEST_SESSION_CREDENTIAL") != "1" {
		t.Skip("requires interactive Windows session")
	}
	id, err := windows.GenerateGUID()
	if err != nil {
		t.Fatal(err)
	}
	target := "SmartProxy.Test." + id.String()
	name, _ := windows.UTF16PtrFromString(target)
	const fake = "sk-test-only-synthetic-value"
	if err := writeGenericPassword(target, fake, 1); err != nil {
		t.Fatal(err)
	}
	dll := windows.NewLazySystemDLL("advapi32.dll")
	defer func() {
		ok, _, e := dll.NewProc("CredDeleteW").Call(uintptr(unsafe.Pointer(name)), 1, 0)
		if ok == 0 {
			t.Error(e)
		}
	}()
	if readGenericPassword(target) != fake {
		t.Fatal("credential round-trip failed")
	}
}
