package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"os"
	"strings"
	"testing"
)

func restoreLogging(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
		log.SetFlags(log.LstdFlags)
		slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	})
}

func TestLogFormatSelection(t *testing.T) {
	cases := []struct {
		name, format, env, want string
	}{
		{"default", "", "", "text"},
		{"production defaults to json", "", "production", "json"},
		{"prod defaults to json", "", "prod", "json"},
		{"explicit json wins", "json", "development", "json"},
		{"explicit text wins over production", "text", "production", "text"},
		{"case and space are ignored", "  JSON ", "", "json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GW_LOG_FORMAT", tc.format)
			t.Setenv("GW_ENV", tc.env)
			if got := logFormat(); got != tc.want {
				t.Fatalf("logFormat() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSetupLoggingEmitsJSON(t *testing.T) {
	restoreLogging(t)
	t.Setenv("GW_LOG_FORMAT", "json")
	var buf bytes.Buffer
	setupLogging(&buf)
	slog.Info("served", "addr", ":8080")
	entry := decodeLogLine(t, buf.String())
	if entry["msg"] != "served" || entry["addr"] != ":8080" {
		t.Fatalf("entry = %v", entry)
	}
}

func TestSetupLoggingBridgesTheStandardLogger(t *testing.T) {
	restoreLogging(t)
	t.Setenv("GW_LOG_FORMAT", "json")
	var buf bytes.Buffer
	setupLogging(&buf)
	log.Print("legacy line")
	entry := decodeLogLine(t, buf.String())
	if entry["msg"] != "legacy line" {
		t.Fatalf("standard log line was not bridged: %v", entry)
	}
}

func TestSetupLoggingHonoursLevel(t *testing.T) {
	restoreLogging(t)
	t.Setenv("GW_LOG_FORMAT", "json")
	t.Setenv("GW_LOG_LEVEL", "error")
	var buf bytes.Buffer
	setupLogging(&buf)
	slog.Info("hidden")
	slog.Error("shown")
	line := strings.TrimSpace(buf.String())
	if !strings.Contains(line, "shown") || strings.Contains(line, "hidden") {
		t.Fatalf("log level not applied: %q", line)
	}
}

func decodeLogLine(t *testing.T, raw string) map[string]any {
	t.Helper()
	var entry map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &entry); err != nil {
		t.Fatalf("log output is not one JSON line: %v (%q)", err, raw)
	}
	return entry
}
