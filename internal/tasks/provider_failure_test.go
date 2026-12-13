package tasks

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
)

func TestTerminalQuotaFailure(t *testing.T) {
	cause := engines.NewFailure("codex", "You've hit your usage limit. Try again at 5:50 PM.")
	err := fmt.Errorf("%w (no eligible fallback)", cause)
	var got struct {
		Code      string `json:"error_code"`
		Retryable bool   `json:"retryable"`
		Message   string `json:"message"`
	}
	if json.Unmarshal(taskErrorJSON(err), &got) != nil || got.Code != "rate_limited" || !got.Retryable || !strings.Contains(got.Message, "5:50 PM") {
		t.Fatalf("lost provider cause: %+v", got)
	}
}
