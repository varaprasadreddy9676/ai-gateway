package store

import (
	"context"
	"time"
)

type LoginAccount struct {
	ID, Engine, AuthMethod, StateVolume string
}

type LoginSession struct {
	ID, AccountID, Status, Output string
	VerificationURL, UserCode     *string
	CreatedAt                     time.Time
	FinishedAt                    *time.Time
}

func (s *Store) LoginAccount(ctx context.Context, id string) (LoginAccount, error) {
	var a LoginAccount
	err := s.Conn(ctx).QueryRow(ctx, `SELECT id,engine,auth_method,state_volume FROM accounts WHERE id=$1`, id).Scan(&a.ID, &a.Engine, &a.AuthMethod, &a.StateVolume)
	return a, err
}

func (s *Store) CreateLoginSession(ctx context.Context, id, accountID string) error {
	_, err := s.Conn(ctx).Exec(ctx, `INSERT INTO login_sessions(id,account_id,status) VALUES($1,$2,'requested')`, id, accountID)
	return err
}

func (s *Store) GetLoginSession(ctx context.Context, id string) (LoginSession, error) {
	var v LoginSession
	err := s.Conn(ctx).QueryRow(ctx, `SELECT id,account_id,status,verification_url,user_code,output,created_at,finished_at FROM login_sessions WHERE id=$1`, id).Scan(&v.ID, &v.AccountID, &v.Status, &v.VerificationURL, &v.UserCode, &v.Output, &v.CreatedAt, &v.FinishedAt)
	return v, err
}

func (s *Store) SetAccountSecret(ctx context.Context, id string, secret []byte) error {
	_, err := s.Conn(ctx).Exec(ctx, `UPDATE accounts SET secret_enc=$2,health='up',health_detail='configured' WHERE id=$1`, id, secret)
	return err
}

func (s *Store) AccountSecret(ctx context.Context, id string) ([]byte, error) {
	var secret []byte
	err := s.Conn(ctx).QueryRow(ctx, `SELECT secret_enc FROM accounts WHERE id=$1`, id).Scan(&secret)
	return secret, err
}

func (s *Store) UpdateAccountHealth(ctx context.Context, id, health, detail string, expires *time.Time) error {
	_, err := s.Conn(ctx).Exec(ctx, `UPDATE accounts SET health=$2,health_detail=$3,login_expires_at=$4 WHERE id=$1`, id, health, detail, expires)
	return err
}
