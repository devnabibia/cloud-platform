package main

import (
	"net/http"
	"sync"
	"time"
)

type AuditEvent struct {
	Time   time.Time `json:"time"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Target string    `json:"target"`
}

var auditMu sync.Mutex
var auditEvents []AuditEvent

const auditLimit = 500

// recordAudit stores metadata only; credentials and environment values are never recorded.
func recordAudit(actor, action, target string) {
	if actor == "" {
		actor = "admin"
	}
	auditMu.Lock()
	defer auditMu.Unlock()
	auditEvents = append(auditEvents, AuditEvent{
		Time: time.Now().UTC(), Actor: actor, Action: action, Target: target,
	})
	if len(auditEvents) > auditLimit {
		auditEvents = append([]AuditEvent(nil), auditEvents[len(auditEvents)-auditLimit:]...)
	}
}

func auditRoutes(m *http.ServeMux, admin string) {
	m.HandleFunc("GET /v1/audit", auth(admin, func(w http.ResponseWriter, r *http.Request) {
		auditMu.Lock()
		defer auditMu.Unlock()
		out := append([]AuditEvent(nil), auditEvents...)
		// Return newest events first.
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
		if len(out) > 100 {
			out = out[:100]
		}
		reply(w, 200, out)
	}))
}
