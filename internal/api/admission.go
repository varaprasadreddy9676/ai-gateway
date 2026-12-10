package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/varaprasadreddy9676/ai-gateway/internal/admission"
)

// admissionFailure writes the 429 for a rejected submission and reports whether it handled the
// error. The Retry-After header matches the admission package's advice.
func admissionFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	var limited *admission.LimitError
	if !errors.As(err, &limited) {
		return false
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(limited.RetryAfter.Seconds())))
	fail(w, r, http.StatusTooManyRequests, "rate_limited", "too many tasks in flight for this application", map[string]any{
		"inflight": limited.Inflight,
		"limit":    limited.Limit,
	})
	return true
}
