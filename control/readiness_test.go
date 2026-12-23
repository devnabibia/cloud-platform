package main

import (
	"net/http/httptest"
	"testing"
)

func TestReadinessEndpointWhenUsingLocalState(t *testing.T) {
	oldDB := stateDB
	stateDB = nil
	defer func() { stateDB = oldDB }()

	m := routes("api-token-for-readiness-test", map[string]string{"node-1": "node-token-for-readiness-test"})
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequest("GET", "/readyz", nil))
	if rec.Code != 200 {
		t.Fatalf("readiness status = %d, want 200", rec.Code)
	}
	if !contains(rec.Body.String(), "ready") {
		t.Fatalf("unexpected readiness response: %s", rec.Body.String())
	}
}
