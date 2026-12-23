package main

import (
	"fmt"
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

func TestRegisterNodeHeartbeatEnforcesCapacityAndAllowsRefresh(t *testing.T) {
	now := time.Now()
	heartbeats := make(map[string]time.Time, maxNodes)
	for i := 0; i < maxNodes; i++ {
		heartbeats[fmt.Sprintf("node-%d", i)] = now
	}
	if registerNodeHeartbeat(heartbeats, "new-node", now) {
		t.Fatal("new node should be rejected at capacity")
	}
	if !registerNodeHeartbeat(heartbeats, "node-0", now.Add(time.Second)) {
		t.Fatal("existing node heartbeat refresh should be allowed")
	}
	if !registerNodeHeartbeat(heartbeats, "replacement", now.Add(ttl)) {
		t.Fatal("expired heartbeats should be pruned before capacity check")
	}
}
