package sessions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	containertypes "github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("session not found")
var ErrDeleteQueued = errors.New("session volume removal queued for worker")

type Service struct {
	DB        *pgxpool.Pool
	Docker    *client.Client
	Image     string
	Retention time.Duration
}

type Session struct {
	ID                string     `json:"id"`
	Profile           string     `json:"profile"`
	Engine            string     `json:"engine"`
	AccountID         *string    `json:"account_id,omitempty"`
	AgentSessionID    *string    `json:"agent_session_id,omitempty"`
	Workspace         string     `json:"workspace,omitempty"`
	WorkspaceWritable bool       `json:"workspace_writable,omitempty"`
	WorkspaceCopy     bool       `json:"workspace_copy,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	LastUsedAt        *time.Time `json:"last_used_at,omitempty"`
}

// Options pins the working directory a conversation runs over. Later turns inherit it.
type Options struct {
	Workspace         string
	WorkspaceWritable bool
	WorkspaceCopy     bool
}

func New(db *pgxpool.Pool, docker *client.Client) *Service {
	retention := 7 * 24 * time.Hour
	if raw := os.Getenv("GW_SESSION_RETENTION"); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			retention = d
		}
	}
	return &Service{DB: db, Docker: docker, Image: os.Getenv("GW_RUNNER_IMAGE"), Retention: retention}
}

func (s *Service) Create(ctx context.Context, app, profile, id string, opts Options) (Session, error) {
	var exists bool
	if err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM profiles WHERE name=$1)`, profile).Scan(&exists); err != nil {
		return Session{}, err
	}
	if !exists {
		return Session{}, pgx.ErrNoRows
	}
	vol := "gw-ses-" + id
	if s.Docker != nil {
		if _, err := s.Docker.VolumeCreate(ctx, volume.CreateOptions{Name: vol, Labels: map[string]string{"gw.session": id}}); err != nil {
			return Session{}, err
		}
		if err := s.prepareVolume(ctx, vol); err != nil {
			_ = s.Docker.VolumeRemove(context.Background(), vol, true)
			return Session{}, err
		}
	}
	_, err := s.DB.Exec(ctx, `INSERT INTO sessions(id,application_id,profile,engine,volume,last_used_at,workspace,workspace_writable,workspace_copy)
		VALUES($1,$2,$3,'',$4,now(),NULLIF($5,''),$6,$7)`, id, app, profile, vol, opts.Workspace, opts.WorkspaceWritable, opts.WorkspaceCopy)
	if err != nil {
		if s.Docker != nil {
			_ = s.Docker.VolumeRemove(context.Background(), vol, true)
		}
		return Session{}, err
	}
	return s.Get(ctx, app, id)
}

func (s *Service) Get(ctx context.Context, app, id string) (Session, error) {
	var v Session
	err := s.DB.QueryRow(ctx, `SELECT id,profile,engine,account_id,agent_session_id,COALESCE(workspace,''),workspace_writable,workspace_copy,created_at,last_used_at
		FROM sessions WHERE id=$1 AND application_id=$2 AND NOT delete_requested`, id, app).
		Scan(&v.ID, &v.Profile, &v.Engine, &v.AccountID, &v.AgentSessionID, &v.Workspace, &v.WorkspaceWritable, &v.WorkspaceCopy, &v.CreatedAt, &v.LastUsedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	return v, err
}

func (s *Service) Delete(ctx context.Context, app, id string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var vol string
	err = tx.QueryRow(ctx, `SELECT COALESCE(volume,'') FROM sessions WHERE id=$1 AND application_id=$2 AND NOT delete_requested AND busy_task_id IS NULL AND NOT EXISTS(SELECT 1 FROM tasks WHERE session_id=$1 AND status IN ('queued','running')) FOR UPDATE`, id, app).Scan(&vol)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if s.Docker == nil {
		if _, err = tx.Exec(ctx, `UPDATE sessions SET delete_requested=true WHERE id=$1`, id); err != nil {
			return err
		}
		if err = tx.Commit(ctx); err != nil {
			return err
		}
		return ErrDeleteQueued
	}
	if vol != "" {
		if err = s.Docker.VolumeRemove(ctx, vol, true); err != nil && !errdefs.IsNotFound(err) {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM sessions WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) Cleanup(ctx context.Context) (int, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id,COALESCE(volume,'') FROM sessions WHERE busy_task_id IS NULL AND (delete_requested OR last_used_at < now()-($1 * interval '1 second')) AND NOT EXISTS(SELECT 1 FROM tasks WHERE session_id=sessions.id AND status IN ('queued','running')) FOR UPDATE SKIP LOCKED`, s.Retention.Seconds())
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type expired struct{ id, volume string }
	var expiredSessions []expired
	for rows.Next() {
		var v expired
		if err = rows.Scan(&v.id, &v.volume); err != nil {
			return 0, err
		}
		expiredSessions = append(expiredSessions, v)
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	for _, v := range expiredSessions {
		if v.volume != "" && s.Docker != nil {
			if err = s.Docker.VolumeRemove(ctx, v.volume, true); err != nil && !errdefs.IsNotFound(err) {
				return 0, err
			}
		}
		if _, err = tx.Exec(ctx, `DELETE FROM sessions WHERE id=$1`, v.id); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(expiredSessions), nil
}

func (s *Service) prepareVolume(ctx context.Context, name string) error {
	image := s.Image
	if image == "" {
		image = "gw-fakecli:test"
	}
	config := &containertypes.Config{Image: image, Cmd: []string{"sh", "-c", "mkdir -p /state && chown -R 1000:1000 /state"}, User: "0:0"}
	memory := int64(2 << 30)
	if n, parseErr := strconv.ParseInt(os.Getenv("GW_TASK_MEMORY"), 10, 64); parseErr == nil && n > 0 {
		memory = n
	}
	pids := int64(64)
	host := &containertypes.HostConfig{ReadonlyRootfs: true, SecurityOpt: []string{"no-new-privileges:true"}, Resources: containertypes.Resources{Memory: memory, PidsLimit: &pids}, NetworkMode: "none", CapDrop: []string{"ALL"}, CapAdd: []string{"CHOWN", "DAC_READ_SEARCH"}, LogConfig: containertypes.LogConfig{Type: "none"}, Tmpfs: map[string]string{"/tmp": "rw,noexec,nosuid,nodev,size=67108864"}, Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: name, Target: "/state"}}}
	c, err := s.Docker.ContainerCreate(ctx, config, host, nil, nil, "")
	if err != nil {
		return err
	}
	if err = s.Docker.ContainerStart(ctx, c.ID, containertypes.StartOptions{}); err != nil {
		return err
	}
	wait, errs := s.Docker.ContainerWait(ctx, c.ID, containertypes.WaitConditionNotRunning)
	select {
	case e := <-errs:
		err = e
	case status := <-wait:
		if status.Error != nil {
			err = errors.New(status.Error.Message)
		} else if status.StatusCode != 0 {
			err = fmt.Errorf("volume preparation exited %d", status.StatusCode)
		}
	case <-ctx.Done():
		err = ctx.Err()
	}
	_ = s.Docker.ContainerRemove(context.Background(), c.ID, containertypes.RemoveOptions{Force: true})
	return err
}
