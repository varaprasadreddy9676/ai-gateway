package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
)

// importFile copies the bytes of an uploaded file (/v1/files) into a workspace path. The file must belong
// to the calling application and be live (not deleted or expired); anything else is a 404 so another
// application's file ids cannot be probed. The copy goes through the same atomic write as PUT, so quota,
// the revision check and the per-file limit all apply, and the result is a normal workspace file.
func (s *Server) importWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		FileID           string `json:"file_id"`
		Path             string `json:"path"`
		ExpectedRevision *int64 `json:"expected_revision"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil || in.FileID == "" || in.Path == "" {
		fail(w, r, 400, "invalid_request", "body must be {file_id, path, expected_revision?}", nil)
		return
	}
	if _, ok := cleanRelPath(in.Path); !ok {
		fail(w, r, 400, "invalid_path", "path must be a plain workspace-relative path without '.', '..', empty segments or backslashes", map[string]string{"field": "path"})
		return
	}
	if _, ok := s.loadWorkspace(w, r); !ok {
		return
	}
	fs, err := s.fileStore()
	if err != nil {
		internalError(w, r)
		return
	}
	_, f, err := fs.Open(r.Context(), appID(r), in.FileID)
	if fileNotFound(err) {
		fail(w, r, 404, "file_not_found", "file not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	defer f.Close()

	nr := r.Clone(r.Context())
	nr.Body = io.NopCloser(f)
	nr.Method = http.MethodPut
	nr.ContentLength = -1
	nr.Header = r.Header.Clone()
	nr.Header.Del("Content-Type")
	nr.Header.Del("X-Expected-Revision")
	if in.ExpectedRevision != nil {
		nr.Header.Set("X-Expected-Revision", strconv.FormatInt(*in.ExpectedRevision, 10))
	}
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", chi.URLParam(r, "id"))
	rc.URLParams.Add("*", in.Path)
	nr = nr.WithContext(context.WithValue(nr.Context(), chi.RouteCtxKey, rc))
	s.workspaceMutate(w, nr, mutation{})
}
