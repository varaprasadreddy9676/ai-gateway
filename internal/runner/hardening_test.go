package runner

import (
	"strings"
	"testing"
)

func TestTaskOutputTruncated(t *testing.T) {
	stdout := &tailBuffer{limit: 8}
	_, _ = stdout.Write([]byte("0123456789abcdef"))
	if !stdout.truncated {
		t.Fatal("stdout truncation was not recorded")
	}
	if got := string(stdout.Bytes()); got != "89abcdef" {
		t.Fatalf("stdout tail=%q", got)
	}
	stderr := &tailBuffer{limit: 4}
	_, _ = stderr.Write([]byte("abcdef"))
	if got := stderr.String(); !strings.Contains(got, "truncated") || !strings.HasSuffix(got, "cdef") {
		t.Fatalf("stderr capture=%q", got)
	}
}
