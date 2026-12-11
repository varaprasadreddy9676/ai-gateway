package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/auth"
)

type rbacTier string

const (
	tierSelf            rbacTier = "self"            // viewer, operator, admin, app-owner
	tierRead            rbacTier = "read"            // viewer, operator, admin
	tierAppRead         rbacTier = "app_read"        // viewer, operator, admin, app-owner (scoped in handler)
	tierAppOwnerOperate rbacTier = "app_owner_write" // operator, admin, app-owner (scoped in handler)
	tierOperate         rbacTier = "operate"         // operator, admin
	tierAdmin           rbacTier = "admin"           // admin only
)

func requireTier(tier rbacTier) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := auth.IdentityFrom(r.Context())
			if !ok {
				fail(w, r, http.StatusUnauthorized, "unauthorized", "authentication required", nil)
				return
			}
			if !roleAllowedForTier(id.Role, tier) {
				fail(w, r, http.StatusForbidden, "forbidden", "insufficient permissions for role "+id.Role, nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func roleAllowedForTier(role string, tier rbacTier) bool {
	switch tier {
	case tierSelf:
		return auth.ValidRole(role)
	case tierRead:
		return role == auth.RoleViewer || role == auth.RoleOperator || role == auth.RoleAdmin
	case tierAppRead:
		return auth.ValidRole(role)
	case tierAppOwnerOperate:
		return role == auth.RoleOperator || role == auth.RoleAdmin || role == auth.RoleAppOwner
	case tierOperate:
		return role == auth.RoleOperator || role == auth.RoleAdmin
	case tierAdmin:
		return role == auth.RoleAdmin
	default:
		return false
	}
}

// checkAppAccess verifies that if the caller is app-owner, they have access to appID.
func checkAppAccess(w http.ResponseWriter, r *http.Request, appID string) bool {
	id, ok := auth.IdentityFrom(r.Context())
	if !ok {
		fail(w, r, http.StatusUnauthorized, "unauthorized", "authentication required", nil)
		return false
	}
	if id.Role != auth.RoleAppOwner {
		return true
	}
	if !id.CanAccessApp(appID) {
		fail(w, r, http.StatusForbidden, "forbidden", "access denied for application", nil)
		return false
	}
	return true
}

func resolveAppOwnerFilter(w http.ResponseWriter, r *http.Request, requestedApp string) (string, bool) {
	id, ok := auth.IdentityFrom(r.Context())
	if !ok || id.Role != auth.RoleAppOwner {
		return requestedApp, true
	}
	if requestedApp != "" {
		if !id.CanAccessApp(requestedApp) {
			fail(w, r, http.StatusForbidden, "forbidden", "access denied for application", nil)
			return "", false
		}
		return requestedApp, true
	}
	if len(id.AppIDs) == 0 {
		fail(w, r, http.StatusForbidden, "forbidden", "no applications assigned to this account", nil)
		return "", false
	}
	// Default scope to first owned app if none passed and caller is app-owner with one app,
	// or callers can check AppIDs directly.
	if len(id.AppIDs) == 1 {
		return id.AppIDs[0], true
	}
	return "", true
}

func isAdminRole(r *http.Request) bool {
	id, ok := auth.IdentityFrom(r.Context())
	return ok && id.Role == auth.RoleAdmin
}

func appIDParamAllowed(w http.ResponseWriter, r *http.Request) (string, bool) {
	appID := chi.URLParam(r, "id")
	if !checkAppAccess(w, r, appID) {
		return "", false
	}
	return appID, true
}
