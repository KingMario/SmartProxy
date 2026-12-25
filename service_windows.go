package main

import (
	"context"
	"golang.org/x/sys/windows/svc"
)

type windowsService string

func runPlatformService(dir string) error { return svc.Run("SmartProxy", windowsService(dir)) }
func (s windowsService) Execute(_ []string, changes <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	current := svc.Status{State: svc.StartPending, WaitHint: 30000}
	status <- current
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- serveProxy(ctx, string(s), func() { close(ready) }) }()
	for {
		select {
		case <-ready:
			ready = nil
			current = svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
			status <- current
		case req := <-changes:
			switch req.Cmd {
			case svc.Interrogate:
				status <- current
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending, WaitHint: 20000}
				cancel()
				<-done
				return false, 0
			}
		case err := <-done:
			if err != nil {
				return true, 1
			}
			return false, 0
		}
	}
}
