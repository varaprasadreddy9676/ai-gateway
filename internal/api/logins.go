package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
	"github.com/varaprasadreddy9676/ai-gateway/internal/logins"
)

func (s *Server) startLogin(w http.ResponseWriter, r *http.Request) {
	if s.Logins == nil {
		fail(w, r, 503, "login_unavailable", "login service is unavailable", nil)
		return
	}
	accountID := chi.URLParam(r, "id")
	var session logins.Session
	err := s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		created, err := s.Logins.Start(txCtx, accountID)
		if err != nil {
			return err
		}
		session = created
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "account.login.start",
			ResourceType: "account",
			ResourceID:   accountID,
			Summary:      "Started subscription sign-in for account " + accountID,
		})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, r, 404, "not_found", "account not found", nil)
		} else {
			fail(w, r, 409, "login_failed", "could not start login", err.Error())
		}
		return
	}
	writeJSON(w, 202, map[string]any{"session": session})
}
func (s *Server) getLogin(w http.ResponseWriter, r *http.Request) {
	if s.Logins == nil {
		fail(w, r, 503, "login_unavailable", "login service is unavailable", nil)
		return
	}
	item, err := s.Logins.Get(r.Context(), chi.URLParam(r, "sid"))
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, 404, "not_found", "login session not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, item)
}
func (s *Server) loginInput(w http.ResponseWriter, r *http.Request) {
	if s.Logins == nil {
		fail(w, r, 503, "login_unavailable", "login service is unavailable", nil)
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.Logins.Input(r.Context(), chi.URLParam(r, "sid"), in.Text); err != nil {
		fail(w, r, 409, "login_input_failed", "login input was not accepted", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) cancelLogin(w http.ResponseWriter, r *http.Request) {
	if s.Logins == nil {
		fail(w, r, 503, "login_unavailable", "login service is unavailable", nil)
		return
	}
	sid := chi.URLParam(r, "sid")
	err := s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		if err := s.Logins.Cancel(txCtx, sid); err != nil {
			return err
		}
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "account.login.cancel",
			ResourceType: "account",
			ResourceID:   sid,
			Summary:      "Cancelled sign-in session " + sid,
		})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, 404, "not_found", "login session not found", nil)
	} else if err != nil {
		internalError(w, r)
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}
func (s *Server) setCredentials(w http.ResponseWriter, r *http.Request) {
	if s.Logins == nil {
		fail(w, r, 503, "login_unavailable", "login service is unavailable", nil)
		return
	}
	var in struct {
		APIKey string `json:"api_key"`
	}
	if !decode(w, r, &in) {
		return
	}
	accountID := chi.URLParam(r, "id")
	err := s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		if err := s.Logins.SetAPIKey(txCtx, accountID, in.APIKey); err != nil {
			return err
		}
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "account.credentials.set",
			ResourceType: "account",
			ResourceID:   accountID,
			Summary:      "Updated API key credentials for account " + accountID,
		})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, r, 404, "not_found", "account not found", nil)
		} else {
			fail(w, r, 400, "invalid_credentials", "credentials could not be stored", err.Error())
		}
		return
	}
	if err := s.syncModelAccount(r.Context(), accountID); err != nil {
		fail(w, r, 503, "model_sync_failed", "credential was stored but Bifrost could not be synchronized", nil)
		return
	}
	writeJSON(w, 200, map[string]string{"status": "configured"})
}
func (s *Server) deleteCredentials(w http.ResponseWriter, r *http.Request) {
	if s.Logins == nil {
		fail(w, r, 503, "login_unavailable", "login service is unavailable", nil)
		return
	}
	accountID := chi.URLParam(r, "id")
	err := s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		if err := s.Logins.Logout(txCtx, accountID); err != nil {
			return err
		}
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "account.credentials.delete",
			ResourceType: "account",
			ResourceID:   accountID,
			Summary:      "Cleared credentials for account " + accountID,
		})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, 404, "not_found", "account not found", nil)
	} else if err != nil {
		fail(w, r, 409, "logout_failed", "credentials could not be cleared", err.Error())
	} else {
		if err := s.syncModelAccount(r.Context(), accountID); err != nil {
			fail(w, r, 503, "model_sync_failed", "credentials were cleared but Bifrost could not be synchronized", nil)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
func (s *Server) testAccount(w http.ResponseWriter, r *http.Request) {
	if s.Logins == nil {
		fail(w, r, 503, "login_unavailable", "login service is unavailable", nil)
		return
	}
	accountID := chi.URLParam(r, "id")
	err := s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		if err := s.Logins.TestAccount(txCtx, accountID); err != nil {
			return err
		}
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "account.test",
			ResourceType: "account",
			ResourceID:   accountID,
			Summary:      "Queued health test for account " + accountID,
		})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, 404, "not_found", "account not found", nil)
	} else if err != nil {
		fail(w, r, 409, "health_check_failed", "account check could not run", err.Error())
	} else {
		writeJSON(w, 202, map[string]string{"status": "queued"})
	}
}
