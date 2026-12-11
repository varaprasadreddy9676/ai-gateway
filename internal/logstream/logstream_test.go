package logstream

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"
)

func TestHandlerCapturesWarningsWithAttrs(t *testing.T) {
	t.Setenv("GW_LOG_STREAM_LEVEL", "warn")
	sink := NewSink("gateway")
	logger := slog.New(sink.Handler(slog.NewTextHandler(io.Discard, nil))).With("component", "api")
	logger.Info("ignored", "status", 200)
	if len(sink.queue) != 0 {
		t.Fatal("info record was captured at warn level")
	}
	logger.WithGroup("http").Warn("slow request", "status", 500)
	entry := <-sink.queue
	if entry.Service != "gateway" || entry.Level != "warn" || entry.Message != "slow request" {
		t.Fatalf("entry = %+v", entry)
	}
	if entry.Attrs["component"] != "api" || entry.Attrs["http.status"] != int64(500) {
		t.Fatalf("attrs = %v", entry.Attrs)
	}
}

func TestHandlerDoesNotBlockWhenQueueIsFull(t *testing.T) {
	t.Setenv("GW_LOG_STREAM_LEVEL", "debug")
	sink := NewSink("worker")
	handler := sink.Handler(slog.NewTextHandler(io.Discard, nil))
	for i := 0; i < queueSize+10; i++ {
		_ = handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelError, "full", 0))
	}
	if sink.Dropped() == 0 {
		t.Fatal("expected dropped records after filling the queue")
	}
}

func TestStreamLevel(t *testing.T) {
	for raw, want := range map[string]slog.Level{"": slog.LevelWarn, "info": slog.LevelInfo, "DEBUG": slog.LevelDebug, "error": slog.LevelError, "bogus": slog.LevelWarn} {
		t.Setenv("GW_LOG_STREAM_LEVEL", raw)
		if got := streamLevel(); got != want {
			t.Fatalf("streamLevel(%q) = %v", raw, got)
		}
	}
}
