// Package router picks the account that runs a request.
//
// The one hard rule: only accounts the calling application is allowed to use are ever
// considered. Within that set, the profile's targets are tried in order, and within a
// target the least busy eligible account wins.
package router

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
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
       a.auth_method, a.secret_enc IS NOT NULL
  FROM profiles p
  JOIN profile_targets t       ON t.profile_id = p.id
  JOIN application_accounts aa ON aa.application_id = $1
  JOIN accounts a              ON a.id = aa.account_id AND a.engine = t.engine
 WHERE p.name = $2
   AND (t.account_id IS NULL OR t.account_id = a.id)
 ORDER BY t.position, busy, a.id`

// Select returns the first eligible account, skipping any account in exclude (already tried
// for this request). With no eligible account it returns ErrNoEligibleAccount and the reasons.
func Select(ctx context.Context, db *pgxpool.Pool, appID, profile string, exclude map[string]bool) (Candidate, []Skip, error) {
	rows, err := db.Query(ctx, candidatesSQL, appID, profile)
	if err != nil {
		return Candidate{}, nil, err
	}
	defer rows.Close()

	now := time.Now()
	var skips []Skip
	for rows.Next() {
		var (
			position                 int
			c                        Candidate
			name, health, authMethod string
			enabled                  bool
			credentialConfigured     bool
			cooldownUntil            *time.Time
		)
		if err := rows.Scan(&position, &c.Engine, &c.Model, &c.Effort, &c.Speed, &c.AccountID, &name, &enabled, &health,
			&cooldownUntil, &c.MaxConcurrency, &c.Busy, &authMethod, &credentialConfigured); err != nil {
			return Candidate{}, skips, err
		}
		if reason := skipReason(c, enabled, health, cooldownUntil, now, exclude, authMethod, credentialConfigured); reason != "" {
			skips = append(skips, Skip{AccountID: c.AccountID, Name: name, Reason: reason})
			continue
		}
		return c, skips, nil
	}
	if err := rows.Err(); err != nil {
		return Candidate{}, skips, err
	}
	return Candidate{}, skips, ErrNoEligibleAccount
}

func skipReason(c Candidate, enabled bool, health string, cooldownUntil *time.Time, now time.Time, exclude map[string]bool, authMethod string, credentialConfigured bool) string {
	switch {
	case exclude[c.AccountID]:
		return "already_tried"
	case !enabled:
		return "disabled"
	case health == "down":
		return "health_down"
	case isModelEngine(c.Engine) && authMethod == "api_key" && !credentialConfigured:
		return "credentials_missing"
	case cooldownUntil != nil && cooldownUntil.After(now):
		return "cooldown"
	case c.Busy >= c.MaxConcurrency:
		return "at_capacity"
	}
	return ""
}

func isModelEngine(engine string) bool {
	return engine == "openai" || engine == "anthropic" || engine == "gemini" || engine == "ollama" || engine == "openai_compatible"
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
