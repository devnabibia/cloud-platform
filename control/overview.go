package main

import (
	"net/http"
	"time"
)

type Overview struct {
	Workloads int `json:"workloads"`
	Running   int `json:"running"`
	Pending   int `json:"pending"`
	Errors    int `json:"errors"`
	Nodes     int `json:"nodes"`
}

// overviewRoutes returns aggregate metrics without exposing another team's workloads.
func overviewRoutes(m *http.ServeMux, api string) {
	m.HandleFunc("GET /v1/overview", member(api, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		out := Overview{}
		for _, item := range items {
			if !visible(r, item) {
				continue
			}
			out.Workloads++
			switch item.Status {
			case "running":
				out.Running++
			case "pending", "created":
				out.Pending++
			case "error", "exited":
				out.Errors++
			}
		}
		// Node names are intentionally not exposed to team-scoped users.
		for _, seen := range nodes {
			if time.Since(seen) < ttl {
				out.Nodes++
			}
		}
		reply(w, 200, out)
	}))
}
