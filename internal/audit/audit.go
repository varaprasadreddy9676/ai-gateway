package audit

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

// ErrAuditFailed indicates an audit log insert failed inside a mutation transaction.
var ErrAuditFailed = errors.New("audit log write failed")

const (
	DefaultLimit = 50
	MaxLimit     = 200
	maxArrayLen  = 25
)

// Entry represents a persisted admin audit log row.
type Entry struct {
	ID           int64           `json:"id"`
	At           time.Time       `json:"at"`
	Actor        string          `json:"actor"`
	RequestID    string          `json:"request_id"`
	IP           string          `json:"ip"`
	UserAgent    string          `json:"user_agent"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resource_type"`
	ResourceID   string          `json:"resource_id"`
	AppID        string          `json:"app_id"`
	Status       string          `json:"status"`
	ErrorType    string          `json:"error_type"`
	AuthMethod   string          `json:"auth_method,omitempty"`
	Summary      string          `json:"summary"`
	Before       json.RawMessage `json:"before,omitempty"`
	After        json.RawMessage `json:"after,omitempty"`
}

// Filter configures GET /admin/v1/audit queries.
type Filter struct {
	Limit          int
	Cursor         int64
	Actor          string
	Action         string
	ResourceType   string
	ResourceID     string
	AppID          string
	AppIDs         []string
	Status         string
	From           string
	To             string
	IncludeSummary bool
}

// ListResult holds cursor-paginated audit rows.
type ListResult struct {
	Items      []Entry `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

type txHookKey struct{}

// WithBeforeWriteHook is intended for tests verifying transaction rollback when audit writes fail.
func WithBeforeWriteHook(ctx context.Context, fn func() error) context.Context {
	return context.WithValue(ctx, txHookKey{}, fn)
}

// WriteTx persists an audit entry on the active transaction bound to ctx (or pool if absent).
// Failures return ErrAuditFailed so callers abort the enclosing transaction with 500 audit_failed.
func WriteTx(ctx context.Context, s *store.Store, entry Entry) error {
	if s == nil || s.DB == nil {
		return ErrAuditFailed
	}
	if fn, ok := ctx.Value(txHookKey{}).(func() error); ok && fn != nil {
		if err := fn(); err != nil {
			return errors.Join(ErrAuditFailed, err)
		}
	}
	if strings.TrimSpace(entry.Actor) == "" {
		entry.Actor = "admin"
	}
	if strings.TrimSpace(entry.Status) == "" {
		entry.Status = "success"
	}
	beforeJSON := sanitizeJSON(entry.Before)
	afterJSON := sanitizeJSON(entry.After)
	_, err := s.Conn(ctx).Exec(ctx,
		`INSERT INTO admin_audit(actor,auth_method,request_id,ip,user_agent,action,resource_type,resource_id,app_id,status,error_type,summary,before,after)
		 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		entry.Actor, entry.AuthMethod, entry.RequestID, entry.IP, clipString(entry.UserAgent, 300),
		entry.Action, entry.ResourceType, entry.ResourceID, entry.AppID,
		entry.Status, entry.ErrorType, clipString(entry.Summary, 400),
		nullableJSON(beforeJSON), nullableJSON(afterJSON),
	)
	if err != nil {
		return errors.Join(ErrAuditFailed, err)
	}
	return nil
}

// Record writes a non-transactional audit entry (such as failed admin.auth).
func Record(ctx context.Context, s *store.Store, entry Entry) error {
	if s == nil || s.DB == nil {
		return nil
	}
	_, err := s.DB.Exec(ctx,
		`INSERT INTO admin_audit(actor,auth_method,request_id,ip,user_agent,action,resource_type,resource_id,app_id,status,error_type,summary,before,after)
		 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,NULL,NULL)`,
		fallback(entry.Actor, "anonymous"), entry.AuthMethod, entry.RequestID, entry.IP, clipString(entry.UserAgent, 300),
		entry.Action, entry.ResourceType, entry.ResourceID, entry.AppID,
		fallback(entry.Status, "failure"), entry.ErrorType, clipString(entry.Summary, 400),
	)
	return err
}

// List returns cursor-paginated audit rows ordered newest first.
func List(ctx context.Context, db *pgxpool.Pool, f Filter) (ListResult, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	where := []string{"TRUE"}
	args := []any{}
	add := func(cond string, val any) {
		args = append(args, val)
		where = append(where, cond+"$"+strconv.Itoa(len(args)))
	}
	if f.Cursor > 0 {
		add("id < ", f.Cursor)
	}
	if f.Actor != "" {
		add("actor = ", f.Actor)
	}
	if f.Action != "" {
		add("action = ", f.Action)
	}
	if f.ResourceType != "" {
		add("resource_type = ", f.ResourceType)
	}
	if f.ResourceID != "" {
		add("resource_id = ", f.ResourceID)
	}
	if f.AppID != "" {
		add("app_id = ", f.AppID)
	} else if len(f.AppIDs) > 0 {
		args = append(args, f.AppIDs)
		where = append(where, "app_id = ANY($"+strconv.Itoa(len(args))+")")
	}
	if f.Status != "" {
		add("status = ", f.Status)
	}
	if f.From != "" {
		add("at >= NULLIF(", f.From)
		where[len(where)-1] = "at >= $" + strconv.Itoa(len(args)) + "::timestamptz"
	}
	if f.To != "" {
		add("at < ", f.To)
		where[len(where)-1] = "at < $" + strconv.Itoa(len(args)) + "::timestamptz"
	}
	args = append(args, limit+1)
	cols := `id, at, actor, auth_method, request_id, ip, user_agent, action, resource_type, resource_id, app_id, status, error_type, summary, before, after`
	if f.IncludeSummary {
		cols = `id, at, actor, auth_method, request_id, ip, user_agent, action, resource_type, resource_id, app_id, status, error_type, summary, NULL::jsonb, NULL::jsonb`
	}
	q := `SELECT ` + cols + ` FROM admin_audit WHERE ` + strings.Join(where, " AND ") + ` ORDER BY id DESC LIMIT $` + strconv.Itoa(len(args))
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return ListResult{}, err
	}
	defer rows.Close()

	items := make([]Entry, 0, limit)
	for rows.Next() {
		var item Entry
		if err := rows.Scan(
			&item.ID, &item.At, &item.Actor, &item.AuthMethod, &item.RequestID, &item.IP, &item.UserAgent,
			&item.Action, &item.ResourceType, &item.ResourceID, &item.AppID,
			&item.Status, &item.ErrorType, &item.Summary, &item.Before, &item.After,
		); err != nil {
			return ListResult{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return ListResult{}, err
	}
	var nextCursor *string
	if len(items) > limit {
		items = items[:limit]
		last := strconv.FormatInt(items[len(items)-1].ID, 10)
		nextCursor = &last
	}
	return ListResult{Items: items, NextCursor: nextCursor}, nil
}

// Get fetches a single audit entry by id.
func Get(ctx context.Context, db *pgxpool.Pool, id int64) (Entry, error) {
	var item Entry
	err := db.QueryRow(ctx,
		`SELECT id, at, actor, auth_method, request_id, ip, user_agent, action, resource_type, resource_id, app_id, status, error_type, summary, before, after
		 FROM admin_audit WHERE id=$1`, id).
		Scan(
			&item.ID, &item.At, &item.Actor, &item.AuthMethod, &item.RequestID, &item.IP, &item.UserAgent,
			&item.Action, &item.ResourceType, &item.ResourceID, &item.AppID,
			&item.Status, &item.ErrorType, &item.Summary, &item.Before, &item.After,
		)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, store.ErrNotFound
	}
	return item, err
}

// RetentionDaysFromEnv reads GW_AUDIT_RETENTION_DAYS (default 365; 0 disables pruning).
func RetentionDaysFromEnv() int {
	raw := strings.TrimSpace(os.Getenv("GW_AUDIT_RETENTION_DAYS"))
	if raw == "" {
		return 365
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 365
	}
	return n
}

// Cleanup deletes admin_audit entries older than retentionDays (0 is a no-op).
func Cleanup(ctx context.Context, db *pgxpool.Pool, retentionDays int) (int64, error) {
	if db == nil || retentionDays <= 0 {
		return 0, nil
	}
	tag, err := db.Exec(ctx, `DELETE FROM admin_audit WHERE at < now() - make_interval(days => $1)`, retentionDays)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ClientIP resolves the caller's IP address, consulting X-Forwarded-For only when RemoteAddr
// belongs to a configured GW_TRUSTED_PROXY_CIDRS subnet.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	remoteIP := net.ParseIP(host)
	if remoteIP == nil {
		return host
	}
	trusted := trustedProxyNets()
	if len(trusted) == 0 || !ipInNets(remoteIP, trusted) {
		return remoteIP.String()
	}
	xff := r.Header.Get("X-Forwarded-For")
	if strings.TrimSpace(xff) == "" {
		return remoteIP.String()
	}
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		candidate := net.ParseIP(strings.TrimSpace(parts[i]))
		if candidate == nil {
			continue
		}
		if !ipInNets(candidate, trusted) {
			return candidate.String()
		}
	}
	return remoteIP.String()
}

func trustedProxyNets() []*net.IPNet {
	raw := strings.TrimSpace(os.Getenv("GW_TRUSTED_PROXY_CIDRS"))
	if raw == "" {
		return nil
	}
	var out []*net.IPNet
	for _, item := range strings.Split(raw, ",") {
		cidr := strings.TrimSpace(item)
		if cidr == "" {
			continue
		}
		if !strings.Contains(cidr, "/") {
			ip := net.ParseIP(cidr)
			if ip == nil {
				continue
			}
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			cidr = cidr + "/" + strconv.Itoa(bits)
		}
		if _, netw, err := net.ParseCIDR(cidr); err == nil {
			out = append(out, netw)
		}
	}
	return out
}

func ipInNets(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// Allowlist snapshot builders (never include credentials, keys, tokens, or signing secrets).

func AccountSnapshot(a store.Account) json.RawMessage {
	var cfg any
	if len(a.Config) > 0 {
		var parsed map[string]any
		if json.Unmarshal(a.Config, &parsed) == nil {
			cfg = redactObject(parsed)
		}
	}
	return marshalSnap(map[string]any{
		"id":              a.ID,
		"name":            a.Name,
		"engine":          a.Engine,
		"auth_method":     a.AuthMethod,
		"enabled":         a.Enabled,
		"max_concurrency": a.MaxConcurrency,
		"group_name":      a.GroupName,
		"health":          a.Health,
		"config":          cfg,
	})
}

func ApplicationSnapshot(a store.Application) json.RawMessage {
	return marshalSnap(map[string]any{
		"id":                      a.ID,
		"name":                    a.Name,
		"group_name":              a.GroupName,
		"disabled":                a.Disabled,
		"allow_workspaces":        a.AllowWorkspaces,
		"allow_workspace_writes":  a.AllowWorkspaceWrites,
		"workspace_access_mode":   a.WorkspaceAccessMode,
		"workspace_runner_uid":    a.WorkspaceRunnerUID,
		"workspace_runner_gid":    a.WorkspaceRunnerGID,
		"max_inflight":            a.MaxInflight,
		"priority":                a.Priority,
		"budget_usd":              a.BudgetUSD,
		"budget_alert_pct":        a.BudgetAlertPct,
		"budget_basis":            a.BudgetBasis,
		"task_retention_hours":    a.TaskRetentionHours,
		"request_retention_hours": a.RequestRetentionHours,
		"file_retention_hours":    a.FileRetentionHours,
	})
}

func AppKeySnapshot(id, appID, prefix string, rateLimit int, revoked bool) json.RawMessage {
	return marshalSnap(map[string]any{
		"id":                    id,
		"application_id":        appID,
		"prefix":                prefix,
		"rate_limit_per_minute": rateLimit,
		"revoked":               revoked,
	})
}

func ProfileSnapshot(p store.Profile) json.RawMessage {
	return marshalSnap(map[string]any{
		"id":                    p.ID,
		"name":                  p.Name,
		"kind":                  p.Kind,
		"capability":            p.Capability,
		"required_capabilities": truncateSlice(p.RequiredCapabilities),
		"timeout_s":             p.TimeoutS,
		"targets":               truncateSlice(p.Targets),
		"policy":                jsonValue(p.Policy),
	})
}

func WebhookSnapshot(appID, url string, secretSet bool) json.RawMessage {
	return marshalSnap(map[string]any{
		"application_id": appID,
		"url":            url,
		"secret_set":     secretSet,
	})
}

func AccountListSnapshot(appID string, ids []string) json.RawMessage {
	return marshalSnap(map[string]any{
		"application_id": appID,
		"account_ids":    truncateSlice(ids),
	})
}

func marshalSnap(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

func jsonValue(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return v
}

func sanitizeJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	cleaned := sanitizeValue(v)
	out, err := json.Marshal(cleaned)
	if err != nil {
		return nil
	}
	return out
}

func sanitizeValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return redactObject(x)
	case []any:
		if len(x) > maxArrayLen {
			return map[string]any{"truncated": true, "count": len(x)}
		}
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = sanitizeValue(item)
		}
		return out
	default:
		return v
	}
}

func redactObject(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "secret") || strings.Contains(lk, "token") || strings.Contains(lk, "password") || lk == "api_key" || lk == "key_hash" {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = sanitizeValue(v)
	}
	return out
}

func truncateSlice[T any](items []T) any {
	if len(items) > maxArrayLen {
		return map[string]any{"truncated": true, "count": len(items)}
	}
	return items
}

func nullableJSON(b json.RawMessage) any {
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	return []byte(b)
}

func clipString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func fallback(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}
