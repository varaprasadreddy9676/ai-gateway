// Package files stores application inputs and task artifacts in a local
// content-addressed directory. PostgreSQL is the source of ownership metadata.
package files

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const DefaultFileLimit int64 = 25 << 20
const DefaultTaskInputLimit int64 = 200 << 20
const DefaultRetention = 7 * 24 * time.Hour
const DefaultAppUploadQuota int64 = 1 << 30
const DefaultArtifactCount = 100
const DefaultArtifactBytes int64 = 100 << 20

var (
	ErrNotFound          = errors.New("file not found")
	ErrTooLarge          = errors.New("file exceeds configured size limit")
	ErrTaskInputTooLarge = errors.New("task input files exceed configured size limit")
	ErrQuotaExceeded     = errors.New("application upload quota exceeded")
)

type Metadata struct {
	ID            string    `json:"id"`
	ApplicationID string    `json:"application_id,omitempty"`
	TaskID        *string   `json:"task_id,omitempty"`
	Kind          string    `json:"kind,omitempty"`
	Name          string    `json:"name"`
	Size          int64     `json:"size"`
	SHA256        string    `json:"sha256,omitempty"`
	ContentType   string    `json:"content_type,omitempty"`
	CreatedAt     time.Time `json:"created_at,omitempty"`
	ExpiresAt     time.Time `json:"expires_at,omitempty"`
}

type Config struct {
	Dir               string
	MaxFileBytes      int64
	MaxTaskInputBytes int64
	Retention         time.Duration
	UploadQuotaBytes  int64
	ArtifactMaxCount  int
	ArtifactMaxBytes  int64
}

// ErrContentUnavailable means a file's stored bytes are missing or no longer match its digest.
var ErrContentUnavailable = errors.New("file content is unavailable")

func verifyBlob(path, digest string) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return ErrContentUnavailable
	}
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != digest {
		return ErrContentUnavailable
	}
	return nil
}

// ConfigFromEnv reads the file settings. The API server and the worker must agree on them.
func ConfigFromEnv() Config {
	number := func(key string) int64 {
		n, err := strconv.ParseInt(os.Getenv(key), 10, 64)
		if err != nil || n <= 0 {
			return 0
		}
		return n
	}
	cfg := Config{
		Dir:               os.Getenv("GW_FILES_DIR"),
		UploadQuotaBytes:  number("GW_FILE_APP_QUOTA_BYTES"),
		MaxFileBytes:      number("GW_FILE_MAX_BYTES"),
		MaxTaskInputBytes: number("GW_TASK_FILES_MAX_BYTES"),
		ArtifactMaxCount:  int(number("GW_TASK_ARTIFACT_MAX_COUNT")),
		ArtifactMaxBytes:  number("GW_TASK_ARTIFACT_MAX_BYTES"),
	}
	if d, err := time.ParseDuration(os.Getenv("GW_FILE_RETENTION")); err == nil && d > 0 {
		cfg.Retention = d
	}
	return cfg
}

type Store struct {
	db  *pgxpool.Pool
	cfg Config
}

func New(db *pgxpool.Pool, cfg Config) (*Store, error) {
	if db == nil {
		return nil, errors.New("files: database is required")
	}
	if cfg.Dir == "" {
		cfg.Dir = "/data/files"
	}
	if cfg.MaxFileBytes <= 0 {
		cfg.MaxFileBytes = DefaultFileLimit
	}
	if cfg.MaxTaskInputBytes <= 0 {
		cfg.MaxTaskInputBytes = DefaultTaskInputLimit
	}
	if cfg.Retention <= 0 {
		cfg.Retention = DefaultRetention
	}
	if cfg.UploadQuotaBytes <= 0 {
		cfg.UploadQuotaBytes = DefaultAppUploadQuota
	}
	if cfg.ArtifactMaxCount <= 0 {
		cfg.ArtifactMaxCount = DefaultArtifactCount
	}
	if cfg.ArtifactMaxBytes <= 0 {
		cfg.ArtifactMaxBytes = DefaultArtifactBytes
	}
	if err := os.MkdirAll(cfg.Dir, 0700); err != nil {
		return nil, err
	}
	return &Store{db: db, cfg: cfg}, nil
}

func (s *Store) MaxFileBytes() int64      { return s.cfg.MaxFileBytes }
func (s *Store) MaxTaskInputBytes() int64 { return s.cfg.MaxTaskInputBytes }

func (s *Store) Save(ctx context.Context, appID, taskID, kind, name, contentType string, src io.Reader) (Metadata, error) {
	if kind != "input" && kind != "artifact" {
		return Metadata{}, fmt.Errorf("invalid file kind")
	}
	if kind == "artifact" && taskID == "" {
		return Metadata{}, fmt.Errorf("artifact task id is required")
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	name = SafeName(name)
	if name == "" {
		name = "file"
	}
	staging, err := os.CreateTemp(s.cfg.Dir, ".upload-*")
	if err != nil {
		return Metadata{}, err
	}
	stage := staging.Name()
	defer os.Remove(stage)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(staging, h), io.LimitReader(src, s.cfg.MaxFileBytes+1))
	if err != nil {
		staging.Close()
		return Metadata{}, err
	}
	if n > s.cfg.MaxFileBytes {
		staging.Close()
		return Metadata{}, ErrTooLarge
	}
	if err = staging.Sync(); err != nil {
		staging.Close()
		return Metadata{}, err
	}
	if err = staging.Close(); err != nil {
		return Metadata{}, err
	}
	digest := hex.EncodeToString(h.Sum(nil))
	blob := s.blobPath(digest)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Metadata{}, err
	}
	defer tx.Rollback(ctx)
	if kind == "input" {
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('files-app:' || $1))`, appID); err != nil {
			return Metadata{}, err
		}
		var used int64
		if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(size),0) FROM files WHERE application_id=$1 AND kind='input'`, appID).Scan(&used); err != nil {
			return Metadata{}, err
		}
		if used+n > s.cfg.UploadQuotaBytes {
			return Metadata{}, ErrQuotaExceeded
		}
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, digest); err != nil {
		return Metadata{}, err
	}
	// Cleanup removes empty shard directories under the same lock. Hold it while
	// recreating the shard and installing the blob so cleanup cannot remove the
	// directory between MkdirAll and Rename.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "files-shard:"+digest[:2]); err != nil {
		return Metadata{}, err
	}
	if err = os.MkdirAll(filepath.Dir(blob), 0700); err != nil {
		return Metadata{}, err
	}
	if _, err = os.Stat(blob); errors.Is(err, os.ErrNotExist) {
		if err = os.Rename(stage, blob); err != nil {
			// Another upload can install the same digest between Stat and Rename.
			if _, statErr := os.Stat(blob); statErr != nil {
				return Metadata{}, err
			}
		}
	} else if err != nil {
		return Metadata{}, err
	}
	if err = s.matchRootOwner(filepath.Dir(blob), blob); err != nil {
		return Metadata{}, err
	}
	id, err := newID()
	if err != nil {
		return Metadata{}, err
	}
	var task any
	if taskID != "" {
		task = taskID
	}
	var m Metadata
	err = tx.QueryRow(ctx, `INSERT INTO files(id,application_id,task_id,kind,name,size,sha256,content_type,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,now()+$9::interval)
		RETURNING id,application_id,task_id,kind,name,size,sha256,content_type,created_at,expires_at`,
		id, appID, task, kind, name, n, digest, contentType, fmt.Sprintf("%f seconds", s.cfg.Retention.Seconds())).Scan(
		&m.ID, &m.ApplicationID, &m.TaskID, &m.Kind, &m.Name, &m.Size, &m.SHA256, &m.ContentType, &m.CreatedAt, &m.ExpiresAt)
	if err != nil {
		return Metadata{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Metadata{}, err
	}
	return m, nil
}

func (s *Store) Get(ctx context.Context, appID, id string) (Metadata, string, error) {
	var m Metadata
	err := s.db.QueryRow(ctx, `SELECT id,application_id,task_id,kind,name,size,sha256,content_type,created_at,expires_at FROM files WHERE id=$1 AND application_id=$2`, id, appID).Scan(
		&m.ID, &m.ApplicationID, &m.TaskID, &m.Kind, &m.Name, &m.Size, &m.SHA256, &m.ContentType, &m.CreatedAt, &m.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Metadata{}, "", ErrNotFound
	}
	if err != nil {
		return Metadata{}, "", err
	}
	return m, s.blobPath(m.SHA256), nil
}

// Live is Get for serving or using a file: an expired file is gone even before cleanup removes it.
func (s *Store) Live(ctx context.Context, appID, id string) (Metadata, string, error) {
	m, path, err := s.Get(ctx, appID, id)
	if err != nil {
		return m, path, err
	}
	var override *int
	if err := s.db.QueryRow(ctx, `SELECT file_retention_hours FROM applications WHERE id=$1`, appID).Scan(&override); err == nil {
		if override != nil {
			if *override == 0 {
				return m, path, nil // keep forever
			}
			if !m.CreatedAt.Add(time.Duration(*override) * time.Hour).After(time.Now()) {
				return Metadata{}, "", ErrNotFound
			}
			return m, path, nil
		}
	}
	if !m.ExpiresAt.After(time.Now()) {
		return Metadata{}, "", ErrNotFound
	}
	return m, path, nil
}

func (s *Store) Delete(ctx context.Context, appID, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM files WHERE id=$1 AND application_id=$2`, id, appID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Resolve verifies that every id belongs to appID and returns the corresponding
// local paths in request order. Duplicate ids are preserved in the result but
// count only once toward the combined size limit.
func (s *Store) Resolve(ctx context.Context, appID string, ids []string) ([]string, error) {
	paths := make([]string, 0, len(ids))
	seen := map[string]bool{}
	var total int64
	for _, id := range ids {
		m, path, err := s.Live(ctx, appID, id)
		if err != nil {
			return nil, err
		}
		if m.Kind != "input" {
			return nil, ErrNotFound
		}
		if !seen[id] {
			seen[id] = true
			total += m.Size
			if total > s.cfg.MaxTaskInputBytes {
				return nil, ErrTaskInputTooLarge
			}
		}
		if err := verifyBlob(path, m.SHA256); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// SaveArtifacts stores regular files under dir. Symlinks and other special
// filesystem entries are rejected; nested paths are flattened to safe names.
func (s *Store) SaveArtifacts(ctx context.Context, appID, taskID, dir string) ([]Metadata, error) {
	return s.SaveArtifactsLimited(ctx, appID, taskID, dir, s.cfg.ArtifactMaxCount, s.cfg.ArtifactMaxBytes)
}

func (s *Store) SaveArtifactsLimited(ctx context.Context, appID, taskID, dir string, maxCount int, maxBytes int64) ([]Metadata, error) {
	if maxCount <= 0 {
		maxCount = s.cfg.ArtifactMaxCount
	}
	if maxBytes <= 0 {
		maxBytes = s.cfg.ArtifactMaxBytes
	}
	var owned bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND application_id=$2)`, taskID, appID).Scan(&owned); err != nil {
		return nil, err
	}
	if !owned {
		return nil, ErrNotFound
	}
	var paths []string
	var totalBytes int64
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == dir {
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink artifact refused: %s", path)
		}
		if entry.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("non-regular artifact refused: %s", path)
		}
		if len(paths) >= maxCount || totalBytes+info.Size() > maxBytes {
			return filepath.SkipAll
		}
		totalBytes += info.Size()
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	var out []Metadata
	for _, path := range paths {
		before, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if before.Mode()&os.ModeSymlink != 0 || !before.Mode().IsRegular() {
			return nil, fmt.Errorf("non-regular artifact refused: %s", path)
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		after, err := f.Stat()
		if err != nil || !os.SameFile(before, after) {
			f.Close()
			return nil, fmt.Errorf("artifact changed during capture: %s", path)
		}
		name := filepath.ToSlash(strings.TrimPrefix(path, dir+string(filepath.Separator)))
		ct := mime.TypeByExtension(filepath.Ext(name))
		if ct == "" {
			ct = "application/octet-stream"
		}
		m, err := s.Save(ctx, appID, taskID, "artifact", name, ct, f)
		closeErr := f.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		out = append(out, m)
	}
	return out, nil
}

func (s *Store) ListArtifacts(ctx context.Context, appID, taskID string) ([]Metadata, error) {
	rows, err := s.db.Query(ctx, `SELECT f.id,f.application_id,f.task_id,f.kind,f.name,f.size,f.sha256,f.content_type,f.created_at,f.expires_at
		FROM files f JOIN tasks t ON t.id=f.task_id WHERE f.application_id=$1 AND t.application_id=$1 AND f.task_id=$2 AND f.kind='artifact' ORDER BY f.created_at,f.id`, appID, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Metadata{}
	for rows.Next() {
		var m Metadata
		if err := rows.Scan(&m.ID, &m.ApplicationID, &m.TaskID, &m.Kind, &m.Name, &m.Size, &m.SHA256, &m.ContentType, &m.CreatedAt, &m.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Cleanup removes expired metadata then blobs with no remaining metadata refs.
func (s *Store) Cleanup(ctx context.Context, now time.Time) error {
	// A per-app file retention overrides the global default for both existing and new files.
	// A zero override keeps the app's files forever. NULL inherits the stored global expiry.
	if _, err := s.db.Exec(ctx, `DELETE FROM files f USING applications a
		WHERE f.application_id=a.id AND (
			(a.file_retention_hours IS NOT NULL AND a.file_retention_hours > 0
			 AND f.created_at + make_interval(hours => a.file_retention_hours) <= $1)
			OR (a.file_retention_hours IS NULL AND f.expires_at <= $1)
		)`, now); err != nil {
		return err
	}
	root := s.cfg.Dir
	var shardDirs []string
	if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			// Another cleanup pass may have removed a shard after WalkDir read
			// its parent. Treat that as already-cleaned work.
			if path != root && errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if path == root {
			return nil
		}
		if entry.IsDir() {
			shardDirs = append(shardDirs, path)
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".upload-") {
			info, err := entry.Info()
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if time.Since(info.ModTime()) > time.Hour {
				if err = os.Remove(path); errors.Is(err, os.ErrNotExist) {
					return nil
				}
				return err
			}
			return nil
		}
		parent := filepath.Base(filepath.Dir(path))
		digest := parent + entry.Name()
		if len(parent) != 2 || len(digest) != 64 {
			return nil
		}
		tx, err := s.db.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, digest); err != nil {
			return err
		}
		var referenced bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM files WHERE sha256=$1)`, digest).Scan(&referenced); err != nil {
			return err
		}
		if !referenced {
			if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return tx.Commit(ctx)
	}); err != nil {
		return err
	}
	// Remove empty shard directories only after the walk has finished. Save
	// takes the matching shard lock before creating a directory, so a concurrent
	// upload cannot lose its parent between directory creation and blob install.
	for i := len(shardDirs) - 1; i >= 0; i-- {
		path := shardDirs[i]
		shard := filepath.Base(path)
		if filepath.Dir(path) != root || len(shard) != 2 {
			continue
		}
		tx, err := s.db.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "files-shard:"+shard); err != nil {
			_ = tx.Rollback(ctx)
			return err
		}
		err = os.Remove(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, syscall.EEXIST) {
			_ = tx.Rollback(ctx)
			return err
		}
		if err = tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) blobPath(digest string) string {
	return filepath.Join(s.cfg.Dir, digest[:2], digest[2:])
}
func SafeName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	if name == "." || name == ".." {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		if unicode.IsControl(r) || r == '/' || r == '\\' {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// DetectContentType returns a stable MIME type using the bytes rather than the
// client supplied filename.
func DetectContentType(prefix []byte) string { return http.DetectContentType(prefix) }

// Open returns a read-only handle for a metadata record.
func (s *Store) Open(ctx context.Context, appID, id string) (Metadata, *os.File, error) {
	m, path, err := s.Live(ctx, appID, id)
	if err != nil {
		return Metadata{}, nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return Metadata{}, nil, err
	}
	return m, f, nil
}

// EnsureBlobPresent reports missing content as an error rather than returning a
// path that the worker cannot use.
func (s *Store) EnsureBlobPresent(path string) error { _, err := os.Stat(path); return err }

// matchRootOwner gives paths the owner of the storage root. The worker runs as root and the API
// server as uid 1000; both share this directory, so blobs written by either must stay readable
// by the other.
func (s *Store) matchRootOwner(paths ...string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	info, err := os.Stat(s.cfg.Dir)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	for _, p := range paths {
		if err := os.Lchown(p, int(st.Uid), int(st.Gid)); err != nil {
			return err
		}
	}
	return nil
}
