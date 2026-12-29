package main

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func TestCollectDNSAnswers(t *testing.T) {
	results := make(chan dnsAnswer, 3)
	results <- dnsAnswer{err: errors.New("unavailable")}
	results <- dnsAnswer{ips: []string{"a", "b", "c"}, ttl: time.Minute}
	results <- dnsAnswer{ips: []string{"d", "a"}, ttl: time.Second}
	ips, ttl, err := collectDNSAnswers(t.Context(), results, 3, nil)
	if err != nil || !slices.Equal(ips, []string{"a", "d", "b", "c"}) || ttl != time.Second {
		t.Fatal(ips, ttl, err)
	}
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	results <- dnsAnswer{ips: []string{"a"}}
	ips, _, err = collectDNSAnswers(ctx, results, 2, nil)
	if err != nil || !slices.Equal(ips, []string{"a"}) {
		t.Fatal("stalled secondary", ips, err)
	}
}

func TestRaceAddressesUsesWinnerClosesLateSocket(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	slow, peer := net.Pipe()
	defer peer.Close()
	fast, other := net.Pipe()
	defer other.Close()
	started := make(chan struct{})
	got, err := raceAddresses(ctx, []string{"slow", "fast"}, func(ctx context.Context, ip string) (net.Conn, error) {
		if ip == "slow" {
			close(started)
			<-ctx.Done()
			return slow, nil
		}
		<-started
		return fast, nil
	})
	if err != nil || got != fast {
		t.Fatal(got, err)
	}
	defer got.Close()
	peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal("late socket not closed", err)
	}
}

func TestRaceAddressesBoundedAndDistinct(t *testing.T) {
	var active, calls atomic.Int32
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	full := make(chan struct{})
	failure := errors.New("refused")
	_, err := raceAddresses(ctx, []string{"a", "a", "b", "c", "d", "e", "f"}, func(ctx context.Context, ip string) (net.Conn, error) {
		if active.Add(1) > addressParallelism {
			t.Error("too many active dials")
		}
		defer active.Add(-1)
		if calls.Add(1) == addressParallelism {
			close(full)
		}
		select {
		case <-full:
		case <-ctx.Done():
			t.Error("initial wave did not overlap")
		}
		return nil, failure
	})
	if !errors.Is(err, failure) || calls.Load() != 6 {
		t.Fatal(calls.Load(), err)
	}
}

func TestRaceAddressesLeavesTimeForQueuedIP(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer stop()
	a, b := net.Pipe()
	defer b.Close()
	got, err := raceAddresses(ctx, []string{"a", "b", "c", "d"}, func(ctx context.Context, ip string) (net.Conn, error) {
		if ip == "d" {
			return a, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if err != nil || got != a {
		t.Fatal(got, err)
	}
	got.Close()
}
