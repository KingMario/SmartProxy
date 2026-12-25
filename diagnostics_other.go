//go:build !windows && !darwin

package main

import "errors"

const credentialManager = ""

func promptDiagnosticKey() (string, error) { return "", errors.New("unavailable") }
func saveDiagnosticKey(string) error       { return errors.New("unavailable") }

func openCredentials(bool) error { return errors.New("unavailable") }
func readDiagnosticKey() string  { return "" }
