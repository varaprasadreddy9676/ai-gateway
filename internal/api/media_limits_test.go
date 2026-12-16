package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// mediaFixture wires an application, key, profile and an OpenAI-compatible account that points at
// a counting mock provider.
type mediaFixture struct {
	ts       *httptest.Server
	key      string
	profile  string
	calls    atomic.Int64
	received atomic.Int64
	last     atomic.Value // []byte of the last uploaded file
	respond  func(w http.ResponseWriter)
	onBody   func([]byte)
	hold     chan struct{}
	lastPath atomic.Value
}

func newMediaFixture(t *testing.T) *mediaFixture {
	return newMediaFixtureBackend(t, &fakeModelBackend{})
}

func newMediaFixtureBackend(t *testing.T, backend modelgw.Backend) *mediaFixture {
	t.Helper()
	f := &mediaFixture{}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		f.lastPath.Store(r.URL.Path)
		switch r.URL.Path {
		case "/v1/audio/transcriptions":
			_ = r.ParseMultipartForm(1 << 20)
			file, _, err := r.FormFile("file")
			if err != nil {
				http.Error(w, "missing file", 400)
				return
			}
			defer file.Close()
			raw, _ := io.ReadAll(file)
			f.received.Store(int64(len(raw)))
			f.last.Store(raw)
		default:
			raw, _ := io.ReadAll(r.Body)
			f.received.Store(int64(len(raw)))
			if f.onBody != nil {
				f.onBody(raw)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if f.respond != nil {
			f.respond(w)
			return
		}
		_, _ = io.WriteString(w, `{"text":"ok"}`)
	}))
	t.Cleanup(provider.Close)

	ts, _ := testServerWithModelGW(t, backend)
	f.ts = ts
	app := "limit-app-" + randomID()
	ctx := context.Background()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,$1)`, app); err != nil {
		t.Fatal(err)
	}
	f.key = "gwk_" + strings.Repeat("e", 32)
	sum := sha256.Sum256([]byte(f.key))
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO app_keys(id,application_id,prefix,key_hash) VALUES($1,$2,$3,$4)`, randomID(), app, f.key[:12], sum[:]); err != nil {
		t.Fatal(err)
	}
	f.profile = "limit-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO profiles(id,name,kind) VALUES($1,$2,'model')`, "p-"+f.profile, f.profile); err != nil {
		t.Fatal(err)
	}
	account := "limit-acct-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO accounts(id,name,engine,auth_method,config,state_volume,health,max_concurrency) VALUES($1,$1,'openai_compatible','none',$2,$1,'healthy',5)`, account, []byte(`{"base_url":"`+provider.URL+`"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)`, app, account); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO profile_targets(profile_id,position,engine,model) VALUES($1,0,'openai_compatible','media-model')`, "p-"+f.profile); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO account_models(account_id,model,label,vision,tools,structured_output) VALUES($1,'media-model','media-model',true,true,true)`, account); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *mediaFixture) transcribe(t *testing.T, content []byte) (int, string) {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("model", f.profile)
	part, _ := writer.CreateFormFile("file", "clip.mp3")
	_, _ = part.Write(content)
	_ = writer.Close()
	req, _ := http.NewRequest(http.MethodPost, f.ts.URL+"/v1/audio/transcriptions", &buf)
	req.Header.Set("Authorization", "Bearer "+f.key)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func TestAudioLimitBoundaries(t *testing.T) {
	t.Setenv("GW_MEDIA_AUDIO_MAX_BYTES", "4096")
	f := newMediaFixture(t)
	for _, size := range []int{4095, 4096} {
		content := bytes.Repeat([]byte{'a'}, size)
		content[size-1] = 'Z' // the last byte must survive
		status, body := f.transcribe(t, content)
		if status != http.StatusOK {
			t.Fatalf("size %d: status=%d body=%s", size, status, body)
		}
		got, _ := f.last.Load().([]byte)
		if len(got) != size || !bytes.Equal(got, content) {
			t.Fatalf("size %d: upstream received %d bytes (equal=%v)", size, len(got), bytes.Equal(got, content))
		}
	}
	before := f.calls.Load()
	status, body := f.transcribe(t, bytes.Repeat([]byte{'a'}, 4097))
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize status=%d body=%s", status, body)
	}
	if !strings.Contains(body, "GW_MEDIA_AUDIO_MAX_BYTES") || !strings.Contains(body, "4096") || strings.Contains(body, "aaaa") {
		t.Fatalf("error must name the limit without echoing data: %s", body)
	}
	if f.calls.Load() != before {
		t.Fatal("an oversized upload reached the provider")
	}
}

func TestAudioDefaultLimitIs25MiB(t *testing.T) {
	f := newMediaFixture(t)
	exact := bytes.Repeat([]byte{'a'}, 25<<20)
	exact[len(exact)-1] = 'Z'
	if status, body := f.transcribe(t, exact); status != http.StatusOK {
		t.Fatalf("exact 25 MiB status=%d body=%.200s", status, body)
	}
	if got, _ := f.last.Load().([]byte); len(got) != 25<<20 || got[len(got)-1] != 'Z' {
		t.Fatalf("provider received %d bytes", len(got))
	}
	before := f.calls.Load()
	status, _ := f.transcribe(t, append(exact, 'x')) // 26,214,401 bytes
	if status != http.StatusRequestEntityTooLarge || f.calls.Load() != before {
		t.Fatalf("25 MiB + 1 status=%d upstream calls=%d", status, f.calls.Load()-before)
	}
}

func (f *mediaFixture) image(t *testing.T, size int) (int, string) {
	t.Helper()
	prefix := `{"model":"` + f.profile + `","prompt":"`
	pad := size - len(prefix) - len(`"}`)
	body := prefix + strings.Repeat("p", pad) + `"}`
	if len(body) != size {
		t.Fatalf("fixture length %d != %d", len(body), size)
	}
	return modelPost(t, f.ts, f.key, "/v1/images/generations", body)
}

func TestJSONLimitBoundaries(t *testing.T) {
	t.Setenv("GW_MEDIA_JSON_MAX_BYTES", "512")
	f := newMediaFixture(t)
	if status, body := f.image(t, 511); status != http.StatusOK {
		t.Fatalf("limit-1 status=%d %s", status, body)
	}
	if status, body := f.image(t, 512); status != http.StatusOK {
		t.Fatalf("limit status=%d %s", status, body)
	}
	before := f.calls.Load()
	status, body := f.image(t, 513)
	if status != http.StatusRequestEntityTooLarge || !strings.Contains(body, "GW_MEDIA_JSON_MAX_BYTES") || !strings.Contains(body, "512") {
		t.Fatalf("limit+1 status=%d %s", status, body)
	}
	if f.calls.Load() != before {
		t.Fatal("an oversized JSON request reached the provider")
	}
	// The setting only affects media routes: other limits are unchanged.
	if status, _ := modelPost(t, f.ts, f.key, "/v1/chat/completions", `{"model":"`+f.profile+`","messages":[{"role":"user","content":"`+strings.Repeat("x", 2000)+`"}]}`); status == http.StatusRequestEntityTooLarge {
		t.Fatal("the media limit leaked into chat")
	}
}

func TestProviderResponseLimit(t *testing.T) {
	t.Setenv("GW_MEDIA_RESPONSE_MAX_BYTES", "100")
	f := newMediaFixture(t)
	for _, tc := range []struct {
		size int
		want int
	}{{99, 200}, {100, 200}, {101, 502}} {
		size := tc.size
		f.respond = func(w http.ResponseWriter) { _, _ = io.WriteString(w, strings.Repeat("r", size)) }
		status, body := f.image(t, 100)
		if status != tc.want {
			t.Fatalf("response of %d bytes: status=%d body=%.120s", size, status, body)
		}
		if tc.want == 200 && len(body) != size {
			t.Fatalf("client received %d of %d bytes", len(body), size)
		}
		if tc.want == 502 && !strings.Contains(body, "provider_response_too_large") {
			t.Fatalf("expected an explicit incomplete result: %s", body)
		}
	}
}

func TestInterruptedProviderResponseIsNotSuccess(t *testing.T) {
	f := newMediaFixture(t)
	f.respond = func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", strconv.Itoa(500))
		_, _ = io.WriteString(w, `{"data":[`) // fewer bytes than declared, then the handler returns
	}
	status, body := f.image(t, 100)
	if status != http.StatusBadGateway || !strings.Contains(body, "provider_incomplete_response") {
		t.Fatalf("status=%d body=%s", status, body)
	}
}
