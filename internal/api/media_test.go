package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestImageAndTranscriptionPassThrough(t *testing.T) {
	var imageModel, transcriptionModel string
	var sawHeader bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/images/generations":
			sawHeader = r.Header.Get("X-Provider-Tenant") == "acme"
			var body map[string]any
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			imageModel, _ = body["model"].(string)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"created":1,"data":[{"url":"https://example.test/image.png"}]}`)
		case "/v1/audio/transcriptions":
			_ = r.ParseMultipartForm(2 << 20)
			transcriptionModel = r.FormValue("model")
			file, _, err := r.FormFile("file")
			if err != nil {
				http.Error(w, "missing file", 400)
				return
			}
			defer file.Close()
			raw, _ := io.ReadAll(file)
			if string(raw) != "audio-bytes" {
				http.Error(w, "bad file", 400)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"text":"transcribed"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()

	ts, _ := testServerWithModelGW(t, &fakeModelBackend{})
	app := "media-app-" + randomID()
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO applications(id,name) VALUES($1,$1)`, app); err != nil {
		t.Fatal(err)
	}
	rawKey := "gwk_" + strings.Repeat("d", 32)
	sum := sha256.Sum256([]byte(rawKey))
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO app_keys(id,application_id,prefix,key_hash) VALUES($1,$2,$3,$4)`, randomID(), app, rawKey[:12], sum[:]); err != nil {
		t.Fatal(err)
	}
	profile := "media-" + randomID()
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO profiles(id,name,kind) VALUES($1,$2,'model')`, "p-"+profile, profile); err != nil {
		t.Fatal(err)
	}
	account := "media-acct-" + randomID()
	config := []byte(`{"base_url":"` + provider.URL + `","extra_headers":{"X-Provider-Tenant":"acme"}}`)
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO accounts(id,name,engine,auth_method,config,state_volume,health,max_concurrency) VALUES($1,$1,'openai_compatible','none',$2,$1,'healthy',5)`, account, config); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)`, app, account); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO profile_targets(profile_id,position,engine,model) VALUES($1,0,'openai_compatible','image-model')`, "p-"+profile); err != nil {
		t.Fatal(err)
	}

	status, body := modelPost(t, ts, rawKey, "/v1/images/generations", `{"model":"`+profile+`","prompt":"a cat"}`)
	if status != http.StatusOK || !strings.Contains(body, "https://example.test/image.png") {
		t.Fatalf("image status=%d body=%s", status, body)
	}
	if imageModel != "image-model" || !sawHeader {
		t.Fatalf("image model=%q header=%v", imageModel, sawHeader)
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("model", profile)
	part, _ := writer.CreateFormFile("file", "clip.mp3")
	_, _ = part.Write([]byte("audio-bytes"))
	_ = writer.Close()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/audio/transcriptions", &buf)
	req.Header.Set("Authorization", "Bearer "+rawKey)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "transcribed") {
		t.Fatalf("transcription status=%d body=%s", resp.StatusCode, raw)
	}
	if transcriptionModel != "image-model" {
		t.Fatalf("transcription model=%q", transcriptionModel)
	}
}
