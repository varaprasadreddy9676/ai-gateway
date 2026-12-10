package api

import (
	"context"
	"errors"
	"log"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

func (s *Server) syncModelAccount(ctx context.Context, id string) error {
	if s.ModelGW == nil {
		return nil
	}
	var a modelgw.Account
	if err := s.Store.DB.QueryRow(ctx, `SELECT id,engine,auth_method,config FROM accounts WHERE id=$1`, id).Scan(&a.ID, &a.Engine, &a.AuthMethod, &a.Config); err != nil {
		return err
	}
	if !isModelEngine(a.Engine) {
		return nil
	}
	if a.AuthMethod == "api_key" {
		if s.Logins == nil {
			err := errors.New("login service is unavailable for API key decryption")
			log.Printf("decrypt API key for account %s: %v", id, err)
			return err
		}
		key, err := s.Logins.DecryptAPIKey(ctx, id)
		if err != nil {
			log.Printf("decrypt API key for account %s: %v", id, err)
			return err
		}
		a.APIKey = string(key)
	}
	return s.ModelGW.Sync(ctx, a)
}

func (s *Server) deleteModelAccount(ctx context.Context, id string) error {
	if s.ModelGW == nil {
		return nil
	}
	var engine string
	if err := s.Store.DB.QueryRow(ctx, `SELECT engine FROM accounts WHERE id=$1`, id).Scan(&engine); err != nil {
		return err
	}
	if !isModelEngine(engine) {
		return nil
	}
	return s.ModelGW.Delete(ctx, id)
}
