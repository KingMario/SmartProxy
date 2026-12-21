//go:build !darwin && !windows

package main

import "context"

func fillSystemTraffic(context.Context, []observedConnection) {}
