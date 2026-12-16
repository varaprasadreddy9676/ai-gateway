package api

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"
)

func setConfig(t *testing.T, f *mediaFixture, patch string) {
	t.Helper()
	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE accounts SET config = config || $2::jsonb WHERE id IN (SELECT account_id FROM application_accounts WHERE application_id=(SELECT application_id FROM app_keys WHERE prefix=$1))`, f.key[:12], patch); err != nil {
		t.Fatal(err)
	}
}

func postMultipart(t *testing.T, f *mediaFixture, path string, fields map[string]string, files map[string][][]byte) (int, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	for name, list := range files {
		for i, data := range list {
			part, _ := mw.CreateFormFile(name, fmt.Sprintf("%s%d.bin", name, i))
			_, _ = part.Write(data)
		}
	}
	_ = mw.Close()
	req, _ := http.NewRequest("POST", f.ts.URL+path, &buf)
	req.Header.Set("Authorization", "Bearer "+f.key)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func lastKind(t *testing.T) (kind, unit string, units int64, status string) {
	t.Helper()
	_ = apiTestStore.DB.QueryRow(context.Background(), `SELECT kind,COALESCE(unit,''),COALESCE(units,0),status FROM requests ORDER BY id DESC LIMIT 1`).Scan(&kind, &unit, &units, &status)
	return
}

func TestTranslationIsDistinctFromTranscriptionAndChecksPairsBeforeDispatch(t *testing.T) {
	f := newMediaFixture(t)
	clip := bytes.Repeat([]byte("a"), 2048)
	f.respond = func(w http.ResponseWriter) { _, _ = io.WriteString(w, `{"text":"original-language transcript"}`) }
	if status, body := f.transcribe(t, clip); status != 200 || !strings.Contains(body, "original-language") || f.lastPath.Load() != "/v1/audio/transcriptions" {
		t.Fatalf("transcription: %d %s %v", status, body, f.lastPath.Load())
	}
	if k, _, _, _ := lastKind(t); k != "audio" {
		t.Fatalf("transcription kind %s", k)
	}
	// Translation is refused until the account declares support, with no provider call.
	calls := f.calls.Load()
	if status, _ := postMultipart(t, f, "/v1/audio/translations", map[string]string{"model": f.profile}, map[string][][]byte{"file": {clip}}); status != 400 || f.calls.Load() != calls {
		t.Fatalf("undeclared translation: %d calls=%d", status, f.calls.Load()-calls)
	}
	setConfig(t, f, `{"supports_translation":true,"translation_targets":["en","de"],"translation_sources":["hi","es"]}`)
	f.respond = func(w http.ResponseWriter) { _, _ = io.WriteString(w, `{"text":"english translation"}`) }
	status, body := postMultipart(t, f, "/v1/audio/translations", map[string]string{"model": f.profile, "language": "hi", "target_language": "en"}, map[string][][]byte{"file": {clip}})
	if status != 200 || !strings.Contains(body, "english translation") || f.lastPath.Load() != "/v1/audio/translations" {
		t.Fatalf("translation: %d %s", status, body)
	}
	if k, u, n, st := lastKind(t); k != "audio_translation" || u != "audio_bytes" || n != 2048 || st != "succeeded" {
		t.Fatalf("usage not classified as translation: %s %s %d %s", k, u, n, st)
	}
	for name, fields := range map[string]map[string]string{
		"unsupported target": {"target_language": "fr", "language": "hi"},
		"unsupported source": {"target_language": "en", "language": "ja"},
		"same language":      {"target_language": "es", "language": "es"},
	} {
		fields["model"] = f.profile
		before := f.calls.Load()
		if status, _ := postMultipart(t, f, "/v1/audio/translations", fields, map[string][][]byte{"file": {clip}}); status != 400 || f.calls.Load() != before {
			t.Errorf("%s: %d, provider called=%v", name, status, f.calls.Load() != before)
		}
	}
	// A failing translation is its own failed request; the earlier transcript request stays succeeded.
	f.respond = func(w http.ResponseWriter) { w.WriteHeader(500) }
	if status, _ := postMultipart(t, f, "/v1/audio/translations", map[string]string{"model": f.profile, "language": "hi"}, map[string][][]byte{"file": {clip}}); status < 500 {
		t.Fatalf("failure status %d", status)
	}
	var ok int
	_ = apiTestStore.DB.QueryRow(context.Background(), `SELECT count(*) FROM requests WHERE kind='audio' AND status='succeeded'`).Scan(&ok)
	if ok != 1 {
		t.Fatalf("the completed transcription record was disturbed: %d", ok)
	}
}

func TestModerationNeverReportsFailureAsClean(t *testing.T) {
	f := newMediaFixture(t)
	req := `{"model":"` + f.profile + `","input":["hello","bad words"]}`
	if status, _ := modelPost(t, f.ts, f.key, "/v1/moderations", req); status != 400 {
		t.Fatalf("undeclared: %d", status)
	}
	setConfig(t, f, `{"supports_moderation":true,"moderation_taxonomy":"acme-mod-2025-03"}`)
	f.respond = func(w http.ResponseWriter) {
		_, _ = io.WriteString(w, `{"results":[{"flagged":false,"categories":{"hate":false},"category_scores":{"hate":0.01}},{"flagged":true,"categories":{"hate":true,"brand_new_category":true},"category_scores":{"hate":0.97}}]}`)
	}
	status, body := modelPost(t, f.ts, f.key, "/v1/moderations", req)
	if status != 200 || !strings.Contains(body, `"taxonomy_version":"acme-mod-2025-03"`) || !strings.Contains(body, `"brand_new_category":true`) {
		t.Fatalf("%d %s", status, body)
	}
	if !strings.Contains(body, `"brand_new_category":null`) {
		t.Fatalf("a missing score must stay unknown (null), not 0: %s", body)
	}
	// Provider errors, malformed results and missing verdicts are errors, never clean classifications.
	for name, respond := range map[string]func(http.ResponseWriter){
		"500": func(w http.ResponseWriter) { w.WriteHeader(500) },
		"short": func(w http.ResponseWriter) {
			_, _ = io.WriteString(w, `{"results":[{"flagged":false,"categories":{}}]}`)
		},
		"no verdict": func(w http.ResponseWriter) { _, _ = io.WriteString(w, `{"results":[{},{}]}`) },
		"garbage":    func(w http.ResponseWriter) { _, _ = io.WriteString(w, `not json`) },
	} {
		f.respond = respond
		status, body := modelPost(t, f.ts, f.key, "/v1/moderations", req)
		if status != 502 || !strings.Contains(body, "moderation_unavailable") || strings.Contains(body, `"flagged":false`) {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	if status, body := modelPost(t, f.ts, f.key, "/v1/moderations", `{"model":"`+f.profile+`","input":[{"type":"image_url"}]}`); status != 400 || !strings.Contains(body, "unsupported_modality") {
		t.Fatalf("modality: %d %s", status, body)
	}
}

func TestSpeechVoicesFormatsUnicodeAndDisconnect(t *testing.T) {
	f := newMediaFixture(t)
	f.hold = make(chan struct{})
	t.Cleanup(func() { close(f.hold) })
	setConfig(t, f, `{"supports_speech":true,"speech_voices":["alloy","nova"],"speech_formats":["mp3","wav"]}`)
	f.respond = func(w http.ResponseWriter) { _, _ = w.Write([]byte("AUDIO-BYTES")) }
	text := "こんにちは世界 — café 🎙"
	status, body := modelPost(t, f.ts, f.key, "/v1/audio/speech", `{"model":"`+f.profile+`","input":"`+text+`","voice":"nova","response_format":"wav"}`)
	if status != 200 || body != "AUDIO-BYTES" {
		t.Fatalf("%d %q", status, body)
	}
	if k, u, n, _ := lastKind(t); k != "speech" || u != "characters" || n != int64(len([]rune(text))) {
		t.Fatalf("metering %s %s %d, want %d characters", k, u, n, len([]rune(text)))
	}
	req, _ := http.NewRequest("POST", f.ts.URL+"/v1/audio/speech", strings.NewReader(`{"model":"`+f.profile+`","input":"hi","voice":"alloy"}`))
	req.Header.Set("Authorization", "Bearer "+f.key)
	req.Header.Set("Content-Type", "application/json")
	resp, _ := http.DefaultClient.Do(req)
	if ct := resp.Header.Get("Content-Type"); ct != "audio/mpeg" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("content type %q cache %q", ct, resp.Header.Get("Cache-Control"))
	}
	resp.Body.Close()
	calls := f.calls.Load()
	for name, req := range map[string]string{
		"unapproved voice": `{"model":"` + f.profile + `","input":"hi","voice":"villain"}`,
		"unsupported fmt":  `{"model":"` + f.profile + `","input":"hi","voice":"nova","response_format":"flac"}`,
		"unknown fmt":      `{"model":"` + f.profile + `","input":"hi","voice":"nova","response_format":"ogg"}`,
		"too long":         `{"model":"` + f.profile + `","input":"` + strings.Repeat("あ", 4097) + `","voice":"nova"}`,
		"bad speed":        `{"model":"` + f.profile + `","input":"hi","voice":"nova","speed":9}`,
	} {
		if status, _ := modelPost(t, f.ts, f.key, "/v1/audio/speech", req); status != 400 {
			t.Errorf("%s: %d", name, status)
		}
	}
	if f.calls.Load() != calls {
		t.Fatal("a refused request reached the provider")
	}
	// Disconnect: the provider streams a chunk and then stalls; the client leaves.
	f.respond = func(w http.ResponseWriter) {
		_, _ = w.Write([]byte("PARTIAL"))
		w.(http.Flusher).Flush()
		<-f.hold
	}
	ctx, cancel := context.WithCancel(context.Background())
	dreq, _ := http.NewRequestWithContext(ctx, "POST", f.ts.URL+"/v1/audio/speech", strings.NewReader(`{"model":"`+f.profile+`","input":"long text","voice":"nova"}`))
	dreq.Header.Set("Authorization", "Bearer "+f.key)
	dreq.Header.Set("Content-Type", "application/json")
	dresp, err := http.DefaultClient.Do(dreq)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 7)
	_, _ = io.ReadFull(dresp.Body, buf)
	cancel()
	dresp.Body.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, _, st := lastKind(t); st == "failed" {
			if k, u, _, _ := lastKind(t); k != "speech" || u != "characters" {
				t.Fatalf("disconnect record %s %s", k, u)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("a client disconnect was not recorded as a failed speech request")
}

func pngBytes(w, h int, alpha bool) []byte {
	var img image.Image
	if alpha {
		n := image.NewNRGBA(image.Rect(0, 0, w, h))
		for x := 0; x < w; x++ {
			for y := 0; y < h; y++ {
				n.SetNRGBA(x, y, color.NRGBA{200, 10, 10, uint8(x * 30)})
			}
		}
		img = n
	} else {
		g := image.NewGray(image.Rect(0, 0, w, h))
		img = g
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func TestImageEditsValidationMaskGeometryAndNoFallbackToGeneration(t *testing.T) {
	f := newMediaFixture(t)
	f.respond = func(w http.ResponseWriter) { _, _ = io.WriteString(w, `{"data":[{"b64_json":"x"}]}`) }
	img, mask := pngBytes(8, 8, true), pngBytes(8, 8, true)
	fields := map[string]string{"model": f.profile, "prompt": "add a hat", "n": "2"}
	// Incompatible target: explicit failure, and it is never routed to image generation.
	calls := f.calls.Load()
	status, body := postMultipart(t, f, "/v1/images/edits", fields, map[string][][]byte{"image": {img}})
	if status != 400 || !strings.Contains(body, "unsupported_capability") || f.calls.Load() != calls || f.lastPath.Load() == "/v1/images/generations" {
		t.Fatalf("%d %s", status, body)
	}
	setConfig(t, f, `{"supports_image_edit":true,"supports_image_mask":true}`)
	if status, body := postMultipart(t, f, "/v1/images/edits", fields, map[string][][]byte{"image": {img}}); status != 200 || f.lastPath.Load() != "/v1/images/edits" {
		t.Fatalf("edit without mask: %d %s", status, body)
	}
	if k, u, n, _ := lastKind(t); k != "image_edit" || u != "images" || n != 2 {
		t.Fatalf("usage classified as %s %s %d", k, u, n)
	}
	if status, body := postMultipart(t, f, "/v1/images/edits", fields, map[string][][]byte{"image": {img}, "mask": {mask}}); status != 200 {
		t.Fatalf("edit with mask: %d %s", status, body)
	}
	calls = f.calls.Load()
	for name, files := range map[string]map[string][][]byte{
		"mask size mismatch": {"image": {img}, "mask": {pngBytes(4, 4, true)}},
		"mask without alpha": {"image": {img}, "mask": {pngBytes(8, 8, false)}},
		"not an image":       {"image": {[]byte("GIF89a nope")}},
		"no image":           {},
		"too many images":    {"image": {img, img, img, img, img}},
	} {
		if status, _ := postMultipart(t, f, "/v1/images/edits", fields, files); status != 400 {
			t.Errorf("%s: %d", name, status)
		}
	}
	if f.calls.Load() != calls {
		t.Fatal("invalid edits reached the provider")
	}
	// Mask on a target without mask support.
	setConfig(t, f, `{"supports_image_mask":false}`)
	if status, _ := postMultipart(t, f, "/v1/images/edits", fields, map[string][][]byte{"image": {img}, "mask": {mask}}); status != 400 {
		t.Fatalf("mask on unsupported target: %d", status)
	}
}
