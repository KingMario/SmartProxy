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
	account, _ := windows.UTF16PtrFromString("SmartProxy-Test")
	const fake = "sk-test-only-synthetic-value"
	blob, _ := windows.UTF16FromString(fake)
	cred := struct {
		credentialPrefix
		persist, count uint32
		attributes     uintptr
		alias, user    *uint16
	}{credentialPrefix: credentialPrefix{kind: 1, target: name, size: uint32(len(blob)-1) * 2, blob: &blob[0]}, persist: 1, user: account}
	dll := windows.NewLazySystemDLL("advapi32.dll")
	ok, _, e := dll.NewProc("CredWriteW").Call(uintptr(unsafe.Pointer(&cred)), 0)
	if ok == 0 {
		t.Fatal(e)
	}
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
