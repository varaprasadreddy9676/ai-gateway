// Package webhooks delivers signed terminal-task events to an application's callback URL.
package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/varaprasadreddy9676/ai-gateway/internal/secrets"
)

// Queue is the River queue webhook deliveries run on.
const Queue = "webhooks"

var errNoWebhook = errors.New("no webhook configured")

// Args asks for one task's terminal event to be delivered.
type Args struct {
	TaskID string `json:"task_id"`
}

func (Args) Kind() string { return "deliver_webhook" }

// EventArgs delivers a non-task event, such as budget.alert.
type EventArgs struct {
	ApplicationID string          `json:"application_id"`
	Event         string          `json:"event"`
	Payload       json.RawMessage `json:"payload"`
}

func (EventArgs) Kind() string { return "deliver_webhook_event" }

// Payload is the JSON body posted to the callback.
type Payload struct {
	Event         string          `json:"event"`
	TaskID        string          `json:"task_id"`
	ApplicationID string          `json:"application_id"`
	Profile       string          `json:"profile"`
	Status        string          `json:"status"`
	Result        json.RawMessage `json:"result,omitempty"`
	Error         json.RawMessage `json:"error,omitempty"`
	FinishedAt    *time.Time      `json:"finished_at,omitempty"`
}

// Sign returns the HMAC-SHA256 signature over "<timestamp>.<body>".
func Sign(secret []byte, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifyHeader checks a signature header against primary or secondary secret values.
func VerifySignature(sigHeader string, secret []byte, timestamp int64, body []byte) bool {
	if len(secret) == 0 || sigHeader == "" {
		return false
	}
	want := Sign(secret, timestamp, body)
	return hmac.Equal([]byte(sigHeader), []byte(want))
}

// AllowPrivate reports whether http and private hosts are permitted (GW_WEBHOOK_ALLOW_PRIVATE).
// Off by default so an admin-supplied URL cannot quietly reach an internal service.
func AllowPrivate() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GW_WEBHOOK_ALLOW_PRIVATE"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// ValidateURL checks an administrator-supplied callback URL. Credentials in the URL and
// redirects are refused; only https and public hosts are allowed unless private targets are
// explicitly enabled.
func ValidateURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return errors.New("webhook URL must be an absolute URL")
	}
	if u.User != nil {
		return errors.New("webhook URL must not contain credentials")
	}
	if u.Scheme != "https" && !(AllowPrivate() && u.Scheme == "http") {
		return errors.New("webhook URL must use https")
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if isPrivateIP(ip) && !AllowPrivate() {
			return errors.New("webhook host must be public")
		}
		return nil
	}
	if strings.EqualFold(host, "localhost") {
		if !AllowPrivate() {
			return errors.New("webhook host must be public")
		}
		return nil
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return errors.New("webhook host could not be resolved")
	}
	if !AllowPrivate() {
		for _, ip := range ips {
			if isPrivateIP(ip) {
				return errors.New("webhook host must be public")
			}
		}
	}
	return nil
}

func isPrivateIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

// MetricsHook optionally reports delivery status metrics (e.g. Prometheus counter).
type MetricsHook func(event, status string)

// Worker delivers one terminal task event with bounded retries.
type Worker struct {
	river.WorkerDefaults[Args]
	DB      *pgxpool.Pool
	Key     []byte
	Client  *http.Client
	OnEvent MetricsHook
}

func (w *Worker) NextRetry(job *river.Job[Args]) time.Time {
	return time.Now().Add(RetryBackoff(job.Attempt))
}

func (w *Worker) Work(ctx context.Context, job *river.Job[Args]) error {
	if w.DB == nil {
		return nil
	}
	target, payload, err := w.load(ctx, job.Args.TaskID)
	if errors.Is(err, errNoWebhook) {
		return nil
	}
	if err != nil {
		return err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	deliveryID, status, err := EnsureDelivery(ctx, w.DB, payload.ApplicationID, payload.Event, payload.TaskID, body)
	if err != nil {
		return err
	}
	if status == StatusDelivered {
		return nil
	}
	return ExecuteDelivery(ctx, w.DB, w.Key, webhookClient(w.Client), deliveryID, target.keySet(), w.OnEvent)
}

// EventWorker delivers a non-task event (currently budget.alert).
type EventWorker struct {
	river.WorkerDefaults[EventArgs]
	DB      *pgxpool.Pool
	Key     []byte
	Client  *http.Client
	OnEvent MetricsHook
}

func (w *EventWorker) NextRetry(job *river.Job[EventArgs]) time.Time {
	return time.Now().Add(RetryBackoff(job.Attempt))
}

func (w *EventWorker) Work(ctx context.Context, job *river.Job[EventArgs]) error {
	if w.DB == nil || len(job.Args.Payload) == 0 {
		return nil
	}
	target, err := loadWebhookTarget(ctx, w.DB, w.Key, job.Args.ApplicationID)
	if errors.Is(err, errNoWebhook) {
		return nil
	}
	if err != nil {
		return err
	}
	deliveryID, status, err := EnsureDelivery(ctx, w.DB, job.Args.ApplicationID, job.Args.Event, "", job.Args.Payload)
	if err != nil {
		return err
	}
	if status == StatusDelivered {
		return nil
	}
	return ExecuteDelivery(ctx, w.DB, w.Key, webhookClient(w.Client), deliveryID, target, w.OnEvent)
}

// DeliveryWorker re-executes an existing delivery ledger entry (e.g., manual retry).
type DeliveryWorker struct {
	river.WorkerDefaults[DeliveryArgs]
	DB      *pgxpool.Pool
	Key     []byte
	Client  *http.Client
	OnEvent MetricsHook
}

func (w *DeliveryWorker) NextRetry(job *river.Job[DeliveryArgs]) time.Time {
	return time.Now().Add(RetryBackoff(job.Attempt))
}

func (w *DeliveryWorker) Work(ctx context.Context, job *river.Job[DeliveryArgs]) error {
	if w.DB == nil {
		return nil
	}
	return ExecuteDeliveryByID(ctx, w.DB, w.Key, webhookClient(w.Client), job.Args.DeliveryID, w.OnEvent)
}

type targetKeys struct {
	url       string
	keyID     string
	secret    []byte
	prevKeyID string
	prevSec   []byte
}

type loadedTaskWebhook struct {
	targetKeys
	payload Payload
}

func (l loadedTaskWebhook) keySet() targetKeys { return l.targetKeys }

func loadWebhookTarget(ctx context.Context, db *pgxpool.Pool, masterKey []byte, appID string) (targetKeys, error) {
	var t targetKeys
	var secretEnc, prevEnc []byte
	var exp *time.Time
	err := db.QueryRow(ctx, `
		SELECT COALESCE(webhook_url,''), webhook_secret_enc, webhook_key_id, webhook_prev_secret_enc, webhook_prev_key_id, webhook_secret_expires_at
		FROM applications WHERE id=$1`, appID).
		Scan(&t.url, &secretEnc, &t.keyID, &prevEnc, &t.prevKeyID, &exp)
	if errors.Is(err, pgx.ErrNoRows) {
		return targetKeys{}, errNoWebhook
	}
	if err != nil {
		return targetKeys{}, err
	}
	if t.url == "" || len(secretEnc) == 0 {
		return targetKeys{}, errNoWebhook
	}
	t.secret, err = secrets.Decrypt(masterKey, appID, secretEnc)
	if err != nil {
		return targetKeys{}, fmt.Errorf("webhook secret: %w", err)
	}
	if len(prevEnc) > 0 && exp != nil && time.Now().UTC().Before(*exp) {
		if prev, err := secrets.Decrypt(masterKey, appID, prevEnc); err == nil {
			t.prevSec = prev
		}
	}
	return t, nil
}

// ExecuteDeliveryByID loads the target config for a delivery row and delivers it.
func ExecuteDeliveryByID(ctx context.Context, db *pgxpool.Pool, masterKey []byte, client *http.Client, deliveryID int64, hook MetricsHook) error {
	var appID string
	err := db.QueryRow(ctx, `SELECT application_id FROM webhook_deliveries WHERE id=$1`, deliveryID).Scan(&appID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	target, err := loadWebhookTarget(ctx, db, masterKey, appID)
	if errors.Is(err, errNoWebhook) {
		_, _ = db.Exec(ctx, `UPDATE webhook_deliveries SET status='dead', last_error='webhook configuration removed' WHERE id=$1`, deliveryID)
		return nil
	}
	if err != nil {
		return err
	}
	return ExecuteDelivery(ctx, db, masterKey, webhookClient(client), deliveryID, target, hook)
}

// ExecuteDelivery performs one HTTP attempt for deliveryID, recording status, redacted headers,
// truncated response snippets, retries, and dead letters into webhook_deliveries.
func ExecuteDelivery(ctx context.Context, db *pgxpool.Pool, _ []byte, client *http.Client, deliveryID int64, target targetKeys, hook MetricsHook) error {
	var event string
	var taskID *string
	var body []byte
	var attempts int
	err := db.QueryRow(ctx, `
		UPDATE webhook_deliveries
		SET status = 'delivering', attempts = attempts + 1
		WHERE id = $1
		RETURNING event, task_id, payload, attempts`, deliveryID).
		Scan(&event, &taskID, &body, &attempts)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.url, bytes.NewReader(body))
	if err != nil {
		return markDeliveryFailure(ctx, db, deliveryID, event, attempts, nil, "", err, hook)
	}
	timestamp := time.Now().Unix()
	keyID := target.keyID
	if keyID == "" {
		keyID = "k1"
	}
	deliveryHeader := strconv.FormatInt(deliveryID, 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "ai-gateway-webhook/1")
	req.Header.Set("X-Gateway-Event", event)
	if taskID != nil && *taskID != "" {
		req.Header.Set("X-Gateway-Task-Id", *taskID)
	}
	req.Header.Set("X-Gateway-Delivery-Id", deliveryHeader)
	req.Header.Set("X-Gateway-Timestamp", strconv.FormatInt(timestamp, 10))
	req.Header.Set("X-Gateway-Key-Id", keyID)
	req.Header.Set("X-Gateway-Signature", Sign(target.secret, timestamp, body))
	if len(target.prevSec) > 0 {
		if target.prevKeyID != "" {
			req.Header.Set("X-Gateway-Prev-Key-Id", target.prevKeyID)
		}
		req.Header.Set("X-Gateway-Signature-Secondary", Sign(target.prevSec, timestamp, body))
	}

	redactedHeaders := map[string]string{
		"Content-Type":          "application/json",
		"X-Gateway-Event":       event,
		"X-Gateway-Delivery-Id": deliveryHeader,
		"X-Gateway-Timestamp":   strconv.FormatInt(timestamp, 10),
		"X-Gateway-Key-Id":      keyID,
		"X-Gateway-Signature":   "[redacted-hmac]",
	}
	if taskID != nil && *taskID != "" {
		redactedHeaders["X-Gateway-Task-Id"] = *taskID
	}
	hdrJSON, _ := json.Marshal(redactedHeaders)

	resp, err := client.Do(req)
	if err != nil {
		_, _ = db.Exec(ctx, `UPDATE webhook_deliveries SET request_headers=$2 WHERE id=$1`, deliveryID, hdrJSON)
		return markDeliveryFailure(ctx, db, deliveryID, event, attempts, nil, "", err, hook)
	}
	defer resp.Body.Close()
	snipBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	snippet := redactError(strings.TrimSpace(string(snipBytes)))

	statusCode := resp.StatusCode
	if statusCode >= 200 && statusCode < 300 {
		_, _ = db.Exec(ctx, `
			UPDATE webhook_deliveries
			SET status='delivered', delivered_at=now(), next_attempt_at=NULL, last_status_code=$2, last_error='', response_snippet=$3, request_headers=$4
			WHERE id=$1`, deliveryID, statusCode, snippet, hdrJSON)
		if hook != nil {
			hook(event, StatusDelivered)
		}
		return nil
	}

	_, _ = db.Exec(ctx, `UPDATE webhook_deliveries SET request_headers=$2 WHERE id=$1`, deliveryID, hdrJSON)
	retryable := statusCode == http.StatusRequestTimeout || statusCode == http.StatusTooManyRequests || statusCode >= 500
	statusErr := fmt.Errorf("webhook returned %d", statusCode)
	if !retryable {
		_, _ = db.Exec(ctx, `
			UPDATE webhook_deliveries
			SET status='dead', next_attempt_at=NULL, last_status_code=$2, last_error=$3, response_snippet=$4
			WHERE id=$1`, deliveryID, statusCode, statusErr.Error(), snippet)
		if hook != nil {
			hook(event, StatusDead)
		}
		return river.JobCancel(statusErr)
	}
	return markDeliveryFailure(ctx, db, deliveryID, event, attempts, &statusCode, snippet, statusErr, hook)
}

func markDeliveryFailure(ctx context.Context, db *pgxpool.Pool, deliveryID int64, event string, attempts int, code *int, snippet string, err error, hook MetricsHook) error {
	errMsg := redactError(err.Error())
	if attempts >= RetryMax() {
		_, _ = db.Exec(ctx, `
			UPDATE webhook_deliveries
			SET status='dead', next_attempt_at=NULL, last_status_code=$2, last_error=$3, response_snippet=$4
			WHERE id=$1`, deliveryID, code, errMsg, snippet)
		if hook != nil {
			hook(event, StatusDead)
		}
		return river.JobCancel(err)
	}
	nextAt := time.Now().UTC().Add(RetryBackoff(attempts))
	_, _ = db.Exec(ctx, `
		UPDATE webhook_deliveries
		SET status='retry', next_attempt_at=$2, last_status_code=$3, last_error=$4, response_snippet=$5
		WHERE id=$1`, deliveryID, nextAt, code, errMsg, snippet)
	if hook != nil {
		hook(event, StatusRetry)
	}
	return fmt.Errorf("webhook delivery: %w", err)
}

func webhookClient(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return &http.Client{
		Timeout: DeliveryTimeout(),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (w *Worker) load(ctx context.Context, taskID string) (loadedTaskWebhook, Payload, error) {
	var out loadedTaskWebhook
	var result, errData []byte
	err := w.DB.QueryRow(ctx, `SELECT t.application_id, t.profile, t.status, t.result, t.error, t.finished_at
		FROM tasks t WHERE t.id = $1`, taskID).
		Scan(&out.payload.ApplicationID, &out.payload.Profile, &out.payload.Status, &result, &errData, &out.payload.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, out.payload, errNoWebhook
	}
	if err != nil {
		return out, out.payload, err
	}
	target, err := loadWebhookTarget(ctx, w.DB, w.Key, out.payload.ApplicationID)
	if err != nil {
		return out, out.payload, err
	}
	out.targetKeys = target
	out.payload.Event = eventName(out.payload.Status)
	out.payload.TaskID = taskID
	if len(result) > 0 {
		out.payload.Result = json.RawMessage(result)
	}
	if len(errData) > 0 {
		out.payload.Error = json.RawMessage(errData)
	}
	return out, out.payload, nil
}

func eventName(status string) string {
	switch status {
	case "succeeded":
		return "task.succeeded"
	case "failed":
		return "task.failed"
	case "timed_out":
		return "task.timed_out"
	case "cancelled", "canceled":
		return "task.cancelled"
	default:
		return "task." + status
	}
}
