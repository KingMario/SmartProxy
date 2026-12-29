package main

import (
	"context"
	"sync"
	"time"
)

// Owned by a networkEpoch. Never share a socket, an IP or a DNS result.
const (
	exitLifetime = 2 * time.Minute
	slowSetup    = 500 * time.Millisecond
	exitLimit    = 1024
)

type exitChoice struct {
	name  string
	until time.Time
	ready chan struct{}
	err   error
}

type exitCache struct {
	health    addressHealth
	mu        sync.Mutex
	entries   map[qualityKey]*exitChoice
	fallbacks map[string]*fallbackState
}

// A miss elects one caller to race. Publication via close(ready) also
// releases all waiters on failure, without serial retries during an outage.
func (c *exitCache) acquire(ctx context.Context, k qualityKey) (choice *exitChoice, leader bool, err error) {
	c.mu.Lock()
	if old := c.entries[k]; old != nil && (old.until.IsZero() || time.Now().Before(old.until)) {
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-old.ready:
			return old, false, old.err
		}
	}
	if c.entries == nil {
		c.entries = make(map[qualityKey]*exitChoice)
	}
	if len(c.entries) >= exitLimit {
		for key, v := range c.entries {
			if !v.until.IsZero() {
				delete(c.entries, key)
				break
			}
		}
	}
	choice = &exitChoice{ready: make(chan struct{})}
	if len(c.entries) < exitLimit {
		c.entries[k] = choice
	}
	c.mu.Unlock()
	return choice, true, nil
}

func (c *exitCache) publish(k qualityKey, v *exitChoice, name string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v.name, v.err = name, err
	v.until = time.Now().Add(exitLifetime)
	if (err != nil || name == "") && c.entries[k] == v {
		delete(c.entries, k)
	}
	close(v.ready)
}
func (c *exitCache) forget(k qualityKey, v *exitChoice) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries[k] == v {
		delete(c.entries, k)
	}
}
func (c *exitCache) clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	clear(c.entries)
	clear(c.fallbacks)
	c.mu.Unlock()
}
