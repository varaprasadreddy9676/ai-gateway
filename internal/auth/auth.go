package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	RoleViewer   = "viewer"
	RoleOperator = "operator"
	RoleAdmin    = "admin"
	RoleAppOwner = "app-owner"

	AuthMethodOIDC  = "oidc"
	AuthMethodToken = "token"

	SessionCookieName = "gw_admin_session"
	CSRFCookieName    = "gw_admin_csrf"
)

var (
	ErrSessionNotFound = errors.New("admin session not found")
	ErrSessionExpired  = errors.New("admin session expired")
	ErrForbidden       = errors.New("forbidden")
	ErrInvalidState    = errors.New("invalid oidc state")
)

// Identity represents the authenticated operator calling /admin/v1 endpoints.
type Identity struct {
	Subject    string     `json:"subject"`
	Email      string     `json:"email"`
	Name       string     `json:"name"`
	Role       string     `json:"role"`
	AppIDs     []string   `json:"app_ids,omitempty"`
	AuthMethod string     `json:"auth_method"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	CSRFToken  string     `json:"csrf_token,omitempty"`
	SessionID  string     `json:"-"`
}

type identityKey struct{}

// WithIdentity binds an Identity to ctx.
func WithIdentity(ctx context.Context, id *Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, id)
}

// IdentityFrom retrieves the authenticated Identity from ctx, if present.
func IdentityFrom(ctx context.Context) (*Identity, bool) {
	id, ok := ctx.Value(identityKey{}).(*Identity)
	return id, ok && id != nil
}

// ActorLabel returns the attribution string written to admin_audit.
func (id *Identity) ActorLabel() string {
	if id == nil {
		return "admin"
	}
	if id.AuthMethod == AuthMethodToken && strings.TrimSpace(id.Email) == "" {
		if strings.TrimSpace(id.Subject) != "" {
			return id.Subject
		}
		return "admin"
	}
	if strings.TrimSpace(id.Email) != "" {
		return strings.TrimSpace(id.Email)
	}
	if strings.TrimSpace(id.Subject) != "" {
		return strings.TrimSpace(id.Subject)
	}
	return "admin"
}

// CanAccessApp returns true for roles with global visibility or for app-owner when appID is in AppIDs.
func (id *Identity) CanAccessApp(appID string) bool {
	if id == nil {
		return false
	}
	switch id.Role {
	case RoleAdmin, RoleOperator, RoleViewer:
		return true
	case RoleAppOwner:
		if appID == "" {
			return false
		}
		return slices.Contains(id.AppIDs, appID)
	default:
		return false
	}
}

// ValidRole returns true if r is a recognized gateway admin role.
func ValidRole(role string) bool {
	switch role {
	case RoleViewer, RoleOperator, RoleAdmin, RoleAppOwner:
		return true
	default:
		return false
	}
}

func roleRank(role string) int {
	switch role {
	case RoleAdmin:
		return 4
	case RoleOperator:
		return 3
	case RoleViewer:
		return 2
	case RoleAppOwner:
		return 1
	default:
		return 0
	}
}

// BreakGlassEnabled returns whether static bearer / break-glass admin token auth is enabled.
func BreakGlassEnabled() bool {
	raw := strings.TrimSpace(strings.ToLower(os.Getenv("GW_ADMIN_TOKEN_BREAK_GLASS")))
	if raw == "" {
		return true
	}
	return raw == "1" || raw == "true" || raw == "yes"
}

// SessionTTL returns GW_SESSION_TTL_HOURS (default 12h).
func SessionTTL() time.Duration {
	raw := strings.TrimSpace(os.Getenv("GW_SESSION_TTL_HOURS"))
	if raw == "" {
		return 12 * time.Hour
	}
	h, err := strconv.Atoi(raw)
	if err != nil || h <= 0 {
		return 12 * time.Hour
	}
	return time.Duration(h) * time.Hour
}

// RandomToken returns a cryptographically random URL-safe token.
func RandomToken(numBytes int) (string, error) {
	if numBytes < 16 {
		numBytes = 16
	}
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashSessionToken(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

// CreateSession persists a new browser admin session and returns the opaque cookie token and identity.
func CreateSession(ctx context.Context, db *pgxpool.Pool, id Identity, ttl time.Duration) (rawToken string, out *Identity, err error) {
	if db == nil {
		return "", nil, errors.New("database required")
	}
	if !ValidRole(id.Role) {
		return "", nil, ErrForbidden
	}
	if ttl <= 0 {
		ttl = SessionTTL()
	}
	sessionID, err := RandomToken(16)
	if err != nil {
		return "", nil, err
	}
	rawToken, err = RandomToken(32)
	if err != nil {
		return "", nil, err
	}
	csrfToken, err := RandomToken(24)
	if err != nil {
		return "", nil, err
	}
	expiresAt := time.Now().UTC().Add(ttl)
	apps := id.AppIDs
	if apps == nil {
		apps = []string{}
	}
	appsJSON, _ := json.Marshal(apps)
	_, err = db.Exec(ctx, `
		INSERT INTO admin_sessions (id, token_hash, csrf_token, subject, email, name, role, app_ids, auth_method, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		sessionID, hashSessionToken(rawToken), csrfToken,
		id.Subject, id.Email, id.Name, id.Role, appsJSON, id.AuthMethod, expiresAt,
	)
	if err != nil {
		return "", nil, err
	}
	copyID := id
	copyID.AppIDs = slices.Clone(apps)
	copyID.ExpiresAt = &expiresAt
	copyID.CSRFToken = csrfToken
	copyID.SessionID = sessionID
	return rawToken, &copyID, nil
}

// LookupSession resolves an opaque session cookie token from admin_sessions.
func LookupSession(ctx context.Context, db *pgxpool.Pool, rawToken string) (*Identity, error) {
	if db == nil || strings.TrimSpace(rawToken) == "" {
		return nil, ErrSessionNotFound
	}
	var id Identity
	var appsJSON []byte
	var expiresAt time.Time
	err := db.QueryRow(ctx, `
		SELECT id, csrf_token, subject, email, name, role, app_ids, auth_method, expires_at
		FROM admin_sessions WHERE token_hash=$1`, hashSessionToken(rawToken)).
		Scan(&id.SessionID, &id.CSRFToken, &id.Subject, &id.Email, &id.Name, &id.Role, &appsJSON, &id.AuthMethod, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	if time.Now().UTC().After(expiresAt) {
		_, _ = db.Exec(ctx, `DELETE FROM admin_sessions WHERE id=$1`, id.SessionID)
		return nil, ErrSessionExpired
	}
	_ = json.Unmarshal(appsJSON, &id.AppIDs)
	id.ExpiresAt = &expiresAt
	return &id, nil
}

// DeleteSession revokes a session by opaque cookie token or session ID.
func DeleteSession(ctx context.Context, db *pgxpool.Pool, rawToken string) error {
	if db == nil || strings.TrimSpace(rawToken) == "" {
		return nil
	}
	_, err := db.Exec(ctx, `DELETE FROM admin_sessions WHERE token_hash=$1`, hashSessionToken(rawToken))
	return err
}

// ValidateCSRF checks the submitted X-CSRF-Token against the session CSRF token in constant time.
func ValidateCSRF(expected, got string) bool {
	if expected == "" || got == "" {
		return false
	}
	eSum := sha256.Sum256([]byte(expected))
	gSum := sha256.Sum256([]byte(got))
	return subtle.ConstantTimeCompare(eSum[:], gSum[:]) == 1
}

// CleanupExpired deletes expired OIDC login states and browser sessions.
func CleanupExpired(ctx context.Context, db *pgxpool.Pool) (int64, error) {
	if db == nil {
		return 0, nil
	}
	t1, err := db.Exec(ctx, `DELETE FROM admin_sessions WHERE expires_at < now()`)
	if err != nil {
		return 0, err
	}
	t2, err := db.Exec(ctx, `DELETE FROM admin_oidc_states WHERE expires_at < now()`)
	if err != nil {
		return t1.RowsAffected(), err
	}
	return t1.RowsAffected() + t2.RowsAffected(), nil
}
