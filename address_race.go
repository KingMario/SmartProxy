package main

import (
	"context"
	"errors"
	"net"
	"time"
)

const addressParallelism = 3

// Round-robin across answer sets so one large RRset cannot occupy every slot.
func interleaveAddresses(sets [][]string) []string {
	seen := make(map[string]bool)
	var ips []string
	for i := 0; ; i++ {
		more := false
		for _, set := range sets {
			if i >= len(set) {
				continue
			}
			more = true
			if ip := set[i]; !seen[ip] {
				seen[ip] = true
				ips = append(ips, ip)
			}
		}
		if !more {
			return ips
		}
	}
}

// Only the winning socket leaves this function. Workers never send application
// data or mutate the caller's trace, including after the outer exit race ends.
func raceAddresses(parent context.Context, ips []string, dial func(context.Context, string) (net.Conn, error)) (net.Conn, error) {
	if err := parent.Err(); err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New("no addresses to connect")
	}
	if len(ips) == 1 {
		return dial(parent, ips[0])
	}
	ips = interleaveAddresses([][]string{ips})
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	results := make(chan result)
	var failures []error
	next := 0
	for completed := 0; completed < len(ips); completed++ {
		for next < len(ips) && next-completed < addressParallelism {
			ip := ips[next]
			// Leave time for queued addresses even if the first wave stalls.
			waves := (len(ips) - next + addressParallelism - 1) / addressParallelism
			next++
			go func() {
				attempt := ctx
				if deadline, ok := ctx.Deadline(); ok && waves > 1 {
					var stop context.CancelFunc
					attempt, stop = context.WithTimeout(ctx, min(2*time.Second, time.Until(deadline)/time.Duration(waves)))
					defer stop()
				}
				conn, err := dial(attempt, ip)
				select {
				case results <- result{conn, err}:
				case <-ctx.Done():
					if conn != nil {
						conn.Close()
					}
				}
			}()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case r := <-results:
			if err := ctx.Err(); err != nil {
				if r.conn != nil {
					r.conn.Close()
				}
				return nil, err
			}
			if r.err == nil {
				return r.conn, nil
			}
			failures = append(failures, r.err)
		}
	}
	return nil, errors.Join(failures...)
}
