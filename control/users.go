package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
)

type User struct {
	Team string `json:"team"`
	Hash string `json:"hash,omitempty"`
}

var (
	users  = map[string]User{} // guarded by mu
	nameRe = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
)

func usersFile() string { return file + ".users" }

func loadUsers() error {
	if stateDB != nil {
		return nil
	}
	b, err := os.ReadFile(usersFile())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &users)
}

func saveUsers() error { return persistState() }

func hash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// member accepts the admin token or a user token and sets X-Team ("" = admin).
// The header is always overwritten, so clients cannot choose their team.
func member(admin string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("Authorization")
		team, ok := "", subtle.ConstantTimeCompare([]byte(got), []byte("Bearer "+admin)) == 1
		if !ok && len(got) > 7 && got[:7] == "Bearer " {
			sum := hash(got[7:])
			mu.Lock()
			for _, u := range users {
				if subtle.ConstantTimeCompare([]byte(u.Hash), []byte(sum)) == 1 {
					team, ok = u.Team, true
				}
			}
			mu.Unlock()
		}
		if !ok {
			reply(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		r.Header.Set("X-Team", team)
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		h(w, r)
	}
}

func visible(r *http.Request, x *Workload) bool {
	t := r.Header.Get("X-Team")
	return t == "" || t == x.Team
}

func userRoutes(m *http.ServeMux, admin string) {
	m.HandleFunc("GET /v1/users", auth(admin, func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		out := map[string]string{}
		for n, u := range users {
			out[n] = u.Team
		}
		reply(w, 200, out)
	}))
	m.HandleFunc("POST /v1/users", auth(admin, func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name, Team string }
		if json.NewDecoder(r.Body).Decode(&in) != nil || !nameRe.MatchString(in.Name) || !nameRe.MatchString(in.Team) {
			reply(w, 400, map[string]string{"error": "name and team: a-z, 0-9, hyphen"})
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if _, ok := users[in.Name]; ok {
			reply(w, 409, map[string]string{"error": "user exists"})
			return
		}
		b := make([]byte, 24)
		rand.Read(b)
		token := hex.EncodeToString(b)
		users[in.Name] = User{Team: in.Team, Hash: hash(token)}
		if err := saveUsers(); err != nil {
			delete(users, in.Name)
			reply(w, 500, map[string]string{"error": "could not save"})
			return
		}
		recordAudit("admin", "user.create", in.Name)
		if err := saveUsers(); err != nil { /* state change is already durable; next save will include the event */ }
		reply(w, 201, map[string]string{"name": in.Name, "team": in.Team, "token": token})
	}))
	m.HandleFunc("DELETE /v1/users/{name}", auth(admin, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		name := r.PathValue("name")
		old, ok := users[name]
		if !ok {
			reply(w, 404, map[string]string{"error": "not found"})
			return
		}
		delete(users, name)
		if err := saveUsers(); err != nil {
			users[name] = old
			reply(w, 500, map[string]string{"error": "could not save"})
			return
		}
		recordAudit("admin", "user.delete", name)
		if err := saveUsers(); err != nil { /* state change is already durable; next save will include the event */ }
		reply(w, 200, map[string]string{"removed": name})
	}))
}
