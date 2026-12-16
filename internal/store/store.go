package store

import (
	"context"
	"embed"
	"encoding/json"
	"time"

	"database/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
)

var ErrNotFound = pgx.ErrNoRows

//go:embed migrations/*.sql
var migrationFiles embed.FS

// DBTX abstracts *pgxpool.Pool and pgx.Tx so store operations run cleanly inside
// or outside explicit transactions.
type DBTX interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

type txKey struct{}

// WithTx runs fn inside a database transaction (or nested savepoint if ctx already has a Tx).
func (s *Store) WithTx(ctx context.Context, fn func(context.Context) error) error {
	if existing, ok := TxFrom(ctx); ok {
		tx, err := existing.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		if err := fn(context.WithValue(ctx, txKey{}, tx)); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(context.WithValue(ctx, txKey{}, tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// TxFrom returns any active pgx.Tx stored on ctx.
func TxFrom(ctx context.Context) (pgx.Tx, bool) {
	tx, ok := ctx.Value(txKey{}).(pgx.Tx)
	return tx, ok && tx != nil
}

// Conn returns the transaction bound to ctx, or the pool otherwise.
func (s *Store) Conn(ctx context.Context) DBTX {
	if tx, ok := TxFrom(ctx); ok {
		return tx
	}
	return s.DB
}

type Store struct {
	DB  *pgxpool.Pool
	DSN string
}

func Open(ctx context.Context, dsn string) (*Store, error) {
	p, e := pgxpool.New(ctx, dsn)
	if e != nil {
		return nil, e
	}
	if e = p.Ping(ctx); e != nil {
		p.Close()
		return nil, e
	}
	return &Store{DB: p, DSN: dsn}, nil
}
func (s *Store) Close() { s.DB.Close() }
func (s *Store) Migrate(ctx context.Context) error {
	db, err := sql.Open("pgx", s.DSN)
	if err != nil {
		return err
	}
	defer db.Close()
	goose.SetBaseFS(migrationFiles)
	if err = goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.UpContext(ctx, db, "migrations")
}

// Account is the admin-facing representation of an execution account.
type Account struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Engine         string          `json:"engine"`
	AuthMethod     string          `json:"auth_method"`
	StateVolume    string          `json:"state_volume"`
	Health         string          `json:"health"`
	Config         json.RawMessage `json:"config"`
	Enabled        bool            `json:"enabled"`
	MaxConcurrency int             `json:"max_concurrency"`
	HealthDetail   *string         `json:"health_detail"`
	LoginExpiresAt any             `json:"login_expires_at"`
	GroupName      *string         `json:"group_name"`
	CooldownUntil  any             `json:"cooldown_until"`
	CreatedAt      any             `json:"created_at"`
	EngineVersion  *string         `json:"engine_version,omitempty"`
}

type Application struct {
	ID                   string  `json:"id"`
	Name                 string  `json:"name"`
	GroupName            *string `json:"group_name"`
	Disabled             bool    `json:"disabled"`
	AllowWorkspaces      bool    `json:"allow_workspaces"`
	AllowWorkspaceWrites bool    `json:"allow_workspace_writes"`
	WorkspaceAccessMode  string  `json:"workspace_access_mode"`
	WorkspaceRunnerUID   int     `json:"workspace_runner_uid"`
	WorkspaceRunnerGID   int     `json:"workspace_runner_gid"`
	// MaxInflight caps queued+running tasks; 0 inherits GW_APP_MAX_INFLIGHT.
	MaxInflight int `json:"max_inflight"`
	// Priority is the queue priority, 1 (highest) to 4 (lowest).
	Priority int `json:"priority"`
	// WebhookURL receives terminal task events; the signing secret is never returned.
	WebhookURL       *string `json:"webhook_url,omitempty"`
	WebhookSecretSet bool    `json:"webhook_secret_set"`
	// BudgetUSD is the monthly spend limit; 0 means no budget.
	BudgetUSD      float64 `json:"budget_usd"`
	BudgetAlertPct int     `json:"budget_alert_pct"`
	BudgetBasis    string  `json:"budget_basis"`
	// PayloadRetentionSeconds bounds how long task and trace content is kept; nil inherits the operator ceiling.
	PayloadRetentionSeconds *int `json:"payload_retention_seconds"`
}
type Target struct {
	Engine           string  `json:"engine"`
	Model            string  `json:"model"`
	AccountID        *string `json:"account_id,omitempty"`
	Effort           string  `json:"effort,omitempty"`
	Speed            string  `json:"speed,omitempty"`
	AllowCustomModel bool    `json:"allow_custom_model,omitempty"`
	// EmbeddingSpace identifies the vector space this target produces (e.g. "acme-embed-v3:768:l2:float").
	EmbeddingSpace string `json:"embedding_space,omitempty"`
}
type AccountModel struct {
	AccountID        string                     `json:"account_id,omitempty"`
	Model            string                     `json:"model"`
	Label            string                     `json:"label"`
	Description      string                     `json:"description"`
	Efforts          json.RawMessage            `json:"efforts"`
	DefaultEffort    string                     `json:"default_effort"`
	Speeds           json.RawMessage            `json:"speeds"`
	Visible          bool                       `json:"visible"`
	ContextWindow    *int                       `json:"context_window,omitempty"`
	MaxOutput        *int                       `json:"max_output,omitempty"`
	Tools            *bool                      `json:"tools,omitempty"`
	Vision           *bool                      `json:"vision,omitempty"`
	StructuredOutput *bool                      `json:"structured_output,omitempty"`
	Capabilities     engines.EngineCapabilities `json:"capabilities"`
	RefreshedAt      any                        `json:"refreshed_at,omitempty"`
}
type ModelAvailability struct {
	AccountID string `json:"account_id"`
	Account   string `json:"account"`
}
type CatalogModel struct {
	Model         string                     `json:"model"`
	Label         string                     `json:"label"`
	Description   string                     `json:"description"`
	Efforts       []string                   `json:"efforts"`
	DefaultEffort string                     `json:"default_effort"`
	Speeds        json.RawMessage            `json:"speeds"`
	Capabilities  engines.EngineCapabilities `json:"capabilities"`
	Accounts      []ModelAvailability        `json:"accounts"`
}
type Profile struct {
	ID                   string          `json:"id"`
	Name                 string          `json:"name"`
	Kind                 string          `json:"kind"`
	Capability           *string         `json:"capability,omitempty"`
	RequiredCapabilities []string        `json:"required_capabilities,omitempty"`
	Defaults             json.RawMessage `json:"defaults"`
	Policy               json.RawMessage `json:"policy,omitempty"`
	TimeoutS             int             `json:"timeout_s"`
	// RoutingMode is model_only, agent_only or mixed (legacy default); it limits which engine class may serve the profile.
	RoutingMode string `json:"routing_mode"`
	// EmbeddingSpace and EmbeddingDimensions pin the vector space an embeddings profile may serve.
	EmbeddingSpace      string   `json:"embedding_space,omitempty"`
	EmbeddingDimensions int      `json:"embedding_dimensions,omitempty"`
	Targets             []Target `json:"targets"`
}
type UsageFilter struct{ Application, Account, Engine, Profile, From, To, CostBasis string }
type UsageSummary struct {
	Requests          int64    `json:"requests"`
	Failures          int64    `json:"failures"`
	InputTokens       int64    `json:"input_tokens"`
	OutputTokens      int64    `json:"output_tokens"`
	CachedReadTokens  int64    `json:"cached_read_tokens"`
	CachedWriteTokens int64    `json:"cached_write_tokens"`
	CachedInputTokens int64    `json:"cached_input_tokens"`
	ReasoningTokens   int64    `json:"reasoning_tokens"`
	DurationMS        int64    `json:"duration_ms"`
	CostMicros        *int64   `json:"cost_micros"`
	CostUSD           *float64 `json:"cost_usd"`
}
type RequestRow struct {
	ID                int64           `json:"id"`
	ApplicationID     *string         `json:"application_id"`
	Profile           string          `json:"profile"`
	Kind              string          `json:"kind"`
	Engine            *string         `json:"engine,omitempty"`
	AccountID         *string         `json:"account_id,omitempty"`
	Model             *string         `json:"model,omitempty"`
	TaskID            *string         `json:"task_id,omitempty"`
	StartedAt         any             `json:"started_at"`
	DurationMS        int64           `json:"duration_ms"`
	Status            string          `json:"status"`
	Error             json.RawMessage `json:"error,omitempty"`
	InputTokens       *int64          `json:"input_tokens,omitempty"`
	OutputTokens      *int64          `json:"output_tokens,omitempty"`
	CachedReadTokens  *int64          `json:"cached_read_tokens,omitempty"`
	CachedWriteTokens *int64          `json:"cached_write_tokens,omitempty"`
	CachedInputTokens *int64          `json:"cached_input_tokens,omitempty"`
	ReasoningTokens   *int64          `json:"reasoning_tokens,omitempty"`
	CostMicros        *int64          `json:"cost_micros"`
	CostUSD           *float64        `json:"cost_usd,omitempty"`
	CostBasis         string          `json:"cost_basis"`
	UsageSource       string          `json:"usage_source"`
	ReportedAt        *time.Time      `json:"reported_at,omitempty"`
}

func (s *Store) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := s.DB.Query(ctx, `SELECT id,name,engine,auth_method,config,state_volume,enabled,max_concurrency,health,health_detail,cooldown_until,group_name,created_at,login_expires_at,engine_version FROM accounts ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Name, &a.Engine, &a.AuthMethod, &a.Config, &a.StateVolume, &a.Enabled, &a.MaxConcurrency, &a.Health, &a.HealthDetail, &a.CooldownUntil, &a.GroupName, &a.CreatedAt, &a.LoginExpiresAt, &a.EngineVersion); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// UpdateAccountVersion stores the version reported by a custom CLI's version_command.
func (s *Store) UpdateAccountVersion(ctx context.Context, id, version string) error {
	_, err := s.DB.Exec(ctx, `UPDATE accounts SET engine_version=NULLIF($2,'') WHERE id=$1`, id, version)
	return err
}

func (s *Store) CreateAccount(ctx context.Context, a Account) error {
	_, err := s.Conn(ctx).Exec(ctx, `INSERT INTO accounts(id,name,engine,auth_method,config,state_volume,enabled,max_concurrency,group_name) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''))`, a.ID, a.Name, a.Engine, a.AuthMethod, a.Config, a.StateVolume, a.Enabled, a.MaxConcurrency, value(a.GroupName))
	return err
}
func (s *Store) ListApplications(ctx context.Context) ([]Application, error) {
	rows, err := s.DB.Query(ctx, `SELECT id,name,group_name,disabled,allow_workspaces,allow_workspace_writes,max_inflight,priority,webhook_url,webhook_secret_enc IS NOT NULL,budget_usd,budget_alert_pct,budget_basis,workspace_access_mode,workspace_runner_uid,workspace_runner_gid FROM applications ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Application{}
	for rows.Next() {
		var a Application
		if err := rows.Scan(&a.ID, &a.Name, &a.GroupName, &a.Disabled, &a.AllowWorkspaces, &a.AllowWorkspaceWrites, &a.MaxInflight, &a.Priority, &a.WebhookURL, &a.WebhookSecretSet, &a.BudgetUSD, &a.BudgetAlertPct, &a.BudgetBasis, &a.WorkspaceAccessMode, &a.WorkspaceRunnerUID, &a.WorkspaceRunnerGID); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *Store) CreateApplication(ctx context.Context, a Application) error {
	basis := a.BudgetBasis
	if basis == "" {
		basis = "reported_only"
	}
	wsMode := a.WorkspaceAccessMode
	if wsMode == "" {
		wsMode = "none"
	}
	_, err := s.Conn(ctx).Exec(ctx, `INSERT INTO applications(id,name,group_name,disabled,allow_workspaces,allow_workspace_writes,max_inflight,priority,budget_usd,budget_alert_pct,budget_basis,workspace_access_mode,workspace_runner_uid,workspace_runner_gid) VALUES($1,$2,NULLIF($3,''),$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, a.ID, a.Name, value(a.GroupName), a.Disabled, a.AllowWorkspaces, a.AllowWorkspaceWrites, a.MaxInflight, a.Priority, a.BudgetUSD, a.BudgetAlertPct, basis, wsMode, a.WorkspaceRunnerUID, a.WorkspaceRunnerGID)
	return err
}
func (s *Store) ApplicationExists(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := s.Conn(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM applications WHERE id=$1)`, id).Scan(&ok)
	return ok, err
}
func (s *Store) CreateAppKey(ctx context.Context, id, app, prefix string, hash []byte, rateLimit int) error {
	_, err := s.Conn(ctx).Exec(ctx, `INSERT INTO app_keys(id,application_id,prefix,key_hash,rate_limit_per_minute) VALUES($1,$2,$3,$4,$5)`, id, app, prefix, hash, rateLimit)
	return err
}

// SetAppKeyRateLimit changes an active key's per-minute request limit. Zero disables it.
func (s *Store) SetAppKeyRateLimit(ctx context.Context, id string, limit int) (bool, error) {
	tag, err := s.Conn(ctx).Exec(ctx, `UPDATE app_keys SET rate_limit_per_minute=$2 WHERE id=$1 AND revoked_at IS NULL`, id, limit)
	return tag.RowsAffected() > 0, err
}
func (s *Store) RevokeAppKey(ctx context.Context, id string) (bool, error) {
	tag, err := s.Conn(ctx).Exec(ctx, `UPDATE app_keys SET revoked_at=now() WHERE id=$1 AND revoked_at IS NULL`, id)
	return tag.RowsAffected() > 0, err
}
func (s *Store) SetApplicationAccounts(ctx context.Context, app string, ids []string) error {
	tx, err := s.Conn(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM application_accounts WHERE application_id=$1`, app); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err = tx.Exec(ctx, `INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)`, app, id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
func (s *Store) SaveProfile(ctx context.Context, p Profile, create bool) error {
	if len(p.Policy) == 0 {
		p.Policy = json.RawMessage(`{}`)
	}
	tx, err := s.Conn(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	reqCaps, _ := json.Marshal(p.RequiredCapabilities)
	if len(p.RequiredCapabilities) == 0 {
		reqCaps = []byte("[]")
	}
	if create {
		_, err = tx.Exec(ctx, `INSERT INTO profiles(id,name,kind,capability,defaults,timeout_s,policy,required_capabilities,routing_mode,embedding_space,embedding_dimensions) VALUES($1,$2,$3,$4,$5,$6,$7,$8,COALESCE(NULLIF($9,''),'mixed'),$10,$11)`, p.ID, p.Name, p.Kind, p.Capability, p.Defaults, p.TimeoutS, p.Policy, reqCaps, p.RoutingMode, p.EmbeddingSpace, p.EmbeddingDimensions)
	} else {
		tag, e := tx.Exec(ctx, `UPDATE profiles SET name=$2,kind=$3,capability=$4,defaults=$5,timeout_s=$6,policy=$7,required_capabilities=$8,routing_mode=COALESCE(NULLIF($9,''),routing_mode),embedding_space=$10,embedding_dimensions=$11 WHERE id=$1`, p.ID, p.Name, p.Kind, p.Capability, p.Defaults, p.TimeoutS, p.Policy, reqCaps, p.RoutingMode, p.EmbeddingSpace, p.EmbeddingDimensions)
		err = e
		if err == nil && tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM profile_targets WHERE profile_id=$1`, p.ID)
		}
	}
	for i, t := range p.Targets {
		if err != nil {
			break
		}
		_, err = tx.Exec(ctx, `INSERT INTO profile_targets(profile_id,position,engine,model,account_id,effort,speed,allow_custom_model,embedding_space) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, p.ID, i, t.Engine, t.Model, t.AccountID, t.Effort, speedDefault(t.Speed), t.AllowCustomModel, t.EmbeddingSpace)
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func speedDefault(v string) string {
	if v == "" {
		return "standard"
	}
	return v
}
func (s *Store) ListUsableProfiles(ctx context.Context, app string) ([]string, error) {
	rows, err := s.DB.Query(ctx, `SELECT DISTINCT p.name FROM profiles p JOIN profile_targets t ON t.profile_id=p.id JOIN application_accounts aa ON aa.application_id=$1 JOIN accounts a ON a.id=aa.account_id AND a.engine=t.engine WHERE t.account_id IS NULL OR t.account_id=a.id ORDER BY p.name`, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
func (s *Store) AppKeyHashes(ctx context.Context, prefix string) ([]AppKeyHash, error) {
	rows, err := s.DB.Query(ctx, `SELECT k.id,k.application_id,k.key_hash,k.rate_limit_per_minute FROM app_keys k JOIN applications a ON a.id=k.application_id WHERE k.prefix=$1 AND k.revoked_at IS NULL AND NOT a.disabled`, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AppKeyHash{}
	for rows.Next() {
		var k AppKeyHash
		if err := rows.Scan(&k.ID, &k.ApplicationID, &k.Hash, &k.RateLimit); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

type AppKeyHash struct {
	ID            string
	ApplicationID string
	Hash          []byte
	RateLimit     int
}

func (s *Store) MarkAppKeyUsed(ctx context.Context, app string, hash []byte) error {
	_, err := s.DB.Exec(ctx, `UPDATE app_keys SET last_used_at=now() WHERE application_id=$1 AND key_hash=$2 AND revoked_at IS NULL`, app, hash)
	return err
}
func (s *Store) UsageSummary(ctx context.Context, f UsageFilter) (UsageSummary, error) {
	var u UsageSummary
	err := s.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE status<>'succeeded'),coalesce(sum(input_tokens),0),coalesce(sum(output_tokens),0),coalesce(sum(cached_read_tokens),0),coalesce(sum(cached_write_tokens),0),coalesce(sum(coalesce(cached_input_tokens,cached_read_tokens,0)),0),coalesce(sum(coalesce(reasoning_tokens,0)),0),coalesce(sum(duration_ms),0),CASE WHEN count(cost_micros)>0 THEN sum(cost_micros) ELSE NULL END FROM requests WHERE ($1='' OR application_id=$1) AND ($2='' OR account_id=$2) AND ($3='' OR engine=$3) AND ($4='' OR profile=$4) AND ($5='' OR started_at >= NULLIF($5,'')::timestamptz) AND ($6='' OR started_at < NULLIF($6,'')::timestamptz) AND ($7='' OR cost_basis=$7)`, f.Application, f.Account, f.Engine, f.Profile, f.From, f.To, f.CostBasis).
		Scan(&u.Requests, &u.Failures, &u.InputTokens, &u.OutputTokens, &u.CachedReadTokens, &u.CachedWriteTokens, &u.CachedInputTokens, &u.ReasoningTokens, &u.DurationMS, &u.CostMicros)
	if u.CostMicros != nil {
		usd := float64(*u.CostMicros) / 1_000_000.0
		u.CostUSD = &usd
	}
	return u, err
}
func (s *Store) ListRequests(ctx context.Context, f UsageFilter, limit, offset int) ([]RequestRow, error) {
	rows, err := s.DB.Query(ctx, `SELECT id,application_id,profile,kind,engine,account_id,model,task_id,started_at,duration_ms,status,error,input_tokens,output_tokens,cached_read_tokens,cached_write_tokens,COALESCE(cached_input_tokens,cached_read_tokens),reasoning_tokens,cost_micros,cost_usd,cost_basis,usage_source,reported_at FROM requests WHERE ($1='' OR application_id=$1) AND ($2='' OR account_id=$2) AND ($3='' OR engine=$3) AND ($4='' OR profile=$4) AND ($5='' OR started_at >= NULLIF($5,'')::timestamptz) AND ($6='' OR started_at < NULLIF($6,'')::timestamptz) AND ($7='' OR cost_basis=$7) ORDER BY started_at DESC,id DESC LIMIT $8 OFFSET $9`, f.Application, f.Account, f.Engine, f.Profile, f.From, f.To, f.CostBasis, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RequestRow{}
	for rows.Next() {
		var r RequestRow
		if err := rows.Scan(&r.ID, &r.ApplicationID, &r.Profile, &r.Kind, &r.Engine, &r.AccountID, &r.Model, &r.TaskID, &r.StartedAt, &r.DurationMS, &r.Status, &r.Error, &r.InputTokens, &r.OutputTokens, &r.CachedReadTokens, &r.CachedWriteTokens, &r.CachedInputTokens, &r.ReasoningTokens, &r.CostMicros, &r.CostUSD, &r.CostBasis, &r.UsageSource, &r.ReportedAt); err != nil {
			return nil, err
		}
		if r.CostUSD == nil && r.CostMicros != nil {
			usd := float64(*r.CostMicros) / 1_000_000.0
			r.CostUSD = &usd
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func value(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
