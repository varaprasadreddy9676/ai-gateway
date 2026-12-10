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

// Worker delivers one terminal task event with bounded retries.
type Worker struct {
	river.WorkerDefaults[Args]
	DB     *pgxpool.Pool
	Key    []byte
	Client *http.Client
}

func (w *Worker) Work(ctx context.Context, job *river.Job[Args]) error {
	if w.DB == nil {
		return nil
	}
	target, secret, payload, err := w.load(ctx, job.Args.TaskID)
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
	return send(ctx, webhookClient(w.Client), target, secret, payload.Event, payload.TaskID, body)
}

// EventWorker delivers a non-task event (currently budget.alert).
type EventWorker struct {
	river.WorkerDefaults[EventArgs]
	DB     *pgxpool.Pool
	Key    []byte
	Client *http.Client
}

func (w *EventWorker) Work(ctx context.Context, job *river.Job[EventArgs]) error {
	if w.DB == nil {
		return nil
	}
	target, secret, err := webhookTarget(ctx, w.DB, w.Key, job.Args.ApplicationID)
	if errors.Is(err, errNoWebhook) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(job.Args.Payload) == 0 {
		return nil
	}
	return send(ctx, webhookClient(w.Client), target, secret, job.Args.Event, "", job.Args.Payload)
}

func webhookTarget(ctx context.Context, db *pgxpool.Pool, key []byte, appID string) (string, []byte, error) {
	var target string
	var secretEnc []byte
	err := db.QueryRow(ctx, `SELECT COALESCE(webhook_url,''), webhook_secret_enc FROM applications WHERE id=$1`, appID).Scan(&target, &secretEnc)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, errNoWebhook
	}
	if err != nil {
		return "", nil, err
	}
	if target == "" || len(secretEnc) == 0 {
		return "", nil, errNoWebhook
	}
	secret, err := secrets.Decrypt(key, appID, secretEnc)
	if err != nil {
		return "", nil, fmt.Errorf("webhook secret: %w", err)
	}
	return target, secret, nil
}

func send(ctx context.Context, client *http.Client, target string, secret []byte, event, taskID string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	timestamp := time.Now().Unix()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "ai-gateway-webhook/1")
	req.Header.Set("X-Gateway-Event", event)
	if taskID != "" {
		req.Header.Set("X-Gateway-Task-Id", taskID)
	}
	req.Header.Set("X-Gateway-Timestamp", strconv.FormatInt(timestamp, 10))
	req.Header.Set("X-Gateway-Signature", Sign(secret, timestamp, body))

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("webhook delivery: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return fmt.Errorf("webhook returned %d", resp.StatusCode)
	default:
		// A 3xx or 4xx will not improve on retry.
		return river.JobCancel(fmt.Errorf("webhook returned %d", resp.StatusCode))
	}
}

func webhookClient(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (w *Worker) load(ctx context.Context, taskID string) (string, []byte, Payload, error) {
	var payload Payload
	var target string
	var secretEnc, result, errData []byte
	err := w.DB.QueryRow(ctx, `SELECT t.application_id, t.profile, t.status, t.result, t.error, t.finished_at,
			COALESCE(a.webhook_url,''), a.webhook_secret_enc
		FROM tasks t JOIN applications a ON a.id = t.application_id
		WHERE t.id = $1`, taskID).
		Scan(&payload.ApplicationID, &payload.Profile, &payload.Status, &result, &errData, &payload.FinishedAt, &target, &secretEnc)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, payload, errNoWebhook
	}
	if err != nil {
		return "", nil, payload, err
	}
	if target == "" || len(secretEnc) == 0 {
		return "", nil, payload, errNoWebhook
	}
	secret, err := secrets.Decrypt(w.Key, payload.ApplicationID, secretEnc)
	if err != nil {
		return "", nil, payload, fmt.Errorf("webhook secret: %w", err)
	}
	payload.Event = eventName(payload.Status)
	payload.TaskID = taskID
	if len(result) > 0 {
		payload.Result = json.RawMessage(result)
	}
	if len(errData) > 0 {
		payload.Error = json.RawMessage(errData)
	}
	return target, secret, payload, nil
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
