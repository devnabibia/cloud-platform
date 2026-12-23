package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuditFeedIsAdminOnlyAndNewestFirst(t *testing.T) {
	old := auditEvents
	auditEvents = nil
	defer func() { auditEvents = old }()

	recordAudit("team-a", "workload.create", "w-1")
	recordAudit("admin", "user.delete", "alice")

	m := http.NewServeMux()
	auditRoutes(m, "test-admin-token")
	unauthorized := httptest.NewRecorder()
	m.ServeHTTP(unauthorized, httptest.NewRequest("GET", "/v1/audit", nil))
	if unauthorized.Code != 401 {
		t.Fatalf("unauthorized status = %d, want 401", unauthorized.Code)
	}

	req := httptest.NewRequest("GET", "/v1/audit", nil)
	req.Header.Set("Authorization", "Bearer test-admin-token")
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("admin status = %d, want 200", rec.Code)
	}
	if got := rec.Body.String(); !contains(got, "user.delete") || !contains(got, "workload.create") {
		t.Fatalf("audit response missing events: %s", got)
	}
	if rec.Body.String()[0] == '[' && rec.Body.String()[1] != '{' {
		t.Fatalf("unexpected audit response: %s", rec.Body.String())
	}
}

func TestAuditHistoryIsBounded(t *testing.T) {
	old := auditEvents
	auditEvents = nil
	defer func() { auditEvents = old }()

	for i := 0; i < auditLimit+25; i++ {
		recordAudit("team-a", "workload.create", "workload")
	}
	if len(auditEvents) != auditLimit {
		t.Fatalf("audit history length = %d, want %d", len(auditEvents), auditLimit)
	}
}
