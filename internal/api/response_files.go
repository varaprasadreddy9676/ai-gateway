package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	filedata "github.com/varaprasadreddy9676/ai-gateway/internal/files"
)

// bodyLimitKey lets a route raise the JSON body limit that decode enforces (default 2 MiB).
type bodyLimitKey struct{}

// responsesBodyLimit is the JSON wire limit of /v1/responses. Inline base64 files inflate the body
// by about a third, so it is configurable: GW_RESPONSES_MAX_BYTES (default 32 MiB).
func responsesBodyLimit() int64 { return envInt64Value("GW_RESPONSES_MAX_BYTES", 32<<20) }

func withBodyLimit(r *http.Request, limit int64) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), bodyLimitKey{}, limit))
}

// allowedFileTypes are the media types the file bridge accepts for model input.
var allowedFileTypes = map[string]bool{
	"application/pdf": true, "text/plain": true, "text/markdown": true, "text/csv": true, "application/json": true,
}

func allowedFileType(mime string) bool {
	return allowedFileTypes[mime] || strings.HasPrefix(mime, "image/")
}

// fileResolver turns an input_file or input_image block into a chat content part. It is the only
// place gateway file ids are bridged to model input: ownership, expiry and the content digest are
// checked on every use, and the bytes are sent inline, so no provider-side file (and no orphan to
// reconcile) is ever created, and a provider change cannot see a stale or foreign id.
type fileResolver struct {
	ctx   context.Context
	app   string
	fs    *filedata.Store
	total int64
}

func (fr *fileResolver) resolve(field string, block map[string]json.RawMessage, image bool) (map[string]any, *responsesError) {
	var fileID, fileData, filename string
	_ = json.Unmarshal(block["file_id"], &fileID)
	_ = json.Unmarshal(block["file_data"], &fileData)
	_ = json.Unmarshal(block["filename"], &filename)
	if image {
		_ = json.Unmarshal(block["image_url"], &fileData)
	}
	if fileID != "" && fileData != "" {
		return nil, unsupported(field, "send exactly one source: file_id or file_data")
	}
	if fileID == "" && fileData == "" {
		return nil, unsupported(field, "a file_id or file_data source is required")
	}
	var mime string
	var content []byte
	if fileID != "" {
		m, path, err := fr.fs.Live(fr.ctx, fr.app, fileID)
		if err != nil || m.Kind != "input" {
			return nil, unsupported(field+".file_id", "file not found, expired or not an input file")
		}
		if m.Size > fr.fs.MaxFileBytes() {
			return nil, unsupported(field+".file_id", "file exceeds the configured size limit")
		}
		if _, err := fr.fs.Resolve(fr.ctx, fr.app, []string{fileID}); err != nil {
			return nil, unsupported(field+".file_id", "file content is unavailable")
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, unsupported(field+".file_id", "file content is unavailable")
		}
		defer f.Close()
		content, err = io.ReadAll(io.LimitReader(f, fr.fs.MaxFileBytes()+1))
		if err != nil {
			return nil, unsupported(field+".file_id", "file content is unreadable")
		}
		mime = strings.ToLower(strings.TrimSpace(strings.Split(m.ContentType, ";")[0]))
		if filename == "" {
			filename = m.Name
		}
	} else {
		if !strings.HasPrefix(fileData, "data:") {
			if image {
				return nil, unsupported(field+".image_url", "use a data URL or a file_id; remote image URLs belong in input_image.image_url handled by the provider")
			}
			return nil, unsupported(field+".file_data", "must be a data URL: data:<type>;base64,<data>")
		}
		header, payload, ok := strings.Cut(strings.TrimPrefix(fileData, "data:"), ",")
		if !ok || !strings.HasSuffix(header, ";base64") {
			return nil, unsupported(field+".file_data", "must be a base64 data URL: data:<type>;base64,<data>")
		}
		mime = strings.ToLower(strings.TrimSuffix(header, ";base64"))
		decoded, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return nil, unsupported(field+".file_data", "the base64 data is corrupt")
		}
		if int64(len(decoded)) > fr.fs.MaxFileBytes() {
			return nil, unsupported(field+".file_data", fmt.Sprintf("file exceeds the %d byte limit", fr.fs.MaxFileBytes()))
		}
		content = decoded
		if !image && filename == "" {
			return nil, unsupported(field+".filename", "required with file_data")
		}
	}
	if int64(len(content)) > fr.fs.MaxFileBytes() {
		return nil, unsupported(field, "file exceeds the configured size limit")
	}
	if len(content) == 0 {
		return nil, unsupported(field, "the file is empty")
	}
	if !allowedFileType(mime) {
		return nil, unsupported(field, "unsupported file type "+mime)
	}
	// The declared type must match the bytes: a PDF must start with the PDF signature, an image
	// must sniff as the declared image type.
	if mime == "application/pdf" && !strings.HasPrefix(string(content[:min(len(content), 5)]), "%PDF-") {
		return nil, unsupported(field, "the content is not a PDF although it is declared application/pdf")
	}
	if strings.HasPrefix(mime, "image/") && !strings.HasPrefix(http.DetectContentType(content), "image/") {
		return nil, unsupported(field, "the content is not an image although it is declared "+mime)
	}
	if image != strings.HasPrefix(mime, "image/") {
		return nil, unsupported(field, "an input_image block needs an image and an input_file block needs a document")
	}
	fr.total += int64(len(content))
	if fr.total > fr.fs.MaxTaskInputBytes() {
		return nil, unsupported(field, "attached files exceed the combined input size limit")
	}
	dataURL := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(content)
	if image {
		return map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURL}}, nil
	}
	if filename = filedata.SafeName(filename); filename == "" {
		filename = "file"
	}
	return map[string]any{"type": "file", "file": map[string]any{"filename": filename, "file_data": dataURL}}, nil
}
