package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
	"github.com/varaprasadreddy9676/ai-gateway/internal/auth"
	"golang.org/x/time/rate"
)

type ipRateLimiters struct {
	mu       sync.Mutex
	limiters map[string]*ipLimiterEntry
}

type ipLimiterEntry struct {
	lim      *rate.Limiter
	lastSeen time.Time
}

func newIPRateLimiters() *ipRateLimiters {
	return &ipRateLimiters{limiters: map[string]*ipLimiterEntry{}}
}

func (rl *ipRateLimiters) allow(ip string) bool {
	if ip == "" {
		ip = "unknown"
	}
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if len(rl.limiters) > 1000 {
		for k, v := range rl.limiters {
			if now.Sub(v.lastSeen) > 5*time.Minute {
				delete(rl.limiters, k)
			}
		}
	}
	entry, ok := rl.limiters[ip]
	if !ok {
		entry = &ipLimiterEntry{lim: rate.NewLimiter(rate.Every(200*time.Millisecond), 15)}
		rl.limiters[ip] = entry
	}
	entry.lastSeen = now
	return entry.lim.Allow()
}

func (s *Server) oidcProvider() *auth.OIDCProvider {
	if s.Auth != nil {
		return s.Auth
	}
	cfg := auth.LoadOIDCConfigFromEnv()
	if !cfg.Enabled() {
		return nil
	}
	return auth.NewOIDCProvider(cfg)
}

func (s *Server) authLimiter() *ipRateLimiters {
	s.authOnce.Do(func() {
		s.authRL = newIPRateLimiters()
	})
	return s.authRL
}

func (s *Server) cookieSecure(r *http.Request) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GW_COOKIE_SECURE"))) {
	case "true", "1", "yes":
		return true
	case "false", "0", "no":
		return false
	}
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) setSessionCookies(w http.ResponseWriter, r *http.Request, rawToken string, id *auth.Identity) {
	secure := s.cookieSecure(r)
	maxAge := int(time.Until(*id.ExpiresAt).Seconds())
	if maxAge < 60 {
		maxAge = int(auth.SessionTTL().Seconds())
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    rawToken,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CSRFCookieName,
		Value:    id.CSRFToken,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: false,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearSessionCookies(w http.ResponseWriter, r *http.Request) {
	secure := s.cookieSecure(r)
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CSRFCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: false,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) authConfig(w http.ResponseWriter, r *http.Request) {
	prov := s.oidcProvider()
	writeJSON(w, http.StatusOK, map[string]any{
		"oidc_enabled":        prov != nil && prov.Config.Enabled(),
		"break_glass_enabled": auth.BreakGlassEnabled(),
	})
}

func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	if !s.authLimiter().allow(audit.ClientIP(r)) {
		fail(w, r, http.StatusTooManyRequests, "rate_limited", "too many login attempts", nil)
		return
	}
	prov := s.oidcProvider()
	if prov == nil || !prov.Config.Enabled() {
		fail(w, r, http.StatusNotFound, "oidc_disabled", "SSO/OIDC login is not configured", nil)
		return
	}
	loginURL, err := prov.StartLogin(r.Context(), s.Store.DB, r.URL.Query().Get("return_to"))
	if err != nil {
		s.recordAuditFailure(r, "admin.auth.login", "admin_session", "", "oidc_error", "Failed to start OIDC login flow")
		fail(w, r, http.StatusBadGateway, "oidc_error", "could not initialize SSO login", nil)
		return
	}
	http.Redirect(w, r, loginURL, http.StatusFound)
}

func (s *Server) authCallback(w http.ResponseWriter, r *http.Request) {
	if !s.authLimiter().allow(audit.ClientIP(r)) {
		fail(w, r, http.StatusTooManyRequests, "rate_limited", "too many callback attempts", nil)
		return
	}
	prov := s.oidcProvider()
	if prov == nil || !prov.Config.Enabled() {
		fail(w, r, http.StatusNotFound, "oidc_disabled", "SSO/OIDC login is not configured", nil)
		return
	}
	if errParam := strings.TrimSpace(r.URL.Query().Get("error")); errParam != "" {
		s.recordAuditFailure(r, "admin.auth.callback", "admin_session", "", errParam, "OIDC provider returned an authentication error")
		http.Redirect(w, r, "/console/login?error="+url.QueryEscape(errParam), http.StatusFound)
		return
	}
	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	id, returnTo, err := prov.CompleteCallback(r.Context(), s.Store.DB, state, code)
	if err != nil {
		codeStr := "oidc_failed"
		if errors.Is(err, auth.ErrForbidden) {
			codeStr = "forbidden"
		} else if errors.Is(err, auth.ErrInvalidState) {
			codeStr = "invalid_state"
		}
		s.recordAuditFailure(r, "admin.auth.callback", "admin_session", "", codeStr, "OIDC callback verification failed")
		if strings.Contains(r.Header.Get("Accept"), "application/json") && !strings.Contains(r.Header.Get("Accept"), "text/html") {
			status := http.StatusUnauthorized
			if errors.Is(err, auth.ErrForbidden) {
				status = http.StatusForbidden
			}
			fail(w, r, status, codeStr, err.Error(), nil)
			return
		}
		http.Redirect(w, r, "/console/login?error="+url.QueryEscape(codeStr), http.StatusFound)
		return
	}

	rawToken, saved, err := auth.CreateSession(r.Context(), s.Store.DB, *id, auth.SessionTTL())
	if err != nil {
		internalError(w, r)
		return
	}
	_ = audit.Record(r.Context(), s.Store, audit.Entry{
		Actor:        saved.ActorLabel(),
		AuthMethod:   saved.AuthMethod,
		RequestID:    requestIDFrom(r),
		IP:           audit.ClientIP(r),
		UserAgent:    r.UserAgent(),
		Action:       "admin.auth.login",
		ResourceType: "admin_session",
		ResourceID:   saved.SessionID,
		Status:       "success",
		Summary:      "Signed in via OIDC as role " + saved.Role,
	})
	s.setSessionCookies(w, r, rawToken, saved)
	if returnTo == "" || !strings.HasPrefix(returnTo, "/console") {
		returnTo = "/console/"
	}
	http.Redirect(w, r, returnTo, http.StatusFound)
}

func (s *Server) authTokenLogin(w http.ResponseWriter, r *http.Request) {
	if !s.authLimiter().allow(audit.ClientIP(r)) {
		fail(w, r, http.StatusTooManyRequests, "rate_limited", "too many authentication attempts", nil)
		return
	}
	if !auth.BreakGlassEnabled() {
		s.recordAuditFailure(r, "admin.auth.login", "admin_session", "", "break_glass_disabled", "Attempted break-glass login while disabled")
		fail(w, r, http.StatusForbidden, "break_glass_disabled", "break-glass admin token authentication is disabled", nil)
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !decode(w, r, &in) {
		return
	}
	wantBytes, err := os.ReadFile(s.AdminToken)
	want := strings.TrimSpace(string(wantBytes))
	got := strings.TrimSpace(in.Token)
	gotHash, wantHash := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	if err != nil || want == "" || got == "" || subtle.ConstantTimeCompare(gotHash[:], wantHash[:]) != 1 {
		s.recordAuditFailure(r, "admin.auth.login", "admin_session", "", "unauthorized", "Failed break-glass admin login attempt")
		fail(w, r, http.StatusUnauthorized, "unauthorized", "invalid admin token", nil)
		return
	}
	rawToken, saved, err := auth.CreateSession(r.Context(), s.Store.DB, auth.Identity{
		Subject:    "admin",
		Name:       "Break-glass Admin",
		Role:       auth.RoleAdmin,
		AuthMethod: auth.AuthMethodToken,
	}, auth.SessionTTL())
	if err != nil {
		internalError(w, r)
		return
	}
	_ = audit.Record(r.Context(), s.Store, audit.Entry{
		Actor:        saved.ActorLabel(),
		AuthMethod:   saved.AuthMethod,
		RequestID:    requestIDFrom(r),
		IP:           audit.ClientIP(r),
		UserAgent:    r.UserAgent(),
		Action:       "admin.auth.login",
		ResourceType: "admin_session",
		ResourceID:   saved.SessionID,
		Status:       "success",
		Summary:      "Signed in with break-glass admin token",
	})
	s.setSessionCookies(w, r, rawToken, saved)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) authMe(w http.ResponseWriter, r *http.Request) {
	id, ok := auth.IdentityFrom(r.Context())
	if !ok {
		fail(w, r, http.StatusUnauthorized, "unauthorized", "authentication required", nil)
		return
	}
	writeJSON(w, http.StatusOK, id)
}

func (s *Server) authLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(auth.SessionCookieName); err == nil && cookie.Value != "" {
		_ = auth.DeleteSession(r.Context(), s.Store.DB, cookie.Value)
	}
	if id, ok := auth.IdentityFrom(r.Context()); ok {
		_ = audit.Record(r.Context(), s.Store, audit.Entry{
			Actor:        id.ActorLabel(),
			AuthMethod:   id.AuthMethod,
			RequestID:    requestIDFrom(r),
			IP:           audit.ClientIP(r),
			UserAgent:    r.UserAgent(),
			Action:       "admin.auth.logout",
			ResourceType: "admin_session",
			ResourceID:   id.SessionID,
			Status:       "success",
			Summary:      "Signed out of console session",
		})
	}
	s.clearSessionCookies(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) admin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var identity *auth.Identity
		usedCookie := false

		if cookie, err := r.Cookie(auth.SessionCookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
			usedCookie = true
			id, lookupErr := auth.LookupSession(r.Context(), s.Store.DB, cookie.Value)
			if errors.Is(lookupErr, auth.ErrSessionExpired) {
				s.clearSessionCookies(w, r)
				s.recordAuditFailure(r, "admin.auth", "admin_session", "", "session_expired", "Admin session cookie expired")
				fail(w, r, http.StatusUnauthorized, "session_expired", "admin session expired", nil)
				return
			}
			if lookupErr == nil && id != nil {
				identity = id
			} else {
				s.clearSessionCookies(w, r)
				s.recordAuditFailure(r, "admin.auth", "admin_session", "", "unauthorized", "Invalid admin session cookie")
				fail(w, r, http.StatusUnauthorized, "unauthorized", "invalid admin session", nil)
				return
			}
		}

		if identity == nil {
			authorization := r.Header.Get("Authorization")
			if strings.HasPrefix(authorization, "Bearer ") {
				if !auth.BreakGlassEnabled() {
					s.recordAuditFailure(r, "admin.auth", "admin", "", "break_glass_disabled", "Break-glass admin token attempt while disabled")
					fail(w, r, http.StatusForbidden, "break_glass_disabled", "break-glass admin token is disabled", nil)
					return
				}
				b, e := os.ReadFile(s.AdminToken)
				want := strings.TrimSpace(string(b))
				got := strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
				gotHash, wantHash := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
				if e != nil || want == "" || got == "" || subtle.ConstantTimeCompare(gotHash[:], wantHash[:]) != 1 {
					s.recordAuditFailure(r, "admin.auth", "admin", "", "unauthorized", "Failed admin authentication attempt")
					fail(w, r, http.StatusUnauthorized, "unauthorized", "admin token required", nil)
					return
				}
				identity = &auth.Identity{
					Subject:    "admin",
					Name:       "Break-glass Admin",
					Role:       auth.RoleAdmin,
					AuthMethod: auth.AuthMethodToken,
				}
			}
		}

		if identity == nil {
			s.recordAuditFailure(r, "admin.auth", "admin", "", "unauthorized", "Missing admin credentials")
			fail(w, r, http.StatusUnauthorized, "unauthorized", "admin authentication required", nil)
			return
		}

		if !auth.ValidRole(identity.Role) {
			s.recordAuditFailure(r, "admin.auth", "admin", identity.ActorLabel(), "forbidden", "Unknown or unauthorized role")
			fail(w, r, http.StatusForbidden, "forbidden", "unknown admin role", nil)
			return
		}

		if usedCookie && isStateChangingMethod(r.Method) {
			csrfHeader := strings.TrimSpace(r.Header.Get("X-CSRF-Token"))
			if !auth.ValidateCSRF(identity.CSRFToken, csrfHeader) {
				s.recordAuditFailure(r, "admin.csrf", "admin_session", identity.SessionID, "csrf_failed", "Missing or invalid CSRF token on state-changing request")
				fail(w, r, http.StatusForbidden, "csrf_failed", "invalid CSRF token", nil)
				return
			}
		}

		ctx := auth.WithIdentity(r.Context(), identity)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func isStateChangingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}
