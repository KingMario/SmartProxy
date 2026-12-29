//go:build !windows && !darwin

package main

import (
	"context"
	"errors"
)

func controlService(context.Context, string) error { return errors.New("unsupported service manager") }
