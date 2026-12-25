//go:build !windows && !darwin

package main

import "errors"

const credentialManager = ""

func openCredentials(bool) error { return errors.New("unavailable") }
func readDiagnosticKey() string  { return "" }
