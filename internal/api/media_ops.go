package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	_ "golang.org/x/image/webp"
)

func configBool(c map[string]any, key string) bool { v, _ := c[key].(bool); return v }

func configStrings(c map[string]any, key string) []string {
	raw, _ := c[key].([]any)
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func formValue(form map[string][]string, key string) string {
	if v := form[key]; len(v) > 0 {
		return strings.TrimSpace(v[0])
	}
	return ""
}

// ---- #35 audio translation ----

// audioTranslations translates speech into a target language. It is a separate operation from
// transcription: it never reads or changes a transcript, is metered as kind audio_translation, and
// is only offered by accounts that declare config.supports_translation (with translation_targets,
// default ["en"], and optionally translation_sources). Unsupported pairs fail before any audio is sent.
func (s *Server) audioTranslations(w http.ResponseWriter, r *http.Request) {
	s.audioOp(w, r, "/audio/translations", "audio_translation", func(p *mediaProvider, form map[string][]string) (string, string) {
		if !configBool(p.config, "supports_translation") {
			return "model", "the selected target does not support audio translation; its account must declare config.supports_translation"
		}
		target := formValue(form, "target_language")
		if target == "" {
			target = "en"
		}
		targets := configStrings(p.config, "translation_targets")
		if len(targets) == 0 {
			targets = []string{"en"}
		}
		if !containsString(targets, target) {
			return "target_language", fmt.Sprintf("translation into %q is not supported (supported: %s)", target, strings.Join(targets, ", "))
		}
		source := formValue(form, "language")
		if sources := configStrings(p.config, "translation_sources"); source != "" && len(sources) > 0 && !containsString(sources, source) {
			return "language", fmt.Sprintf("translation from %q is not supported", source)
		}
		if source != "" && source == target {
			return "language", "source and target language are the same; use /v1/audio/transcriptions"
		}
		return "", ""
	})
}

// ---- #37 moderation ----

func (s *Server) moderations(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Model string          `json:"model"`
		Input json.RawMessage `json:"input"`
	}
	if !decode(w, r, &in) {
		return
	}
	var inputs []string
	var one string
	if json.Unmarshal(in.Input, &one) == nil {
		inputs = []string{one}
	} else if json.Unmarshal(in.Input, &inputs) != nil {
		fail(w, r, 400, "unsupported_modality", "only text input is supported (a string or an array of strings)", map[string]string{"field": "input"})
		return
	}
	maxItems, maxBytes := int(envInt64Value("GW_MODERATION_MAX_ITEMS", 32)), int(envInt64Value("GW_MODERATION_MAX_ITEM_BYTES", 64<<10))
	if strings.TrimSpace(in.Model) == "" || len(inputs) == 0 || len(inputs) > maxItems {
		fail(w, r, 400, "invalid_request", fmt.Sprintf("model and 1 to %d inputs are required", maxItems), nil)
		return
	}
	for i, t := range inputs {
		if strings.TrimSpace(t) == "" || len(t) > maxBytes {
			fail(w, r, 400, "invalid_request", fmt.Sprintf("each input must be non-empty and at most %d bytes", maxBytes), map[string]any{"field": "input", "index": i})
			return
		}
	}
	if err := s.admitKey(r.Context(), r); err != nil {
		if keyRateFailure(w, r, err) {
			return
		}
		internalError(w, r)
		return
	}
	p, status, typ, msg := s.resolveMediaProvider(r, in.Model)
	if p == nil {
		fail(w, r, status, typ, msg, nil)
		return
	}
	if !configBool(p.config, "supports_moderation") {
		fail(w, r, 400, "unsupported_capability", "the selected target does not support moderation; its account must declare config.supports_moderation", nil)
		return
	}
	done, ok := s.reserveSpend(w, r)
	if !ok {
		return
	}
	defer done()
	body, _ := json.Marshal(map[string]any{"model": p.model, "input": inputs})
	started := time.Now()
	rec := newBufferedResponse()
	code := s.mediaForward(rec, r, p, "/moderations", body, "application/json")
	s.recordMedia(r, in.Model, "moderation", p.engine, p.account, p.model, started, code, int64(len(inputs)), "inputs")
	// A provider failure is never reported as a classification: the caller must treat it as "could not check".
	if code != http.StatusOK {
		fail(w, r, 502, "moderation_unavailable", "the moderation provider could not classify this content; this is not a clean result", map[string]any{"classified": false})
		return
	}
	var out struct {
		Results []struct {
			Flagged    *bool              `json:"flagged"`
			Categories map[string]bool    `json:"categories"`
			Scores     map[string]float64 `json:"category_scores"`
		} `json:"results"`
	}
	if json.Unmarshal(rec.body.Bytes(), &out) != nil || len(out.Results) != len(inputs) {
		fail(w, r, 502, "moderation_unavailable", "the moderation provider returned an unreadable or incomplete result; this is not a clean result", map[string]any{"classified": false})
		return
	}
	taxonomy, _ := p.config["moderation_taxonomy"].(string)
	results := make([]map[string]any, len(out.Results))
	for i, res := range out.Results {
		if res.Flagged == nil || res.Categories == nil {
			fail(w, r, 502, "moderation_unavailable", "the moderation provider omitted the verdict; this is not a clean result", map[string]any{"classified": false})
			return
		}
		// Scores that the provider did not give stay null: unknown is not zero.
		scores := map[string]any{}
		for name := range res.Categories {
			if v, ok := res.Scores[name]; ok {
				scores[name] = v
			} else {
				scores[name] = nil
			}
		}
		results[i] = map[string]any{"index": i, "flagged": *res.Flagged, "categories": res.Categories, "scores": scores}
	}
	writeJSON(w, 200, map[string]any{
		"object": "list", "model": in.Model, "taxonomy_version": nilIfEmpty(taxonomy), "results": results,
		"note": "category names belong to the provider's taxonomy; map them in your application and decide the user-facing action there",
	})
}

// ---- #36 speech synthesis ----

var speechContentTypes = map[string]string{"mp3": "audio/mpeg", "opus": "audio/opus", "aac": "audio/aac", "flac": "audio/flac", "wav": "audio/wav", "pcm": "audio/pcm"}

func (s *Server) audioSpeech(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Model          string   `json:"model"`
		Input          string   `json:"input"`
		Voice          string   `json:"voice"`
		ResponseFormat string   `json:"response_format"`
		Speed          *float64 `json:"speed"`
		Instructions   string   `json:"instructions"`
	}
	if !decode(w, r, &in) {
		return
	}
	maxChars := int(envInt64Value("GW_SPEECH_MAX_CHARS", 4096))
	bad := func(field, msg string) { fail(w, r, 400, "invalid_request", msg, map[string]string{"field": field}) }
	chars := len([]rune(in.Input))
	switch {
	case strings.TrimSpace(in.Model) == "":
		bad("model", "model is required")
		return
	case strings.TrimSpace(in.Input) == "" || chars > maxChars:
		bad("input", fmt.Sprintf("input is required and at most %d characters", maxChars))
		return
	case in.Voice == "":
		bad("voice", "voice is required")
		return
	}
	format := in.ResponseFormat
	if format == "" {
		format = "mp3"
	}
	if _, ok := speechContentTypes[format]; !ok {
		bad("response_format", "response_format must be one of mp3, opus, aac, flac, wav, pcm")
		return
	}
	if in.Speed != nil && (*in.Speed < 0.25 || *in.Speed > 4) {
		bad("speed", "speed must be between 0.25 and 4")
		return
	}
	if err := s.admitKey(r.Context(), r); err != nil {
		if keyRateFailure(w, r, err) {
			return
		}
		internalError(w, r)
		return
	}
	p, status, typ, msg := s.resolveMediaProvider(r, in.Model)
	if p == nil {
		fail(w, r, status, typ, msg, nil)
		return
	}
	if !configBool(p.config, "supports_speech") {
		fail(w, r, 400, "unsupported_capability", "the selected target does not support speech synthesis; its account must declare config.supports_speech", nil)
		return
	}
	if voices := configStrings(p.config, "speech_voices"); !containsString(voices, in.Voice) {
		fail(w, r, 400, "unsupported_voice", "voice is not approved for this target", map[string]any{"field": "voice", "approved_voices": voices})
		return
	}
	if formats := configStrings(p.config, "speech_formats"); len(formats) > 0 && !containsString(formats, format) {
		fail(w, r, 400, "unsupported_format", "response_format is not offered by this target", map[string]any{"field": "response_format", "supported": formats})
		return
	}
	done, ok := s.reserveSpend(w, r)
	if !ok {
		return
	}
	defer done()
	body := map[string]any{"model": p.model, "input": in.Input, "voice": in.Voice, "response_format": format}
	if in.Speed != nil {
		body["speed"] = *in.Speed
	}
	if in.Instructions != "" {
		body["instructions"] = in.Instructions
	}
	encoded, _ := json.Marshal(body)
	started := time.Now()
	code := s.streamSpeech(w, r, p, encoded, format)
	// The provider bills synthesis by input characters; on a disconnect the requested count is an
	// upper bound because the provider's actual figure is unknown.
	s.recordMedia(r, in.Model, "speech", p.engine, p.account, p.model, started, code, int64(chars), "characters")
}

// streamSpeech copies the provider's audio to the client as it arrives. Nothing is written to disk.
// If the client goes away the request context is cancelled, which aborts the upstream call.
func (s *Server) streamSpeech(w http.ResponseWriter, r *http.Request, p *mediaProvider, body []byte, format string) int {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, p.baseURL+"/audio/speech", bytes.NewReader(body))
	if err != nil {
		fail(w, r, 502, "provider_unavailable", "provider request could not be built", nil)
		return 502
	}
	req.Header.Set("Content-Type", "application/json")
	if p.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
	}
	for k, v := range p.headers {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		if errors.Is(r.Context().Err(), context.DeadlineExceeded) {
			fail(w, r, 504, "deadline_exceeded", "the request deadline passed before the provider answered", nil)
			return 504
		}
		if r.Context().Err() != nil {
			return 499
		}
		fail(w, r, 502, "provider_unavailable", "provider request failed", nil)
		return 502
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(payload)
		return resp.StatusCode
	}
	w.Header().Set("Content-Type", speechContentTypes[format])
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	limit := currentMediaLimits().ResponseBytes
	buf := make([]byte, 32<<10)
	var sent int64
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			sent += int64(n)
			if sent > limit {
				return 502 // bounded: stop rather than relay an unbounded provider stream
			}
			if _, werr := w.Write(buf[:n]); werr != nil {
				return 499 // client went away; returning closes the upstream body
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr == io.EOF {
			return 200
		}
		if rerr != nil {
			if r.Context().Err() != nil {
				return 499
			}
			return 502 // truncated audio was already partly sent; the status is recorded as failed
		}
	}
}

// ---- #38 image edits ----

func (s *Server) imageEdits(w http.ResponseWriter, r *http.Request) {
	if err := s.admitKey(r.Context(), r); err != nil {
		if keyRateFailure(w, r, err) {
			return
		}
		internalError(w, r)
		return
	}
	limit := envInt64Value("GW_MEDIA_IMAGE_MAX_BYTES", 25<<20)
	r.Body = http.MaxBytesReader(w, r.Body, limit+multipartOverheadBytes)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			tooLarge(w, r, "request_too_large", "multipart request exceeds the configured limit", "GW_MEDIA_IMAGE_MAX_BYTES", limit)
			return
		}
		fail(w, r, 400, "invalid_request", "expected multipart form data", nil)
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	form := r.MultipartForm
	bad := func(field, msg string) { fail(w, r, 400, "invalid_request", msg, map[string]string{"field": field}) }
	profile := formValue(form.Value, "model")
	prompt := formValue(form.Value, "prompt")
	if profile == "" || prompt == "" {
		bad("model", "model and prompt are required")
		return
	}
	headers := append(append([]*multipart.FileHeader{}, form.File["image"]...), form.File["image[]"]...)
	maxImages := int(envInt64Value("GW_IMAGE_EDIT_MAX_INPUTS", 4))
	if len(headers) == 0 || len(headers) > maxImages {
		bad("image", fmt.Sprintf("send 1 to %d images", maxImages))
		return
	}
	type decoded struct {
		h    *multipart.FileHeader
		data []byte
		cfg  image.Config
		fmt  string
	}
	load := func(h *multipart.FileHeader, field string) (decoded, bool) {
		f, err := h.Open()
		if err != nil {
			bad(field, "file is unreadable")
			return decoded{}, false
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		if err != nil || len(data) == 0 || int64(len(data)) > limit {
			bad(field, "file is empty, unreadable or exceeds GW_MEDIA_IMAGE_MAX_BYTES")
			return decoded{}, false
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || (format != "png" && format != "jpeg" && format != "webp") {
			bad(field, "unsupported or corrupt image; use png, jpeg or webp")
			return decoded{}, false
		}
		maxDim := int(envInt64Value("GW_IMAGE_EDIT_MAX_DIMENSION", 4096))
		if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxDim || cfg.Height > maxDim {
			bad(field, fmt.Sprintf("image dimensions must be between 1 and %d pixels", maxDim))
			return decoded{}, false
		}
		return decoded{h, data, cfg, format}, true
	}
	var imgs []decoded
	for i, h := range headers {
		d, ok := load(h, fmt.Sprintf("image[%d]", i))
		if !ok {
			return
		}
		imgs = append(imgs, d)
	}
	var mask *decoded
	if mh := form.File["mask"]; len(mh) > 0 {
		d, ok := load(mh[0], "mask")
		if !ok {
			return
		}
		if d.fmt != "png" {
			bad("mask", "the mask must be a PNG with an alpha channel")
			return
		}
		if d.cfg.Width != imgs[0].cfg.Width || d.cfg.Height != imgs[0].cfg.Height {
			bad("mask", fmt.Sprintf("the mask is %dx%d but the image is %dx%d; they must match", d.cfg.Width, d.cfg.Height, imgs[0].cfg.Width, imgs[0].cfg.Height))
			return
		}
		if _, err := png.Decode(bytes.NewReader(d.data)); err != nil || !hasAlpha(d.cfg) {
			bad("mask", "the mask must be a PNG with an alpha channel")
			return
		}
		mask = &d
	}
	n := int64(1)
	if v := formValue(form.Value, "n"); v != "" {
		if _, err := fmt.Sscanf(v, "%d", &n); err != nil || n < 1 || n > 10 {
			bad("n", "n must be between 1 and 10")
			return
		}
	}
	if of := formValue(form.Value, "output_format"); of != "" && of != "png" && of != "jpeg" && of != "webp" {
		bad("output_format", "output_format must be png, jpeg or webp")
		return
	}
	p, status, typ, msg := s.resolveMediaProvider(r, profile)
	if p == nil {
		fail(w, r, status, typ, msg, nil)
		return
	}
	// An incompatible model fails here; it is never silently turned into text-to-image generation.
	if !configBool(p.config, "supports_image_edit") {
		fail(w, r, 400, "unsupported_capability", "the selected target does not support image edits; its account must declare config.supports_image_edit. The request was not converted to image generation", nil)
		return
	}
	if mask != nil && !configBool(p.config, "supports_image_mask") {
		fail(w, r, 400, "unsupported_capability", "the selected target does not support masks", map[string]string{"field": "mask"})
		return
	}
	if sizes := configStrings(p.config, "image_edit_sizes"); len(sizes) > 0 {
		if size := formValue(form.Value, "size"); size != "" && !containsString(sizes, size) {
			fail(w, r, 400, "unsupported_size", "size is not offered by this target", map[string]any{"field": "size", "supported": sizes})
			return
		}
	}
	done, ok := s.reserveSpend(w, r)
	if !ok {
		return
	}
	defer done()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, vs := range form.Value {
		if k == "model" {
			continue
		}
		for _, v := range vs {
			_ = mw.WriteField(k, v)
		}
	}
	_ = mw.WriteField("model", p.model)
	for _, d := range imgs {
		part, _ := mw.CreateFormFile("image", d.h.Filename)
		_, _ = part.Write(d.data)
	}
	if mask != nil {
		part, _ := mw.CreateFormFile("mask", mask.h.Filename)
		_, _ = part.Write(mask.data)
	}
	_ = mw.Close()
	started := time.Now()
	code := s.mediaForward(w, r, p, "/images/edits", buf.Bytes(), mw.FormDataContentType())
	s.recordMedia(r, profile, "image_edit", p.engine, p.account, p.model, started, code, n, "images")
}

// hasAlpha reports whether a decoded PNG config carries an alpha channel.
func hasAlpha(cfg image.Config) bool {
	switch cfg.ColorModel {
	case color.NRGBAModel, color.NRGBA64Model, color.RGBAModel, color.RGBA64Model, color.GrayModel, color.Gray16Model:
		return cfg.ColorModel != color.GrayModel && cfg.ColorModel != color.Gray16Model
	}
	return false
}
