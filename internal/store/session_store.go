package store

import (
	"context"
	"time"
)

// AdminSession is the administrator view of a CLI conversation session.
type AdminSession struct {
	ID                string     `json:"id"`
	ApplicationID     string     `json:"application_id"`
	Application       string     `json:"application"`
	Profile           string     `json:"profile"`
	Engine            string     `json:"engine"`
	AccountID         *string    `json:"account_id,omitempty"`
	Account           *string    `json:"account,omitempty"`
	AgentSessionID    *string    `json:"agent_session_id,omitempty"`
	Workspace         string     `json:"workspace,omitempty"`
	WorkspaceWritable bool       `json:"workspace_writable,omitempty"`
	WorkspaceCopy     bool       `json:"workspace_copy,omitempty"`
	BusyTaskID        *string    `json:"busy_task_id,omitempty"`
	DeleteRequested   bool       `json:"delete_requested"`
	CreatedAt         time.Time  `json:"created_at"`
	LastUsedAt        *time.Time `json:"last_used_at,omitempty"`
}

// AdminSessions lists sessions across applications, newest activity first.
func (s *Store) AdminSessions(ctx context.Context, application string, limit, offset int) ([]AdminSession, error) {
	rows, err := s.DB.Query(ctx, `SELECT s.id, COALESCE(s.application_id,''), COALESCE(a.name,''), s.profile, s.engine,
			s.account_id, ac.name, s.agent_session_id, COALESCE(s.workspace,''), s.workspace_writable, s.workspace_copy, s.busy_task_id, s.delete_requested, s.created_at, s.last_used_at
		FROM sessions s
		LEFT JOIN applications a ON a.id = s.application_id
		LEFT JOIN accounts ac ON ac.id = s.account_id
		WHERE ($1 = '' OR s.application_id = $1)
		ORDER BY s.last_used_at DESC NULLS LAST, s.created_at DESC
		LIMIT $2 OFFSET $3`, application, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminSession{}
	for rows.Next() {
		var v AdminSession
		if err := rows.Scan(&v.ID, &v.ApplicationID, &v.Application, &v.Profile, &v.Engine,
			&v.AccountID, &v.Account, &v.AgentSessionID, &v.Workspace, &v.WorkspaceWritable, &v.WorkspaceCopy, &v.BusyTaskID, &v.DeleteRequested, &v.CreatedAt, &v.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// RequestSessionDeletion marks an idle session for removal by the worker, which deletes its
// volume. It reports false when the session is missing, already queued, or still busy.
func (s *Store) RequestSessionDeletion(ctx context.Context, id string) (bool, error) {
	var busy bool
	if err := s.DB.QueryRow(ctx, `SELECT COALESCE(busy_task_id,'') <> '' OR EXISTS(
		SELECT 1 FROM tasks t WHERE t.session_id = sessions.id AND t.status IN ('queued','running'))
		FROM sessions WHERE id=$1`, id).Scan(&busy); err != nil {
		return false, err
	}
	if busy {
		return false, nil
	}
	tag, err := s.DB.Exec(ctx, `UPDATE sessions SET delete_requested=true WHERE id=$1 AND NOT delete_requested`, id)
	return tag.RowsAffected() > 0, err
}
