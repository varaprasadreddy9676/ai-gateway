package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	filedata "github.com/varaprasadreddy9676/ai-gateway/internal/files"
)

func (s *Server) fileStore() (*filedata.Store, error) {
	return filedata.New(s.Store.DB, filedata.ConfigFromEnv())
}

func (s *Server) fileRoutes() http.Handler {
	r := chi.NewRouter()
	r.Post("/", s.uploadFiles)
	r.Get("/{id}", s.getFile)
	r.Get("/{id}/content", s.getFileContent)
	r.Delete("/{id}", s.deleteFile)
	return r
}

type uploadedFile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func (s *Server) uploadFiles(w http.ResponseWriter, r *http.Request) {
	fs, err := s.fileStore()
	if err != nil {
		internalError(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, fs.MaxTaskInputBytes()+8<<20)
	if err = r.ParseMultipartForm(8 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			fail(w, r, 413, "files_too_large", "multipart request exceeds the configured limit", nil)
		} else {
			fail(w, r, 400, "invalid_multipart", "invalid or oversized multipart request", nil)
		}
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	var requestBytes int64
	for _, headers := range r.MultipartForm.File {
		for _, header := range headers {
			if header.Size > fs.MaxFileBytes() {
				fail(w, r, 413, "file_too_large", "file exceeds the configured size limit", nil)
				return
			}
			requestBytes += header.Size
			if requestBytes > fs.MaxTaskInputBytes() {
				fail(w, r, 413, "files_too_large", "uploaded files exceed the configured combined size limit", nil)
				return
			}
		}
	}
	var created []uploadedFile
	for _, headers := range r.MultipartForm.File {
		for _, header := range headers {
			part, err := header.Open()
			if err != nil {
				fail(w, r, 400, "invalid_file", "uploaded file could not be read", nil)
				return
			}
			m, saveErr := saveMultipart(r, fs, part, header)
			closeErr := part.Close()
			if saveErr != nil {
				if errors.Is(saveErr, filedata.ErrQuotaExceeded) {
					fail(w, r, 413, "quota_exceeded", "application upload quota exceeded", nil)
				} else if errors.Is(saveErr, filedata.ErrTooLarge) {
					fail(w, r, 413, "file_too_large", "file exceeds the configured size limit", nil)
				} else {
					internalError(w, r)
				}
				return
			}
			if closeErr != nil {
				internalError(w, r)
				return
			}
			created = append(created, uploadedFile{m.ID, m.Name, m.Size})
		}
	}
	if len(created) == 0 {
		fail(w, r, 400, "missing_files", "at least one file is required", nil)
		return
	}
	writeJSON(w, 201, created)
}

func saveMultipart(r *http.Request, fs *filedata.Store, src multipart.File, h *multipart.FileHeader) (filedata.Metadata, error) {
	buf := make([]byte, 512)
	n, _ := io.ReadFull(src, buf)
	contentType := filedata.DetectContentType(buf[:n])
	return fs.Save(r.Context(), appID(r), "", "input", h.Filename, contentType, io.MultiReader(bytes.NewReader(buf[:n]), src))
}

func (s *Server) getFile(w http.ResponseWriter, r *http.Request) {
	fs, err := s.fileStore()
	if err != nil {
		internalError(w, r)
		return
	}
	m, _, err := fs.Live(r.Context(), appID(r), chi.URLParam(r, "id"))
	if fileNotFound(err) {
		fail(w, r, 404, "not_found", "file not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, m)
}

func (s *Server) getFileContent(w http.ResponseWriter, r *http.Request) {
	fs, err := s.fileStore()
	if err != nil {
		internalError(w, r)
		return
	}
	m, f, err := fs.Open(r.Context(), appID(r), chi.URLParam(r, "id"))
	if fileNotFound(err) {
		fail(w, r, 404, "not_found", "file not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", m.ContentType)
	w.Header().Set("Content-Length", strconv.FormatInt(m.Size, 10))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filedata.SafeName(m.Name)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = io.Copy(w, f)
}

func (s *Server) adminTaskFileContent(w http.ResponseWriter, r *http.Request) {
	taskID, fileID := chi.URLParam(r, "id"), chi.URLParam(r, "fileID")
	var applicationID string
	var allowed bool
	if err := s.Store.DB.QueryRow(r.Context(), `SELECT application_id,($2=ANY(file_ids)) FROM tasks WHERE id=$1`, taskID, fileID).Scan(&applicationID, &allowed); err != nil {
		fail(w, r, 404, "not_found", "file not found", nil)
		return
	}
	if !checkAppAccess(w, r, applicationID) {
		return
	}
	fs, err := s.fileStore()
	if err != nil {
		internalError(w, r)
		return
	}
	m, f, err := fs.Open(r.Context(), applicationID, fileID)
	if fileNotFound(err) {
		fail(w, r, 404, "not_found", "file not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	if (m.Kind == "input" && !allowed) || (m.Kind == "artifact" && (m.TaskID == nil || *m.TaskID != taskID)) {
		f.Close()
		fail(w, r, 404, "not_found", "file not found", nil)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", m.ContentType)
	w.Header().Set("Content-Length", strconv.FormatInt(m.Size, 10))
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", filedata.SafeName(m.Name)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = io.Copy(w, f)
}

func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) {
	fs, err := s.fileStore()
	if err != nil {
		internalError(w, r)
		return
	}
	err = fs.Delete(r.Context(), appID(r), chi.URLParam(r, "id"))
	if fileNotFound(err) {
		fail(w, r, 404, "not_found", "file not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// taskArtifacts is the task API helper intended for GET /v1/tasks/{id}/artifacts.
func (s *Server) TaskArtifacts(w http.ResponseWriter, r *http.Request) {
	fs, err := s.fileStore()
	if err != nil {
		internalError(w, r)
		return
	}
	var owned bool
	if err := s.Store.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND application_id=$2)`, chi.URLParam(r, "id"), appID(r)).Scan(&owned); err != nil {
		internalError(w, r)
		return
	}
	if !owned {
		fail(w, r, 404, "not_found", "task not found", nil)
		return
	}
	var tpl struct {
		ID, Digest, Effective *string
		Version               *int
	}
	_ = s.Store.DB.QueryRow(r.Context(), `SELECT input->'template'->>'id', (input->'template'->>'version')::int, input->'template'->>'template_digest', input->'template'->>'effective_digest' FROM tasks WHERE id=$1`, chi.URLParam(r, "id")).Scan(&tpl.ID, &tpl.Version, &tpl.Digest, &tpl.Effective)
	if tpl.ID != nil && tpl.Version != nil && tpl.Digest != nil && tpl.Effective != nil {
		w.Header().Set("X-Template-Id", *tpl.ID)
		w.Header().Set("X-Template-Version", strconv.Itoa(*tpl.Version))
		w.Header().Set("X-Template-Digest", *tpl.Digest)
		w.Header().Set("X-Template-Effective-Digest", *tpl.Effective)
	}
	out, err := fs.ListArtifacts(r.Context(), appID(r), chi.URLParam(r, "id"))
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, out)
}

func fileNotFound(err error) bool { return errors.Is(err, filedata.ErrNotFound) }
