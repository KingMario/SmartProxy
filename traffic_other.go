//go:build !darwin

package main

import "context"

func systemTraffic(context.Context) map[trafficKey]*TrafficBytes { return nil }
