package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The console's index page and its client-side routes must be served directly, never redirected
// (http.FileServer redirects /index.html to ./, which made every console page loop).
func TestConsoleServesIndexWithoutRedirect(t *testing.T) {
	if _, err := assets.Open("dist/index.html"); err != nil {
		t.Skip("console not built (web/dist/index.html missing)")
	}
	h := Handler()
	for _, p := range []string{"/console/", "/console/accounts", "/console/applications/abc"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d, location %q", p, rec.Code, rec.Header().Get("Location"))
		}
	}
}
