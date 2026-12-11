// Package logins contains the database-facing login API. Container execution
// lives in Worker, which is only constructed by the gw worker command.
package logins

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
	"github.com/varaprasadreddy9676/ai-gateway/internal/secrets"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

const sessionLimit = 15 * time.Minute

type Session struct {
	ID              string     `json:"id"`
	AccountID       string     `json:"account_id"`
	Status          string     `json:"status"`
	VerificationURL *string    `json:"verification_url"`
	UserCode        *string    `json:"user_code"`
	Output          string     `json:"output"`
	CreatedAt       time.Time  `json:"created_at"`
	FinishedAt      *time.Time `json:"finished_at"`
}

type Service struct {
	Store *store.Store
	key   []byte
}

func New(s *store.Store) (*Service, error) {
	key, err := secrets.LoadKey()
	if err != nil {
		return nil, err
	}
	return &Service{Store: s, key: key}, nil
}

func (s *Service) Start(ctx context.Context, accountID string) (Session, error) {
	a, err := s.Store.LoginAccount(ctx, accountID)
	if err != nil {
		return Session{}, err
	}
	if a.AuthMethod != "subscription" || (a.Engine != "codex" && a.Engine != "claude_code" && a.Engine != "custom") {
		return Session{}, errors.New("subscription login is not supported for this account")
	}
	if a.Engine == "custom" {
		var raw []byte
		if err := s.Store.Conn(ctx).QueryRow(ctx, `SELECT config FROM accounts WHERE id=$1`, accountID).Scan(&raw); err != nil {
			return Session{}, err
		}
		var config map[string]any
		_ = json.Unmarshal(raw, &config)
		cfg, err := engines.ParseCustomConfig(config)
		if err != nil || len(cfg.LoginCommand) == 0 {
			return Session{}, errors.New("custom account has no login_command")
		}
	}
	id := randomID()
	if _, err = s.Store.Conn(ctx).Exec(ctx, `INSERT INTO login_sessions(id,account_id,status) VALUES($1,$2,'requested')`, id, accountID); err != nil {
		return Session{}, err
	}
	return s.Get(ctx, id)
}

func (s *Service) Get(ctx context.Context, id string) (Session, error) {
	v, err := s.Store.GetLoginSession(ctx, id)
	return Session{ID: v.ID, AccountID: v.AccountID, Status: v.Status, VerificationURL: v.VerificationURL, UserCode: v.UserCode, Output: v.Output, CreatedAt: v.CreatedAt, FinishedAt: v.FinishedAt}, err
}

func (s *Service) Input(ctx context.Context, id, text string) error {
	if strings.ContainsAny(text, "\r\n") {
		return errors.New("input must be a single line")
	}
	var active bool
	err := s.Store.DB.QueryRow(ctx, `SELECT status IN ('requested','pending','waiting_for_user') AND NOT cancel_requested FROM login_sessions WHERE id=$1`, id).Scan(&active)
	if err != nil {
		return err
	}
	if !active {
		return errors.New("login session is not active")
	}
	_, err = s.Store.DB.Exec(ctx, `INSERT INTO login_inputs(session_id,text) VALUES($1,$2)`, id, text)
	return err
}

func (s *Service) Cancel(ctx context.Context, id string) error {
	tag, err := s.Store.Conn(ctx).Exec(ctx, `UPDATE login_sessions SET cancel_requested=true WHERE id=$1 AND status IN ('requested','pending','waiting_for_user')`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err = s.Store.Conn(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM login_sessions WHERE id=$1)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return store.ErrNotFound
		}
	}
	return nil
}

func (s *Service) TestAccount(ctx context.Context, id string) error {
	var exists bool
	if err := s.Store.Conn(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM accounts WHERE id=$1)`, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return store.ErrNotFound
	}
	_, err := s.Store.Conn(ctx).Exec(ctx, `INSERT INTO account_jobs(account_id,kind,status) VALUES($1,'check','requested') ON CONFLICT(account_id) DO UPDATE SET kind='check',status='requested',updated_at=now()`, id)
	if err == nil {
		_, _ = s.Store.Conn(ctx).Exec(ctx, `UPDATE accounts SET health='unknown',health_detail='health check queued' WHERE id=$1`, id)
	}
	return err
}

func (s *Service) RefreshModels(ctx context.Context, id string) error {
	var engine string
	if err := s.Store.Conn(ctx).QueryRow(ctx, `SELECT engine FROM accounts WHERE id=$1`, id).Scan(&engine); err != nil {
		return err
	}
	if engine != "codex" && engine != "claude_code" && engine != "agy" {
		return errors.New("model catalog is not supported for this account engine")
	}
	_, err := s.Store.Conn(ctx).Exec(ctx, `INSERT INTO account_jobs(account_id,kind,status) VALUES($1,'models','requested') ON CONFLICT(account_id) DO UPDATE SET kind='models',status='requested',updated_at=now()`, id)
	return err
}

func (s *Service) SetAPIKey(ctx context.Context, id, key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("api_key is required")
	}
	var authMethod string
	if err := s.Store.Conn(ctx).QueryRow(ctx, `SELECT auth_method FROM accounts WHERE id=$1`, id).Scan(&authMethod); err != nil {
		return err
	}
	if authMethod != "api_key" {
		return errors.New("account does not use api_key authentication")
	}
	ciphertext, err := secrets.Encrypt(s.key, id, []byte(key))
	if err != nil {
		return err
	}
	return s.Store.SetAccountSecret(ctx, id, ciphertext)
}

func (s *Service) ClearAPIKey(ctx context.Context, id string) error {
	tag, err := s.Store.Conn(ctx).Exec(ctx, `UPDATE accounts SET secret_enc=NULL,health='unknown',health_detail=NULL WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}
func (s *Service) Logout(ctx context.Context, id string) error {
	var method string
	if err := s.Store.Conn(ctx).QueryRow(ctx, `SELECT auth_method FROM accounts WHERE id=$1`, id).Scan(&method); err != nil {
		return err
	}
	if method == "api_key" {
		return s.ClearAPIKey(ctx, id)
	}
	_, err := s.Store.Conn(ctx).Exec(ctx, `INSERT INTO account_jobs(account_id,kind,status) VALUES($1,'logout','requested') ON CONFLICT(account_id) DO UPDATE SET kind='logout',status='requested',updated_at=now()`, id)
	return err
}
func (s *Service) DecryptAPIKey(ctx context.Context, id string) ([]byte, error) {
	b, e := s.Store.AccountSecret(ctx, id)
	if e != nil {
		return nil, e
	}
	return secrets.Decrypt(s.key, id, b)
}

func randomID() string { var b [16]byte; _, _ = rand.Read(b[:]); return fmt.Sprintf("%x", b[:]) }

var (
	tokenRE       = regexp.MustCompile(`(?i)(Bearer\s+)[A-Za-z0-9._~+/-]+=*|\bsk-[A-Za-z0-9_-]{8,}|\bgwk_[A-Za-z0-9_-]{8,}|\bAIza[A-Za-z0-9_-]{30,}|\bya29\.[A-Za-z0-9._~-]{20,}|\b[A-Za-z0-9_-]{24,}\.[A-Za-z0-9_-]{12,}\.[A-Za-z0-9_-]{12,}|\b[A-Za-z0-9+/_-]{32,}={0,2}|\b[0-9a-fA-F]{32,40}\b`)
	querySecretRE = regexp.MustCompile(`(?i)((?:[?&]|\b)(?:code|token|secret|api_key|access_token|refresh_token)=)[^&#\s]+`)
)

func Redact(s string) string {
	s = querySecretRE.ReplaceAllString(s, `${1}[REDACTED]`)
	return tokenRE.ReplaceAllStringFunc(s, func(v string) string {
		if strings.HasPrefix(strings.ToLower(v), "bearer ") {
			return "Bearer [REDACTED]"
		}
		return "[REDACTED]"
	})
}
func redact(s string) string { return Redact(s) }
func parseClaudeStatus(raw string) (bool, *time.Time, error) {
	var v struct {
		LoggedIn       bool       `json:"loggedIn"`
		LoginExpiresAt *time.Time `json:"loginExpiresAt"`
	}
	err := json.Unmarshal([]byte(raw), &v)
	return v.LoggedIn, v.LoginExpiresAt, err
}
