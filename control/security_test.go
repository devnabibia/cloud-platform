package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAgentRejectsUnknownWorkloadStatus(t *testing.T) {
	m := routes("admin-token", map[string]string{"node-1": "node-token", "node-2": "other-node-token"})
	r := httptest.NewRequest("POST", "/agent/node-1/sync", strings.NewReader(`{"workload-1":"compromised"}`))
	r.Header.Set("Authorization", "Bearer node-token")
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatalf("expected invalid status to be rejected, got %d: %s", w.Code, w.Body.String())
	}
}

func TestNodeCredentialCannotImpersonateAnotherNode(t *testing.T) {
	m := routes("admin-token", map[string]string{"node-1": "node-token", "node-2": "other-node-token"})
	for _, endpoint := range []string{"/agent/node-2/sync", "/agent/node-2/logs"} {
		r := httptest.NewRequest("POST", endpoint, strings.NewReader("{}"))
		r.Header.Set("Authorization", "Bearer node-token")
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected node impersonation at %s to fail, got %d", endpoint, w.Code)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := securityHeaders(httpHandlerOK())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	for key, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options": "DENY",
		"Referrer-Policy": "no-referrer",
		"Cache-Control": "no-store",
	} {
		if got := w.Header().Get(key); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
}

func httpHandlerOK() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
}
