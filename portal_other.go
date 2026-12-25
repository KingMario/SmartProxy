//go:build !windows && !darwin

package main

import "context"

func platformPortalCheck(context.Context, string) portalCheck { return portalCheck{} }
