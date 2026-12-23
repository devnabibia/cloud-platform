package main

import (
	"testing"
	"time"
)

func TestPruneStaleNodesRemovesExpiredHeartbeats(t *testing.T) {
	now := time.Now()
	heartbeats := map[string]time.Time{
		"live": now.Add(-ttl + time.Second),
		"stale": now.Add(-ttl),
		"old": now.Add(-10 * ttl),
	}
	pruneStaleNodes(heartbeats, now)
	if _, ok := heartbeats["live"]; !ok {
		t.Fatal("live node heartbeat was removed")
	}
	if _, ok := heartbeats["stale"]; ok {
		t.Fatal("stale node heartbeat was retained")
	}
	if _, ok := heartbeats["old"]; ok {
		t.Fatal("old node heartbeat was retained")
	}
}

func TestNodeRegistryHasFiniteCapacity(t *testing.T) {
	if maxNodes <= 0 || maxNodes > 10000 {
		t.Fatalf("unexpected node capacity: %d", maxNodes)
	}
}
