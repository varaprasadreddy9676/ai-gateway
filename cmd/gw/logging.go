package main

import (
	"io"
	"log"
	"log/slog"
	"os"
	"strings"
)

// setupLogging installs the process logger: JSON in production, text elsewhere, and the
// standard library logger bridged into it so older call sites stay structured.
func setupLogging(w io.Writer) {
	options := &slog.HandlerOptions{Level: logLevel()}
	var handler slog.Handler
	if logFormat() == "json" {
		handler = slog.NewJSONHandler(w, options)
	} else {
		handler = slog.NewTextHandler(w, options)
	}
	slog.SetDefault(slog.New(handler))
	log.SetOutput(logBridge{})
	log.SetFlags(0)
	log.SetPrefix("")
}

// logFormat is GW_LOG_FORMAT when set, else JSON for production and text otherwise.
func logFormat() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GW_LOG_FORMAT"))) {
	case "json":
		return "json"
	case "text":
		return "text"
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GW_ENV"))) {
	case "production", "prod":
		return "json"
	}
	return "text"
}

func logLevel() slog.Level {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GW_LOG_LEVEL"))) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}

// logBridge sends records written through the standard library logger to slog.
type logBridge struct{}

func (logBridge) Write(p []byte) (int, error) {
	if message := strings.TrimRight(string(p), "\n"); message != "" {
		slog.Info(message)
	}
	return len(p), nil
}
