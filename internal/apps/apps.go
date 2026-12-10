package apps

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

var ErrInvalid = errors.New("invalid application")

type CreatedKey struct{ ID, Key, Prefix string }

func Create(ctx context.Context, s *store.Store, app store.Application) error {
	if app.Name == "" {
		return ErrInvalid
	}
	return s.CreateApplication(ctx, app)
}
func Update(ctx context.Context, s *store.Store, app store.Application) (bool, error) {
	if app.Name == "" {
		return false, ErrInvalid
	}
	return s.UpdateApplication(ctx, app)
}

func CreateKey(ctx context.Context, s *store.Store, app string) (CreatedKey, error) {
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
	if err = s.CreateAppKey(ctx, id, app, prefix, sum[:]); err != nil {
		return CreatedKey{}, err
	}
	return CreatedKey{ID: id, Key: key, Prefix: prefix}, nil
}
