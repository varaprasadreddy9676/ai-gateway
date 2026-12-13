// Package router picks the account that runs a request.
//
// The one hard rule: only accounts the calling application is allowed to use are ever
// considered. Within that set, the profile's targets are tried in order, and within a
// target the least busy eligible account wins.
package router

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
)

// Candidate is an account chosen to run a request.
type Candidate struct {
	AccountID      string
	Engine         string
	Model          string
	Effort         string
	Speed          string
	Busy           int
	MaxConcurrency int
}

// Skip explains why an allowed account was not chosen.
type Skip struct {
	AccountID string `json:"account_id"`
	Name      string `json:"name"`
	Reason    string `json:"reason"` // disabled | health_down | cooldown | at_capacity | credentials_missing | already_tried
}

// ErrNoEligibleAccount means no allowed account can run the request now; the skips say why.
var ErrNoEligibleAccount = errors.New("no_eligible_account")

const (
	baseCooldown = 60 * time.Second
	maxCooldown  = 5 * time.Minute
)

// candidatesSQL lists, for one application and profile, every allowed account that matches a
// target, in target order and then least busy first. Accounts the application is not allowed
// to use never appear, because the join goes through application_accounts.
const candidatesSQL = `
SELECT t.position, t.engine, t.model, t.effort, t.speed, a.id, a.name, a.enabled, a.health, a.cooldown_until, a.max_concurrency,
       (SELECT count(*) FROM tasks x WHERE x.account_id = a.id AND x.status = 'running') AS busy,
       a.auth_method, a.secret_enc IS NOT NULL,
       am.context_window, am.max_output, am.tools, am.vision, am.structured_output, am.speeds, am.efforts
  FROM profiles p
  JOIN profile_targets t       ON t.profile_id = p.id
  JOIN application_accounts aa ON aa.application_id = $1
  JOIN accounts a              ON a.id = aa.account_id AND a.engine = t.engine
  LEFT JOIN account_models am  ON am.account_id = a.id AND am.model = t.model
 WHERE p.name = $2
   AND (t.account_id IS NULL OR t.account_id = a.id)
 ORDER BY t.position, busy, a.id`

// Select returns the first eligible account, skipping any account in exclude (already tried
// for this request). With no eligible account it returns ErrNoEligibleAccount and the reasons.
func Select(ctx context.Context, db *pgxpool.Pool, appID, profile string, exclude map[string]bool) (Candidate, []Skip, error) {
	return SelectCompatible(ctx, db, appID, profile, exclude, nil)
}

// SelectCompatible returns the first eligible account whose effective capabilities satisfy all requiredCaps.
func SelectCompatible(ctx context.Context, db *pgxpool.Pool, appID, profile string, exclude map[string]bool, requiredCaps []string) (Candidate, []Skip, error) {
	var chosen Candidate
	found := false
	var skips []Skip
	err := walk(ctx, db, appID, profile, exclude, requiredCaps, func(o Option) bool {
		if o.Reason != "" {
			skips = append(skips, Skip{AccountID: o.AccountID, Name: o.AccountName, Reason: o.Reason})
			return true
		}
		chosen, found = o.Candidate, true
		return false
	})
	if err != nil {
		return Candidate{}, skips, err
	}
	if !found {
		return Candidate{}, skips, ErrNoEligibleAccount
	}
	return chosen, skips, nil
}

// Option is one allowed account for a profile target, eligible or not.
type Option struct {
	Candidate
	AccountName   string
	Reason        string // empty when the account can take work now
	CooldownUntil *time.Time
	Capabilities  engines.EngineCapabilities
}

// Options lists every account the application may use through the profile, in routing order.
func Options(ctx context.Context, db *pgxpool.Pool, appID, profile string) ([]Option, error) {
	var out []Option
	err := walk(ctx, db, appID, profile, nil, nil, func(o Option) bool {
		out = append(out, o)
		return true
	})
	return out, err
}

// walk visits the profile's allowed accounts in routing order until visit returns false.
func walk(ctx context.Context, db *pgxpool.Pool, appID, profile string, exclude map[string]bool, requiredCaps []string, visit func(Option) bool) error {
	rows, err := db.Query(ctx, candidatesSQL, appID, profile)
	if err != nil {
		return err
	}
	defer rows.Close()

	now := time.Now()
	for rows.Next() {
		var (
			position                 int
			o                        Option
			health, authMethod       string
			enabled                  bool
			credentialConfigured     bool
			ctxWin, maxOut           *int
			tools, vision, structOut *bool
			speeds, efforts          []byte
		)
		c := &o.Candidate
		if err := rows.Scan(&position, &c.Engine, &c.Model, &c.Effort, &c.Speed, &c.AccountID, &o.AccountName, &enabled, &health,
			&o.CooldownUntil, &c.MaxConcurrency, &c.Busy, &authMethod, &credentialConfigured,
			&ctxWin, &maxOut, &tools, &vision, &structOut, &speeds, &efforts); err != nil {
			return err
		}
		o.Capabilities = engines.EffectiveCapabilities(c.Engine, &engines.ModelCapabilityOverride{
			MaxContextTokens: ctxWin,
			MaxOutputTokens:  maxOut,
			Tools:            tools,
			Vision:           vision,
			StructuredOutput: structOut,
			HasSpeed:         strings.Contains(string(speeds), `"priority"`) || strings.Contains(string(speeds), `"fast"`),
			HasEffort:        len(efforts) > 2,
		})
		if missing := engines.MissingCapabilities(o.Capabilities, requiredCaps); len(requiredCaps) > 0 && len(missing) > 0 {
			o.Reason = "incompatible_capabilities:" + strings.Join(missing, ",")
		} else {
			o.Reason = skipReason(*c, enabled, health, o.CooldownUntil, now, exclude, authMethod, credentialConfigured)
		}
		if !visit(o) {
			return nil
		}
	}
	return rows.Err()
}

func skipReason(c Candidate, enabled bool, health string, cooldownUntil *time.Time, now time.Time, exclude map[string]bool, authMethod string, credentialConfigured bool) string {
	switch {
	case exclude[c.AccountID]:
		return "already_tried"
	case !enabled:
		return "disabled"
	case health == "down":
		return "health_down"
	case engines.IsModel(c.Engine) && authMethod == "api_key" && !credentialConfigured:
		return "credentials_missing"
	case cooldownUntil != nil && cooldownUntil.After(now):
		return "cooldown"
	case c.Busy >= c.MaxConcurrency:
		return "at_capacity"
	}
	return ""
}

// CooldownFor returns the cooldown after the given number of consecutive failures:
// 60 s, 120 s, 240 s, then 5 minutes.
func CooldownFor(failureStreak int) time.Duration {
	d := baseCooldown
	for i := 1; i < failureStreak && d < maxCooldown; i++ {
		d *= 2
	}
	if d > maxCooldown {
		d = maxCooldown
	}
	return d
}

// RecordFailure puts an account into cooldown. retryAfter, when the provider sent one, wins.
func RecordFailure(ctx context.Context, db *pgxpool.Pool, accountID string, retryAfter time.Duration) error {
	var streak int
	if err := db.QueryRow(ctx,
		`UPDATE accounts SET failure_streak = failure_streak + 1 WHERE id = $1 RETURNING failure_streak`,
		accountID).Scan(&streak); err != nil {
		return err
	}
	wait := CooldownFor(streak)
	if retryAfter > 0 {
		wait = retryAfter
	}
	_, err := db.Exec(ctx, `UPDATE accounts SET cooldown_until = now() + $2 WHERE id = $1`, accountID, wait)
	return err
}

// RecordSuccess clears an account's cooldown and failure streak.
func RecordSuccess(ctx context.Context, db *pgxpool.Pool, accountID string) error {
	_, err := db.Exec(ctx,
		`UPDATE accounts SET cooldown_until = NULL, failure_streak = 0, health = 'up', health_detail = NULL WHERE id = $1`,
		accountID)
	return err
}
