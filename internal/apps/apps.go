package apps

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

var (
	ErrInvalid         = errors.New("invalid application")
	ErrName            = fmt.Errorf("%w: name is required", ErrInvalid)
	ErrPriority        = fmt.Errorf("%w: priority must be between 1 and 4", ErrInvalid)
	ErrMaxInflight     = fmt.Errorf("%w: max_inflight cannot be negative", ErrInvalid)
	ErrBudget          = fmt.Errorf("%w: budget_usd cannot be negative", ErrInvalid)
	ErrBudgetAlert     = fmt.Errorf("%w: budget_alert_pct must be between 1 and 100", ErrInvalid)
	ErrBudgetBasis     = fmt.Errorf("%w: budget_basis must be reported_only or include_estimated", ErrInvalid)
	ErrWorkspaceWrites = fmt.Errorf("%w: allow_workspace_writes requires allow_workspaces", ErrInvalid)
	ErrWorkspaceAccess = fmt.Errorf("%w: workspace_access_mode must be none, acl_read, or acl_write", ErrInvalid)
	ErrRunnerID        = fmt.Errorf("%w: workspace runner UID/GID must be non-negative", ErrInvalid)
	ErrRetention       = fmt.Errorf("%w: retention hours must be 0 (keep forever) or between 1 and 87600", ErrInvalid)
	ErrRateLimit       = fmt.Errorf("%w: rate_limit_per_minute must be between 0 and 1000000", ErrInvalid)
)

type CreatedKey struct {
	ID        string
	Key       string
	Prefix    string
	RateLimit int
}

// Create validates and normalizes app in place, then stores it.
func Create(ctx context.Context, s *store.Store, app *store.Application) error {
	if err := normalize(app); err != nil {
		return err
	}
	return s.CreateApplication(ctx, *app)
}

// Update validates and normalizes app in place, then stores it.
func Update(ctx context.Context, s *store.Store, app *store.Application) (bool, error) {
	if err := normalize(app); err != nil {
		return false, err
	}
	return s.UpdateApplication(ctx, *app)
}

// normalize trims the name, applies the default queue priority and checks the admission fields.
func normalize(a *store.Application) error {
	a.Name = strings.TrimSpace(a.Name)
	if a.Name == "" {
		return ErrName
	}
	if a.Priority == 0 {
		a.Priority = 2
	}
	if a.Priority < 1 || a.Priority > 4 {
		return ErrPriority
	}
	if a.MaxInflight < 0 {
		return ErrMaxInflight
	}
	if a.AllowWorkspaceWrites && !a.AllowWorkspaces {
		return ErrWorkspaceWrites
	}
	if a.BudgetUSD < 0 {
		return ErrBudget
	}
	if a.BudgetBasis == "" {
		a.BudgetBasis = "reported_only"
	}
	if a.BudgetBasis != "reported_only" && a.BudgetBasis != "include_estimated" {
		return ErrBudgetBasis
	}
	if a.WorkspaceAccessMode == "" {
		a.WorkspaceAccessMode = "none"
	}
	if a.WorkspaceAccessMode != "none" && a.WorkspaceAccessMode != "acl_read" && a.WorkspaceAccessMode != "acl_write" {
		return ErrWorkspaceAccess
	}
	if a.WorkspaceRunnerUID < 0 || a.WorkspaceRunnerGID < 0 {
		return ErrRunnerID
	}
	for _, h := range []*int{a.TaskRetentionHours, a.RequestRetentionHours, a.FileRetentionHours} {
		if h != nil && (*h < 0 || *h > 87600) {
			return ErrRetention
		}
	}
	if a.WorkspaceRunnerUID == 0 && a.WorkspaceRunnerGID == 0 && a.WorkspaceAccessMode == "none" {
		// Preserve 1000/1000 default unless explicitly configured.
	}
	if a.BudgetAlertPct == 0 {
		a.BudgetAlertPct = 80
	}
	if a.BudgetAlertPct < 1 || a.BudgetAlertPct > 100 {
		return ErrBudgetAlert
	}
	return nil
}

func CreateKey(ctx context.Context, s *store.Store, app string, rateLimit int) (CreatedKey, error) {
	if rateLimit < 0 || rateLimit > 1_000_000 {
		return CreatedKey{}, ErrRateLimit
	}
	ok, err := s.ApplicationExists(ctx, app)
	if err != nil {
		return CreatedKey{}, err
	}
	if !ok {
		return CreatedKey{}, store.ErrNotFound
	}
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return CreatedKey{}, err
	}
	key := "gwk_" + hex.EncodeToString(b)
	sum := sha256.Sum256([]byte(key))
	idBytes := make([]byte, 16)
	if _, err = rand.Read(idBytes); err != nil {
		return CreatedKey{}, err
	}
	id := hex.EncodeToString(idBytes)
	prefix := key[:12]
	if err = s.CreateAppKey(ctx, id, app, prefix, sum[:], rateLimit); err != nil {
		return CreatedKey{}, err
	}
	return CreatedKey{ID: id, Key: key, Prefix: prefix, RateLimit: rateLimit}, nil
}
