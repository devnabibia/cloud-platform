package main

import (
	"crypto/rand"
	"crypto/subtle"
	"context"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"regexp"
	"sort"
	"os/signal"
	"syscall"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Workload struct {
	ID     string            `json:"id"`
	Image  string            `json:"image"`
	Port   int               `json:"port"`      // container port, 0 = none
	Host   int               `json:"host_port"` // published port, 0 = none
	Node   string            `json:"node"`
	Status string            `json:"status"`
	Volume string            `json:"volume"` // "name:/path", optional
	Env    map[string]string `json:"env,omitempty"`
	Team   string            `json:"team"`
}

var (
	mu      sync.Mutex
	items   = map[string]*Workload{}
	nodes   = map[string]time.Time{}
	started = time.Now()
	file    = env("STATE_FILE", "state.json")
	imageRe = regexp.MustCompile(`^[a-z0-9][a-zA-Z0-9._/:@-]{0,254}$`)
)

const (
	ttl = 30 * time.Second
	maxNodes = 1000
)

// pruneStaleNodes bounds heartbeat memory and removes nodes that have missed their TTL.
func pruneStaleNodes(heartbeats map[string]time.Time, now time.Time) {
	for name, seen := range heartbeats {
		if now.Sub(seen) >= ttl {
			delete(heartbeats, name)
		}
	}
}

func registerNodeHeartbeat(heartbeats map[string]time.Time, name string, now time.Time) bool {
	pruneStaleNodes(heartbeats, now)
	if _, exists := heartbeats[name]; !exists && len(heartbeats) >= maxNodes {
		return false
	}
	heartbeats[name] = now
	return true
}

var (
	envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	nodeNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$`)
)

func validEnv(vars map[string]string) bool {
	for k, v := range vars {
		if !envKeyRe.MatchString(k) || len(v) > 4096 || strings.ContainsAny(v, "\r\n\x00") {
			return false
		}
	}
	return len(vars) <= 50
}

// public copies a workload with its env values hidden, for anything but agents.
func public(x *Workload) Workload {
	c := *x
	if x.Env != nil {
		c.Env = map[string]string{}
		for k := range x.Env {
			c.Env[k] = "***"
		}
	}
	return c
}

var (
	volumeRe = regexp.MustCompile(`^[a-z0-9-]{1,32}:/[a-zA-Z0-9._-][a-zA-Z0-9._/-]{0,127}$`)
	// pins maps "team/volume" to the node that holds its data. Guarded by mu.
	pins = map[string]string{}
)

func volumeKey(team, volume string) string {
	name, _, _ := strings.Cut(volume, ":")
	return team + "/" + name
}

// overQuota reports whether a team is at its workload limit. Admin is exempt.
func overQuota(team string) bool {
	limit, err := strconv.Atoi(env("TEAM_QUOTA", "10"))
	if err != nil {
		limit = 10
	}
	n := 0
	for _, x := range items {
		if x.Team == team {
			n++
		}
	}
	return team != "" && n >= limit
}

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func save() error { return persistState() }

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func auth(token string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			reply(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		h(w, r)
	}
}

// schedule moves unassigned or orphaned workloads to the least loaded live node.
func schedule() {
	load := map[string]int{}
	for n, seen := range nodes {
		if time.Since(seen) < ttl {
			load[n] = 0
		}
	}
	for _, w := range items {
		if _, ok := load[w.Node]; ok {
			load[w.Node]++
		}
	}
	changed := false
	for _, w := range items {
		// Data lives on one node, so a volume workload never moves away from it.
		if w.Volume != "" {
			if pin := pins[volumeKey(w.Team, w.Volume)]; pin != "" {
				if w.Node != pin {
					w.Node, changed = pin, true
				}
				continue
			}
		}
		if _, ok := load[w.Node]; ok || (w.Node != "" && time.Since(started) < ttl) {
			continue
		}
		best := ""
		for n, c := range load {
			if best == "" || c < load[best] {
				best = n
			}
		}
		if best != w.Node {
			w.Node, w.Status, changed = best, "pending", true
		}
		if best != "" && w.Volume != "" {
			pins[volumeKey(w.Team, w.Volume)] = best
			changed = true
		}
		if best != "" {
			load[best]++
		}
	}
	if changed {
		if err := save(); err != nil {
			log.Print(err)
		}
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func nodeAuth(tokens map[string]string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := tokens[r.PathValue("node")]
		if !ok || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			reply(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		h(w, r)
	}
}

func routes(api string, nodeTokens map[string]string) *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	m.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if stateDB != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if err := stateDB.PingContext(ctx); err != nil {
				reply(w, 503, map[string]string{"status": "not_ready"})
				return
			}
		}
		reply(w, 200, map[string]string{"status": "ready"})
	})
	m.HandleFunc("GET /v1/workloads", member(api, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		out := []Workload{}
		for _, x := range items {
			if visible(r, x) {
				out = append(out, public(x))
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		reply(w, 200, out)
	}))
	m.HandleFunc("POST /v1/workloads", member(api, func(w http.ResponseWriter, r *http.Request) {
		var in Workload
		if json.NewDecoder(r.Body).Decode(&in) != nil || !imageRe.MatchString(in.Image) ||
			in.Port < 0 || in.Port > 65535 || in.Host < 0 || in.Host > 65535 || (in.Port == 0) != (in.Host == 0) || (in.Volume != "" && !volumeRe.MatchString(in.Volume)) || !validEnv(in.Env) {
			reply(w, 400, map[string]string{"error": "invalid image, ports, volume or env"})
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for _, x := range items {
			if in.Host != 0 && x.Host == in.Host {
				reply(w, 409, map[string]string{"error": "host port in use"})
				return
			}
		}
		for _, x := range items {
			if in.Volume != "" && x.Volume != "" && volumeKey(x.Team, x.Volume) == volumeKey(r.Header.Get("X-Team"), in.Volume) {
				reply(w, 409, map[string]string{"error": "volume in use"})
				return
			}
		}
		if overQuota(r.Header.Get("X-Team")) {
			reply(w, 403, map[string]string{"error": "team quota reached"})
			return
		}
		b := make([]byte, 6)
		rand.Read(b)
		x := &Workload{ID: hex.EncodeToString(b), Image: in.Image, Port: in.Port, Host: in.Host, Status: "pending", Volume: in.Volume, Env: in.Env, Team: r.Header.Get("X-Team")}
		items[x.ID] = x
		if err := save(); err != nil {
			delete(items, x.ID)
			reply(w, 500, map[string]string{"error": "could not save"})
			return
		}
		recordAudit(r.Header.Get("X-Team"), "workload.create", x.ID)
		if err := save(); err != nil { log.Print(err) }
		schedule()
		reply(w, 201, public(x))
	}))
	m.HandleFunc("DELETE /v1/workloads/{id}", member(api, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id := r.PathValue("id")
		old, ok := items[id]
		if !ok || !visible(r, old) {
			reply(w, 404, map[string]string{"error": "not found"})
			return
		}
		delete(items, id)
		if err := save(); err != nil {
			items[id] = old
			reply(w, 500, map[string]string{"error": "could not save"})
			return
		}
		delete(logs, id)
		recordAudit(r.Header.Get("X-Team"), "workload.delete", id)
		if err := save(); err != nil { log.Print(err) }
		reply(w, 200, public(old))
	}))
	// Agent sync: report statuses, receive desired workloads.
	m.HandleFunc("POST /agent/{node}/sync", nodeAuth(nodeTokens, func(w http.ResponseWriter, r *http.Request) {
		var status map[string]string
		name := r.PathValue("node")
		if !nodeNameRe.MatchString(name) || json.NewDecoder(r.Body).Decode(&status) != nil || len(status) > 1000 {
			reply(w, 400, map[string]string{"error": "invalid node or status payload"})
			return
		}
		for _, state := range status {
			if state != "running" && state != "pending" && state != "created" && state != "error" && state != "exited" {
				reply(w, 400, map[string]string{"error": "invalid workload status"})
				return
			}
		}
		mu.Lock()
		defer mu.Unlock()
		now := time.Now()
		if !registerNodeHeartbeat(nodes, name, now) {
			reply(w, 503, map[string]string{"error": "node capacity reached"})
			return
		}
		schedule()
		out := []Workload{}
		statusChanged := false
		for _, x := range items {
			if x.Node == name {
				if s, ok := status[x.ID]; ok && x.Status != s {
					x.Status = s
					statusChanged = true
				}
				out = append(out, *x)
			}
		}
		if statusChanged {
			if err := save(); err != nil {
				log.Printf("persist agent status: %v", err)
				reply(w, 500, map[string]string{"error": "could not persist agent status"})
				return
			}
		}
		reply(w, 200, out)
	}))
	uiRoutes(m, api, nodeTokens)
	overviewRoutes(m, api)
	userRoutes(m, api)
	auditRoutes(m, api)
	return m
}

func main() {
	api := os.Getenv("API_TOKEN")
	var nodeTokens map[string]string
	if err := json.Unmarshal([]byte(os.Getenv("NODE_TOKENS")), &nodeTokens); err != nil || len(nodeTokens) == 0 {
		log.Fatal("NODE_TOKENS must be a JSON object mapping each node name to its unique token")
	}
	if len(api) < 24 {
		log.Fatal("API_TOKEN must be at least 24 characters")
	}
	seenTokens := map[string]bool{api: true}
	for name, token := range nodeTokens {
		if !nodeNameRe.MatchString(name) || len(token) < 24 || seenTokens[token] {
			log.Fatalf("NODE_TOKENS contains an invalid node name, short token, or reused credential for %q", name)
		}
		seenTokens[token] = true
	}
	if err := initStorage(); err != nil {
		log.Fatal(err)
	}
	if stateDB != nil {
		defer stateDB.Close()
	} else {
		loadedCombinedState := false
		b, err := os.ReadFile(file)
		if err == nil {
			var state diskState
			if stateErr := json.Unmarshal(b, &state); stateErr == nil && state.Workloads != nil {
				items, pins, users, auditEvents = state.Workloads, state.Pins, state.Users, state.Audit
				loadedCombinedState = true
			} else if legacyErr := json.Unmarshal(b, &items); legacyErr != nil {
				log.Fatal(legacyErr)
			}
		} else if !os.IsNotExist(err) {
			log.Fatal(err)
		}
		// Import legacy split state files only for the older map-only format.
		if !loadedCombinedState {
			if p, err := os.ReadFile(file + ".pins"); err == nil {
				if err = json.Unmarshal(p, &pins); err != nil {
					log.Fatal(err)
				}
			} else if !os.IsNotExist(err) {
				log.Fatal(err)
			}
			if err := loadUsers(); err != nil {
				log.Fatal(err)
			}
		}
		if err := decryptWorkloadEnvs(items); err != nil {
			log.Fatal(err)
		}
	}
	s := &http.Server{
		Addr:              env("ADDR", ":8080"),
		Handler:           securityHeaders(routes(api, nodeTokens)),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	shutdownCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-shutdownCtx.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.Shutdown(ctx); err != nil {
			log.Printf("graceful shutdown: %v", err)
		}
	}()
	if err := s.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
