package main

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTeamIsolation(t *testing.T) {
	file = filepath.Join(t.TempDir(), "s.json")
	m := routes("admin", map[string]string{"node": "node-token-for-tests-1234567890"})
	items["a"] = &Workload{ID: "a", Team: "red"}
	users["bo"] = User{Team: "blue", Hash: hash("bo-token")}
	do := func(method, path, token string) (int, string) {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Team", "red") // spoof attempt
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	if c, b := do("GET", "/v1/workloads", "bo-token"); c != 200 || b != "[]" {
		t.Fatal("list leaked", c, b)
	}
	for _, p := range [][2]string{{"GET", "/v1/workloads/a/logs"}, {"DELETE", "/v1/workloads/a"}} {
		if c, _ := do(p[0], p[1], "bo-token"); c != 404 {
			t.Fatal("cross-team access", p, c)
		}
	}
	if c, _ := do("GET", "/v1/users", "bo-token"); c != 401 {
		t.Fatal("member reached admin route", c)
	}
	delete(users, "bo")
	if c, _ := do("GET", "/v1/workloads", "bo-token"); c != 401 {
		t.Fatal("revoked token works", c)
	}
}

func TestQuota(t *testing.T) {
	t.Setenv("TEAM_QUOTA", "1")
	items = map[string]*Workload{"a": {Team: "red"}}
	if !overQuota("red") || overQuota("blue") || overQuota("") {
		t.Fatal("quota wrong")
	}
}

func TestVolumeStaysOnItsNode(t *testing.T) {
	file = filepath.Join(t.TempDir(), "s.json")
	items = map[string]*Workload{"a": {Team: "red", Volume: "d:/data"}}
	pins = map[string]string{"red/d": "offline-node"}
	nodes = map[string]time.Time{"other": time.Now()}
	schedule()
	if items["a"].Node != "offline-node" {
		t.Fatal("volume workload moved", items["a"].Node)
	}
}

func TestEnvHidden(t *testing.T) {
	x := &Workload{Env: map[string]string{"PASSWORD": "secret"}}
	if public(x).Env["PASSWORD"] != "***" || x.Env["PASSWORD"] != "secret" {
		t.Fatal("env not redacted safely")
	}
}
