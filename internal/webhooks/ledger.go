package webhooks

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/varaprasadreddy9676/ai-gateway/internal/secrets"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

const (
	StatusPending    = "pending"
	StatusDelivering = "delivering"
	StatusRetry      = "retry"
	StatusDelivered  = "delivered"
	StatusDead       = "dead"
)

// DeliveryArgs enqueues a direct retry for an existing webhook_deliveries row.
type DeliveryArgs struct {
	DeliveryID int64 `json:"delivery_id"`
}

func (DeliveryArgs) Kind() string { return "deliver_webhook_delivery" }

// Delivery represents one ledger row for webhook delivery inspection.
type Delivery struct {
	ID              int64           `json:"id"`
	ApplicationID   string          `json:"application_id"`
	Event           string          `json:"event"`
	TaskID          *string         `json:"task_id,omitempty"`
	Payload         json.RawMessage `json:"payload"`
	Status          string          `json:"status"`
	Attempts        int             `json:"attempts"`
	NextAttemptAt   *time.Time      `json:"next_attempt_at,omitempty"`
	LastStatusCode  *int            `json:"last_status_code,omitempty"`
	LastError       string          `json:"last_error"`
	ResponseSnippet string          `json:"response_snippet,omitempty"`
	RequestHeaders  json.RawMessage `json:"request_headers,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	DeliveredAt     *time.Time      `json:"delivered_at,omitempty"`
}

// DeliveryFilter configures cursor-paginated delivery queries.
type DeliveryFilter struct {
	ApplicationID string
	Status        string
	Event         string
	Limit         int
	Cursor        int64
}

// DeliveryListResult is returned by ListDeliveries.
type DeliveryListResult struct {
	Items      []Delivery `json:"items"`
	NextCursor *string    `json:"next_cursor"`
}

// HealthSummary reports delivery counts and key rotation metadata for an application.
type HealthSummary struct {
	Configured      bool       `json:"configured"`
	URL             string     `json:"url,omitempty"`
	KeyID           string     `json:"key_id,omitempty"`
	PrevKeyID       string     `json:"prev_key_id,omitempty"`
	SecretExpiresAt *time.Time `json:"secret_expires_at,omitempty"`
	Total           int64      `json:"total"`
	Delivered       int64      `json:"delivered"`
	Retry           int64      `json:"retry"`
	Pending         int64      `json:"pending"`
	Dead            int64      `json:"dead"`
	LastSuccessAt   *time.Time `json:"last_success_at,omitempty"`
	LastFailureAt   *time.Time `json:"last_failure_at,omitempty"`
}

// RotationResult returns a newly generated signing secret once alongside overlap metadata.
type RotationResult struct {
	KeyID            string    `json:"key_id"`
	Secret           string    `json:"secret"`
	PrevKeyID        string    `json:"prev_key_id,omitempty"`
	OverlapExpiresAt time.Time `json:"overlap_expires_at"`
}

// RetryMax returns GW_WEBHOOK_RETRY_MAX (default 8).
func RetryMax() int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("GW_WEBHOOK_RETRY_MAX")))
	if err != nil || n < 1 || n > 50 {
		return 8
	}
	return n
}

// DeliveryTimeout returns GW_WEBHOOK_TIMEOUT_MS (default 10s).
func DeliveryTimeout() time.Duration {
	ms, err := strconv.Atoi(strings.TrimSpace(os.Getenv("GW_WEBHOOK_TIMEOUT_MS")))
	if err != nil || ms < 100 || ms > 120000 {
		return 10 * time.Second
	}
	return time.Duration(ms) * time.Millisecond
}

// SecretOverlap returns GW_WEBHOOK_SECRET_OVERLAP_HOURS (default 24h).
func SecretOverlap() time.Duration {
	h, err := strconv.Atoi(strings.TrimSpace(os.Getenv("GW_WEBHOOK_SECRET_OVERLAP_HOURS")))
	if err != nil || h < 0 || h > 720 {
		return 24 * time.Hour
	}
	return time.Duration(h) * time.Hour
}

// RetentionDays returns GW_WEBHOOK_RETENTION_DAYS (default 30; 0 disables pruning).
func RetentionDays() int {
	raw := strings.TrimSpace(os.Getenv("GW_WEBHOOK_RETENTION_DAYS"))
	if raw == "" {
		return 30
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 30
	}
	return n
}

// RetryBackoff computes bounded exponential backoff across attempts.
func RetryBackoff(attempt int) time.Duration {
	schedule := []time.Duration{
		time.Second,
		5 * time.Second,
		30 * time.Second,
		2 * time.Minute,
		10 * time.Minute,
		30 * time.Minute,
		time.Hour,
	}
	if attempt <= 1 {
		return schedule[0]
	}
	idx := attempt - 1
	if idx >= len(schedule) {
		idx = len(schedule) - 1
	}
	return schedule[idx]
}

// CleanupDeliveries deletes old completed/dead webhook_deliveries older than days.
func CleanupDeliveries(ctx context.Context, db *pgxpool.Pool, days int) (int64, error) {
	if db == nil || days <= 0 {
		return 0, nil
	}
	tag, err := db.Exec(ctx, `DELETE FROM webhook_deliveries WHERE created_at < now() - make_interval(days => $1) AND status IN ('delivered','dead')`, days)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// EnsureDelivery inserts an idempotent ledger row if not yet present, returning delivery ID and status.
func EnsureDelivery(ctx context.Context, db *pgxpool.Pool, appID, event, taskID string, body []byte) (int64, string, error) {
	if db == nil {
		return 0, "", errors.New("db required")
	}
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	var taskPtr *string
	if strings.TrimSpace(taskID) != "" {
		t := strings.TrimSpace(taskID)
		taskPtr = &t
	}
	var id int64
	var status string
	err := db.QueryRow(ctx, `
		INSERT INTO webhook_deliveries (application_id, event, task_id, payload, payload_hash, status)
		VALUES ($1, $2, $3, $4, $5, 'pending')
		ON CONFLICT (application_id, event, COALESCE(task_id, ''), payload_hash) DO NOTHING
		RETURNING id, status`,
		appID, event, taskPtr, body, hash,
	).Scan(&id, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		err = db.QueryRow(ctx, `
			SELECT id, status FROM webhook_deliveries
			WHERE application_id=$1 AND event=$2 AND COALESCE(task_id,'')=COALESCE($3,'') AND payload_hash=$4`,
			appID, event, taskPtr, hash,
		).Scan(&id, &status)
	}
	return id, status, err
}

// ListDeliveries lists cursor-paginated webhook delivery rows for an app.
func ListDeliveries(ctx context.Context, db *pgxpool.Pool, f DeliveryFilter) (DeliveryListResult, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	where := []string{"application_id = $1"}
	args := []any{f.ApplicationID}
	add := func(cond string, val any) {
		args = append(args, val)
		where = append(where, cond+"$"+strconv.Itoa(len(args)))
	}
	if f.Cursor > 0 {
		add("id < ", f.Cursor)
	}
	if f.Status != "" {
		add("status = ", f.Status)
	}
	if f.Event != "" {
		add("event = ", f.Event)
	}
	args = append(args, limit+1)
	q := `SELECT id, application_id, event, task_id, payload, status, attempts, next_attempt_at, last_status_code, last_error, response_snippet, request_headers, created_at, delivered_at
		FROM webhook_deliveries
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY id DESC LIMIT $` + strconv.Itoa(len(args))
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return DeliveryListResult{}, err
	}
	defer rows.Close()
	items := make([]Delivery, 0, limit)
	for rows.Next() {
		var d Delivery
		if err := rows.Scan(&d.ID, &d.ApplicationID, &d.Event, &d.TaskID, &d.Payload, &d.Status, &d.Attempts, &d.NextAttemptAt, &d.LastStatusCode, &d.LastError, &d.ResponseSnippet, &d.RequestHeaders, &d.CreatedAt, &d.DeliveredAt); err != nil {
			return DeliveryListResult{}, err
		}
		items = append(items, d)
	}
	if err := rows.Err(); err != nil {
		return DeliveryListResult{}, err
	}
	var nextCursor *string
	if len(items) > limit {
		items = items[:limit]
		last := strconv.FormatInt(items[len(items)-1].ID, 10)
		nextCursor = &last
	}
	return DeliveryListResult{Items: items, NextCursor: nextCursor}, nil
}

// GetDelivery fetches one delivery row scoped to appID.
func GetDelivery(ctx context.Context, db *pgxpool.Pool, appID string, id int64) (Delivery, error) {
	var d Delivery
	err := db.QueryRow(ctx, `
		SELECT id, application_id, event, task_id, payload, status, attempts, next_attempt_at, last_status_code, last_error, response_snippet, request_headers, created_at, delivered_at
		FROM webhook_deliveries
		WHERE application_id=$1 AND id=$2`, appID, id).
		Scan(&d.ID, &d.ApplicationID, &d.Event, &d.TaskID, &d.Payload, &d.Status, &d.Attempts, &d.NextAttemptAt, &d.LastStatusCode, &d.LastError, &d.ResponseSnippet, &d.RequestHeaders, &d.CreatedAt, &d.DeliveredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, store.ErrNotFound
	}
	return d, err
}

// AppWebhookHealth computes summary health counters for an application's webhook endpoint.
func AppWebhookHealth(ctx context.Context, db *pgxpool.Pool, appID string) (HealthSummary, error) {
	var h HealthSummary
	var rawURL string
	var hasSecret bool
	err := db.QueryRow(ctx, `
		SELECT COALESCE(webhook_url,''), webhook_secret_enc IS NOT NULL, webhook_key_id, webhook_prev_key_id, webhook_secret_expires_at
		FROM applications WHERE id=$1`, appID).
		Scan(&rawURL, &hasSecret, &h.KeyID, &h.PrevKeyID, &h.SecretExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return HealthSummary{}, store.ErrNotFound
	}
	if err != nil {
		return HealthSummary{}, err
	}
	h.Configured = rawURL != "" && hasSecret
	h.URL = rawURL
	err = db.QueryRow(ctx, `
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE status = 'delivered'),
			COUNT(*) FILTER (WHERE status = 'retry'),
			COUNT(*) FILTER (WHERE status IN ('pending','delivering')),
			COUNT(*) FILTER (WHERE status = 'dead'),
			MAX(delivered_at),
			MAX(created_at) FILTER (WHERE status IN ('retry','dead'))
		FROM webhook_deliveries WHERE application_id=$1`, appID).
		Scan(&h.Total, &h.Delivered, &h.Retry, &h.Pending, &h.Dead, &h.LastSuccessAt, &h.LastFailureAt)
	return h, err
}

// RotateSecret generates a new webhook signing secret inside the active transaction and moves
// the prior secret into prev_secret with an overlap expiry window.
func RotateSecret(ctx context.Context, s *store.Store, key []byte, appID string, overlap time.Duration) (RotationResult, error) {
	var curURL, curKeyID string
	var curEnc []byte
	err := s.Conn(ctx).QueryRow(ctx, `
		SELECT COALESCE(webhook_url,''), webhook_secret_enc, webhook_key_id
		FROM applications WHERE id=$1 FOR UPDATE`, appID).
		Scan(&curURL, &curEnc, &curKeyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return RotationResult{}, store.ErrNotFound
	}
	if err != nil {
		return RotationResult{}, err
	}
	if curURL == "" || len(curEnc) == 0 {
		return RotationResult{}, errNoWebhook
	}

	rawBytes := make([]byte, 24)
	if _, err := rand.Read(rawBytes); err != nil {
		return RotationResult{}, err
	}
	newSecret := "whsec_" + hex.EncodeToString(rawBytes)
	newEnc, err := secrets.Encrypt(key, appID, []byte(newSecret))
	if err != nil {
		return RotationResult{}, err
	}
	newKeyID := nextKeyID(curKeyID)
	expiresAt := time.Now().UTC().Add(overlap)

	_, err = s.Conn(ctx).Exec(ctx, `
		UPDATE applications
		SET webhook_secret_enc=$2,
		    webhook_key_id=$3,
		    webhook_prev_secret_enc=$4,
		    webhook_prev_key_id=$5,
		    webhook_secret_expires_at=$6
		WHERE id=$1`, appID, newEnc, newKeyID, curEnc, curKeyID, expiresAt)
	if err != nil {
		return RotationResult{}, err
	}
	return RotationResult{
		KeyID:            newKeyID,
		Secret:           newSecret,
		PrevKeyID:        curKeyID,
		OverlapExpiresAt: expiresAt,
	}, nil
}

func nextKeyID(cur string) string {
	if strings.HasPrefix(cur, "k") {
		if n, err := strconv.Atoi(strings.TrimPrefix(cur, "k")); err == nil && n >= 1 {
			return fmt.Sprintf("k%d", n+1)
		}
	}
	return "k2"
}

var secretPattern = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/-]+=*|\b(gwk_|sk-|whsec_)[A-Za-z0-9_-]{6,}`)

func redactError(msg string) string {
	clean := secretPattern.ReplaceAllString(msg, "[redacted]")
	if len(clean) > 400 {
		clean = clean[:400]
	}
	return clean
}
