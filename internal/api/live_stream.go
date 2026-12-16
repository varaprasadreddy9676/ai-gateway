package api

import "net/http"

// liveTranscriptionCapabilities reports what live transcription this gateway can serve. No provider
// adapter is wired in yet, so every handshake is refused explicitly (before any audio) rather than
// accepted and silently failing. The protocol core lives in internal/livestream.
func (s *Server) liveTranscriptionCapabilities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"protocol_version":  1,
		"supported":         false,
		"reason":            "no configured provider supports live streaming transcription",
		"operations":        []string{},
		"resumable":         false,
		"batch_alternative": "/v1/audio/transcriptions",
	})
}

func (s *Server) liveTranscriptionStream(w http.ResponseWriter, r *http.Request) {
	fail(w, r, http.StatusNotImplemented, "unsupported_provider", "live streaming transcription is not available: no configured provider supports it. Use POST /v1/audio/transcriptions for recorded audio.", map[string]any{"capabilities": "/v1/audio/transcriptions/stream/capabilities"})
}
