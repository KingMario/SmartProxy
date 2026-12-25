package main

import (
	"golang.org/x/sys/windows"
	"os/exec"
	"unsafe"
)

const credentialManager = "Credential Manager"

func openCredentials(bool) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	return exec.Command(dir+"\\control.exe", "/name", "Microsoft.CredentialManager").Run()
}

// CREDENTIALW through CredentialBlob. Generic credentials created in
// Credential Manager store their password as UTF-16 bytes without a terminator.
type credentialPrefix struct {
	flags, kind     uint32
	target, comment *uint16
	written         windows.Filetime
	size            uint32
	blob            *uint16
}

func readDiagnosticKey() string {
	return readGenericPassword("SmartProxy.OpenAI")
}

func readGenericPassword(target string) string {
	dll := windows.NewLazySystemDLL("advapi32.dll")
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return ""
	}
	var cred *credentialPrefix
	ok, _, _ := dll.NewProc("CredReadW").Call(uintptr(unsafe.Pointer(name)), 1, 0, uintptr(unsafe.Pointer(&cred)))
	if ok == 0 || cred == nil {
		return ""
	}
	defer dll.NewProc("CredFree").Call(uintptr(unsafe.Pointer(cred)))
	if cred.blob == nil || cred.size%2 != 0 || cred.size > 2560 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice(cred.blob, cred.size/2))
}
