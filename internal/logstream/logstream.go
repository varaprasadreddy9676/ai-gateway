// Package logstream persists a bounded stream of structured application logs for the console.
// It must never block request handling: the queue drops records when full, and database errors
// are written to stderr only (writing them through slog would recurse).
package logstream

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/varaprasadreddy9676/ai-gateway/internal/telemetry"
)

const (
	queueSize      = 2048
	batchSize      = 100
	flushInterval  = 500 * time.Millisecond
	cleanupEvery   = 10 * time.Minute
	maxAttrsBytes  = 16 << 10
	defaultLogKeep = 24 * time.Hour
)

// Entry is one captured log record.
type Entry struct {
	At      time.Time
	Level   string
	Service string
	Message string
	Attrs   map[string]any
}

// Sink owns the bounded queue and the database writer.
type Sink struct {
	service  string
	minLevel slog.Level
	queue    chan Entry
	dropped  atomic.Uint64
}

func NewSink(service string) *Sink {
	return &Sink{service: service, minLevel: streamLevel(), queue: make(chan Entry, queueSize)}
}

// streamLevel is the minimum level persisted for the console. Request logs are INFO, so the
// default keeps only warnings and errors; set GW_LOG_STREAM_LEVEL=info for a short debugging run.
func streamLevel() slog.Level {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GW_LOG_STREAM_LEVEL"))) {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "error":
		return slog.LevelError
	default:
		return slog.LevelWarn
	}
}

// Attach wraps the current slog default with a persisted handler and starts the writer.
func Attach(ctx context.Context, db *pgxpool.Pool, service string) *Sink {
	sink := NewSink(service)
	slog.SetDefault(slog.New(sink.Handler(slog.Default().Handler())))
	go sink.Run(ctx, db)
	return sink
}

// Handler captures records while delegating rendering to base.
func (s *Sink) Handler(base slog.Handler) slog.Handler {
	return &handler{base: base, sink: s}
}

// Dropped reports how many records were discarded because the queue was full.
func (s *Sink) Dropped() uint64 { return s.dropped.Load() }

func (s *Sink) enqueue(entry Entry) {
	select {
	case s.queue <- entry:
	default:
		s.dropped.Add(1)
	}
}

type handler struct {
	base   slog.Handler
	sink   *Sink
	pre    map[string]any
	groups []string
}

func (h *handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.base.Enabled(ctx, level)
}

func (h *handler) Handle(ctx context.Context, record slog.Record) error {
	if record.Level >= h.sink.minLevel {
		h.sink.enqueue(entryFor(ctx, record, h.pre, h.groups, h.sink.service))
	}
	return h.base.Handle(ctx, record)
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := &handler{base: h.base.WithAttrs(attrs), sink: h.sink, groups: h.groups}
	next.pre = cloneAttrs(h.pre)
	for _, attr := range attrs {
		addAttr(next.pre, h.groups, attr)
	}
	return next
}

func (h *handler) WithGroup(name string) slog.Handler {
	next := &handler{base: h.base.WithGroup(name), sink: h.sink, pre: cloneAttrs(h.pre)}
	next.groups = append(append([]string{}, h.groups...), name)
	return next
}

func cloneAttrs(src map[string]any) map[string]any {
	if len(src) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(src))
	for key, value := range src {
		out[key] = value
	}
	return out
}

func entryFor(ctx context.Context, record slog.Record, pre map[string]any, groups []string, service string) Entry {
	at := record.Time
	if at.IsZero() {
		at = time.Now()
	}
	attrs := cloneAttrs(pre)
	if traceID, spanID := telemetry.TraceIDs(ctx); traceID != "" {
		attrs["trace_id"] = traceID
		attrs["span_id"] = spanID
	}
	record.Attrs(func(attr slog.Attr) bool {
		addAttr(attrs, groups, attr)
		return true
	})
	if len(attrs) == 0 {
		attrs = nil
	}
	return Entry{At: at, Level: strings.ToLower(record.Level.String()), Service: service, Message: record.Message, Attrs: attrs}
}

func addAttr(dst map[string]any, groups []string, attr slog.Attr) {
	attr.Value = attr.Value.Resolve()
	if attr.Equal(slog.Attr{}) {
		return
	}
	name := strings.Join(append(append([]string{}, groups...), attr.Key), ".")
	if attr.Value.Kind() == slog.KindGroup {
		for _, child := range attr.Value.Group() {
			addAttr(dst, append(groups, attr.Key), child)
		}
		return
	}
	dst[name] = attr.Value.Any()
}

// Run batches entries into PostgreSQL and prunes old rows. It stops on ctx cancellation after a
// final flush.
func (s *Sink) Run(ctx context.Context, db *pgxpool.Pool) {
	if db == nil {
		return
	}
	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()
	cleanup := time.NewTicker(cleanupEvery)
	defer cleanup.Stop()
	batch := make([]Entry, 0, batchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		s.write(ctx, db, batch)
		batch = batch[:0]
	}
	for {
		select {
		case <-ctx.Done():
			for {
				select {
				case entry := <-s.queue:
					batch = append(batch, entry)
					if len(batch) >= batchSize {
						flush()
					}
				default:
					flush()
					return
				}
			}
		case entry := <-s.queue:
			batch = append(batch, entry)
			if len(batch) >= batchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-cleanup.C:
			keep := logRetention()
			if keep <= 0 {
				continue
			}
			if _, err := db.Exec(ctx, `DELETE FROM log_events WHERE at < $1`, time.Now().Add(-keep)); err != nil {
				fmt.Fprintf(os.Stderr, "log retention cleanup: %v\n", err)
			}
		}
	}
}

func (s *Sink) write(ctx context.Context, db *pgxpool.Pool, entries []Entry) {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	batch := &pgx.Batch{}
	for _, entry := range entries {
		var attrs []byte
		if len(entry.Attrs) > 0 {
			encoded, err := json.Marshal(entry.Attrs)
			if err != nil || len(encoded) > maxAttrsBytes {
				attrs = []byte(`{"truncated":true}`)
			} else {
				attrs = encoded
			}
		}
		batch.Queue(`INSERT INTO log_events(at,level,service,message,attrs) VALUES($1,$2,$3,$4,$5)`,
			entry.At, entry.Level, entry.Service, entry.Message, attrs)
	}
	results := db.SendBatch(writeCtx, batch)
	for range entries {
		if _, err := results.Exec(); err != nil {
			fmt.Fprintf(os.Stderr, "log write: %v\n", err)
			break
		}
	}
	_ = results.Close()
}

func logRetention() time.Duration {
	raw := strings.TrimSpace(os.Getenv("GW_LOG_RETENTION"))
	if raw == "" {
		return defaultLogKeep
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return defaultLogKeep
	}
	return d
}
