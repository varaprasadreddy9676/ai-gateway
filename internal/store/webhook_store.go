package store

import "context"

// SetApplicationWebhook stores an application's webhook target and encrypted signing secret.
func (s *Store) SetApplicationWebhook(ctx context.Context, appID, webhookURL string, secretEnc []byte) (bool, error) {
	tag, err := s.Conn(ctx).Exec(ctx, `UPDATE applications SET webhook_url=$2, webhook_secret_enc=$3 WHERE id=$1`, appID, webhookURL, secretEnc)
	return tag.RowsAffected() > 0, err
}

// ClearApplicationWebhook removes an application's webhook target and secret.
func (s *Store) ClearApplicationWebhook(ctx context.Context, appID string) (bool, error) {
	tag, err := s.Conn(ctx).Exec(ctx, `UPDATE applications SET webhook_url=NULL, webhook_secret_enc=NULL WHERE id=$1`, appID)
	return tag.RowsAffected() > 0, err
}

// ApplicationWebhook returns the stored target and encrypted secret, if any.
func (s *Store) ApplicationWebhook(ctx context.Context, appID string) (string, []byte, error) {
	var webhookURL string
	var secret []byte
	err := s.Conn(ctx).QueryRow(ctx, `SELECT COALESCE(webhook_url,''), webhook_secret_enc FROM applications WHERE id=$1`, appID).Scan(&webhookURL, &secret)
	return webhookURL, secret, err
}
