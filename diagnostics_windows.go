package main

import (
	"golang.org/x/sys/windows"
	"os/exec"
	"syscall"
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

const diagnosticTarget = "SmartProxy.OpenAI"

func promptDiagnosticKey() (string, error) {
	type uiInfo struct {
		size             uint32
		parent           uintptr
		message, caption *uint16
		banner           uintptr
	}
	var info uiInfo
	info.size = uint32(unsafe.Sizeof(info))
	info.message, _ = windows.UTF16PtrFromString("Enter your OpenAI API key as the password. OK saves it to SmartProxy.OpenAI on this computer.")
	info.caption, _ = windows.UTF16PtrFromString("SmartProxy — OpenAI API key")
	target, _ := windows.UTF16PtrFromString(diagnosticTarget)
	var account [514]uint16
	copy(account[:], windows.StringToUTF16("SmartProxy"))
	var password [257]uint16 // CREDUI_MAX_PASSWORD_LENGTH + terminator
	defer clear(password[:])
	const doNotPersist, alwaysShow, generic, keepUsername = 0x2, 0x80, 0x40000, 0x100000
	// CredUI must not overwrite the existing key until format checks succeed.
	rc, _, _ := windows.NewLazySystemDLL("credui.dll").NewProc("CredUIPromptForCredentialsW").Call(
		uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(target)), 0, 0,
		uintptr(unsafe.Pointer(&account[0])), uintptr(len(account)),
		uintptr(unsafe.Pointer(&password[0])), uintptr(len(password)), 0,
		doNotPersist|alwaysShow|generic|keepUsername)
	if syscall.Errno(rc) == windows.ERROR_CANCELLED {
		return "", errPromptCancelled
	}
	if rc != 0 {
		return "", syscall.Errno(rc)
	}
	// A full buffer may indicate silent truncation.
	if password[len(password)-2] != 0 {
		return "", windows.ERROR_INSUFFICIENT_BUFFER
	}
	return windows.UTF16ToString(password[:]), nil
}

func saveDiagnosticKey(value string) error {
	return writeGenericPassword(diagnosticTarget, value, 2) // CRED_PERSIST_LOCAL_MACHINE
}

func writeGenericPassword(target, value string, persist uint32) error {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	account, _ := windows.UTF16PtrFromString("SmartProxy")
	blob, err := windows.UTF16FromString(value)
	if err != nil {
		return err
	}
	defer clear(blob)
	cred := struct {
		credentialPrefix
		persist, count uint32
		attributes     uintptr
		alias, user    *uint16
	}{credentialPrefix: credentialPrefix{kind: 1, target: name, size: uint32(len(blob)-1) * 2, blob: &blob[0]}, persist: persist, user: account}
	ok, _, e := windows.NewLazySystemDLL("advapi32.dll").NewProc("CredWriteW").Call(uintptr(unsafe.Pointer(&cred)), 0)
	if ok == 0 {
		return e
	}
	return nil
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
	return readGenericPassword(diagnosticTarget)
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
