package main

import (
	"embed"
	"encoding/json"
	"net/http"
)

//go:embed ui/index.html ui/app.js
var ui embed.FS

var logs = map[string]string{} // guarded by mu; not persisted

func uiRoutes(m *http.ServeMux, api string, nodeTokens map[string]string) {
	static := func(name, kind string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			b, _ := ui.ReadFile(name)
			w.Header().Set("Content-Type", kind)
			w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'none'")
			w.Write(b)
		}
	}
	m.HandleFunc("GET /{$}", static("ui/index.html", "text/html; charset=utf-8"))
	m.HandleFunc("GET /app.js", static("ui/app.js", "text/javascript"))
	m.HandleFunc("GET /v1/workloads/{id}/logs", member(api, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id := r.PathValue("id")
		if x, ok := items[id]; !ok || !visible(r, x) {
			reply(w, 404, map[string]string{"error": "not found"})
			return
		}
		reply(w, 200, map[string]string{"logs": logs[id]})
	}))
	m.HandleFunc("POST /agent/{node}/logs", nodeAuth(nodeTokens, func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		if json.NewDecoder(r.Body).Decode(&in) != nil || len(in) > 1000 {
			reply(w, 400, map[string]string{"error": "invalid log payload"})
			return
		}
		for _, value := range in {
			if len(value) > 65536 {
				reply(w, 413, map[string]string{"error": "log entry exceeds 64 KiB"})
				return
			}
		}
		mu.Lock()
		defer mu.Unlock()
		for id, text := range in {
			if x, ok := items[id]; ok && x.Node == r.PathValue("node") {
				logs[id] = text
			}
		}
		reply(w, 200, map[string]string{})
	}))
}
