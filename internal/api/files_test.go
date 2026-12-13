package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	filedata "github.com/varaprasadreddy9676/ai-gateway/internal/files"
)

func testAppKey(t *testing.T) (string, string) {
	t.Helper()
	app, key := randomID(), "gwk_"+randomSecret()
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO applications(id,name) VALUES($1,$2)`, app, "files-test-"+app); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(key))
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO app_keys(id,application_id,prefix,key_hash) VALUES($1,$2,$3,$4)`, randomID(), app, key[:12], sum[:]); err != nil {
		t.Fatal(err)
	}
	return app, key
}

func fileRequest(t *testing.T, ts *httptest.Server, method, path, key string, body io.Reader, contentType string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, ts.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func multipartFile(t *testing.T, name string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	buf := new(bytes.Buffer)
	mw := multipart.NewWriter(buf)
	part, err := mw.CreateFormFile("files", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = mw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf, mw.FormDataContentType()
}

func TestUploadDownloadOwnApplicationOnly(t *testing.T) {
	ts, admin := testServer(t)
	_ = admin
	dir := t.TempDir()
	t.Setenv("GW_FILES_DIR", dir)
	app, key := testAppKey(t)
	_, otherKey := testAppKey(t)
	body, ct := multipartFile(t, "../../secret.txt", []byte("hello file"))
	resp := fileRequest(t, ts, http.MethodPost, "/v1/files", key, body, ct)
	defer resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("upload status %d", resp.StatusCode)
	}
	var got []uploadedFile
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "secret.txt" {
		t.Fatalf("upload response %#v", got)
	}
	resp = fileRequest(t, ts, http.MethodGet, "/v1/files/"+got[0].ID+"/content", key, nil, "")
	content, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || string(content) != "hello file" {
		t.Fatalf("download status=%d content=%q err=%v", resp.StatusCode, content, err)
	}
	resp = fileRequest(t, ts, http.MethodGet, "/v1/files/"+got[0].ID, otherKey, nil, "")
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("other application read status %d (owner %s)", resp.StatusCode, app)
	}
	resp = fileRequest(t, ts, http.MethodDelete, "/v1/files/"+got[0].ID, otherKey, nil, "")
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("other application delete status %d", resp.StatusCode)
	}
}

func TestSizeLimits(t *testing.T) {
	ts, _ := testServer(t)
	dir := t.TempDir()
	t.Setenv("GW_FILES_DIR", dir)
	t.Setenv("GW_FILE_MAX_BYTES", "4")
	_, key := testAppKey(t)
	body, ct := multipartFile(t, "large.txt", []byte("12345"))
	resp := fileRequest(t, ts, http.MethodPost, "/v1/files", key, body, ct)
	resp.Body.Close()
	if resp.StatusCode != 413 {
		t.Fatalf("oversize upload status %d", resp.StatusCode)
	}
	fs, err := filedata.New(apiTestStore.DB, filedata.Config{Dir: dir, MaxFileBytes: 100, MaxTaskInputBytes: 4})
	if err != nil {
		t.Fatal(err)
	}
	app, _ := testAppKey(t)
	first, err := fs.Save(context.Background(), app, "", "input", "a", "text/plain", bytes.NewReader([]byte("abc")))
	if err != nil {
		t.Fatal(err)
	}
	paths, err := fs.Resolve(context.Background(), app, []string{first.ID, first.ID})
	if err != nil || len(paths) != 2 {
		t.Fatalf("duplicate file resolution paths=%v err=%v", paths, err)
	}
	second, err := fs.Save(context.Background(), app, "", "input", "b", "text/plain", bytes.NewReader([]byte("de")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fs.Resolve(context.Background(), app, []string{first.ID, second.ID}); !errors.Is(err, filedata.ErrTaskInputTooLarge) {
		t.Fatalf("combined task input limit error=%v", err)
	}
}

func TestUploadQuotaExceeded(t *testing.T) {
	ts, _ := testServer(t)
	t.Setenv("GW_FILES_DIR", t.TempDir())
	t.Setenv("GW_FILE_APP_QUOTA_BYTES", "4")
	_, key := testAppKey(t)
	body, ct := multipartFile(t, "first.txt", []byte("123"))
	resp := fileRequest(t, ts, http.MethodPost, "/v1/files", key, body, ct)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("first upload status %d", resp.StatusCode)
	}
	body, ct = multipartFile(t, "second.txt", []byte("45"))
	resp = fileRequest(t, ts, http.MethodPost, "/v1/files", key, body, ct)
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusRequestEntityTooLarge || !bytes.Contains(data, []byte("quota_exceeded")) {
		t.Fatalf("quota response status=%d body=%s", resp.StatusCode, data)
	}
}

func TestEventStreamEndsAfterTerminalEvent(t *testing.T) {
	ts, _ := testServer(t)
	app, key := testAppKey(t)
	taskID := randomID()
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO tasks(id,application_id,profile,status,input,finished_at) VALUES($1,$2,'default','succeeded','{}',now())`, taskID, app); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO task_events(task_id,type,data) VALUES($1,'result','{"text":"done"}')`, taskID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/tasks/"+taskID+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatalf("event stream did not close: %v", err)
	}
	body, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr != nil {
		t.Fatalf("read event stream: %v", readErr)
	}
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("event: result")) {
		t.Fatalf("event response status=%d body=%q", resp.StatusCode, body)
	}
}

func TestArtifactsSaved(t *testing.T) {
	ts, _ := testServer(t)
	_ = ts
	t.Setenv("GW_FILES_DIR", t.TempDir())
	app, _ := testAppKey(t)
	taskID := randomID()
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO profiles(id,name,kind) VALUES($1,$2,'agent')`, randomID(), "files-"+taskID); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO tasks(id,application_id,profile,status,input) VALUES($1,$2,$3,'succeeded','{}')`, taskID, app, "files-"+taskID); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "result.txt"), []byte("artifact"), 0600); err != nil {
		t.Fatal(err)
	}
	fs, err := filedata.New(apiTestStore.DB, filedata.Config{Dir: os.Getenv("GW_FILES_DIR")})
	if err != nil {
		t.Fatal(err)
	}
	items, err := fs.SaveArtifacts(context.Background(), app, taskID, dir)
	if err != nil || len(items) != 1 {
		t.Fatalf("SaveArtifacts items=%v err=%v", items, err)
	}
	m, f, err := fs.Open(context.Background(), app, items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if m.Kind != "artifact" || string(b) != "artifact" {
		t.Fatalf("artifact metadata=%+v content=%q", m, b)
	}
	if err := os.Symlink(filepath.Join(dir, "result.txt"), filepath.Join(dir, "linked.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := fs.SaveArtifacts(context.Background(), app, taskID, dir); err == nil {
		t.Fatal("symlink artifact accepted")
	}
}

func TestCleanupRemovesExpired(t *testing.T) {
	_, _ = testServer(t)
	t.Setenv("GW_FILES_DIR", t.TempDir())
	app, _ := testAppKey(t)
	fs, err := filedata.New(apiTestStore.DB, filedata.Config{Dir: os.Getenv("GW_FILES_DIR")})
	if err != nil {
		t.Fatal(err)
	}
	m, err := fs.Save(context.Background(), app, "", "input", "expire.txt", "text/plain", bytes.NewReader([]byte("expired")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE files SET expires_at=now()-interval '1 second' WHERE id=$1`, m.ID); err != nil {
		t.Fatal(err)
	}
	_, path, err := fs.Get(context.Background(), app, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = fs.Cleanup(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err = fs.Get(context.Background(), app, m.ID); err == nil {
		t.Fatal("expired metadata remains")
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expired blob remains at %s: %v", path, err)
	}
}

func TestCleanupConcurrentWithUploadsKeepsBlobs(t *testing.T) {
	_, _ = testServer(t)
	t.Setenv("GW_FILES_DIR", t.TempDir())
	app, _ := testAppKey(t)
	fs, err := filedata.New(apiTestStore.DB, filedata.Config{Dir: os.Getenv("GW_FILES_DIR")})
	if err != nil {
		t.Fatal(err)
	}
	type saved struct {
		meta filedata.Metadata
		data []byte
	}
	const uploads = 80
	savedFiles := make(chan saved, uploads)
	errCh := make(chan error, uploads+40)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for cleaner := 0; cleaner < 4; cleaner++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 10; i++ {
				if err := fs.Cleanup(context.Background(), time.Now()); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	const uploaders = 4
	for uploader := 0; uploader < uploaders; uploader++ {
		wg.Add(1)
		go func(uploader int) {
			defer wg.Done()
			<-start
			for i := 0; i < uploads/uploaders; i++ {
				data := []byte(fmt.Sprintf("uploader=%d item=%d", uploader, i))
				m, err := fs.Save(context.Background(), app, "", "input", "fixture.txt", "text/plain", bytes.NewReader(data))
				if err != nil {
					errCh <- err
					return
				}
				savedFiles <- saved{meta: m, data: data}
			}
		}(uploader)
	}
	close(start)
	wg.Wait()
	close(savedFiles)
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent save or cleanup: %v", err)
	}
	count := 0
	for item := range savedFiles {
		_, f, err := fs.Open(context.Background(), app, item.meta.ID)
		if err != nil {
			t.Errorf("open uploaded file %s: %v", item.meta.ID, err)
			continue
		}
		got, readErr := io.ReadAll(f)
		closeErr := f.Close()
		if readErr != nil || closeErr != nil || !bytes.Equal(got, item.data) {
			t.Errorf("uploaded file %s changed: read=%v close=%v content_match=%t", item.meta.ID, readErr, closeErr, bytes.Equal(got, item.data))
		}
		count++
	}
	if count != uploads {
		t.Fatalf("verified %d of %d uploaded files", count, uploads)
	}
}
