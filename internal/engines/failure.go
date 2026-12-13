package engines

import (
	"errors"
	"fmt"
	"strings"
)

// FailureKind classifies why an engine run failed.
type FailureKind string

const (
	FailureUnknown        FailureKind = "unknown"
	FailureAuth           FailureKind = "auth"
	FailureRateLimited    FailureKind = "rate_limited"
	FailureTimeout        FailureKind = "timeout"
	FailureInvalidRequest FailureKind = "invalid_request"
	FailureEngine         FailureKind = "engine"
	// FailureInvalidOutput means the model answered, but not in the requested schema.
	FailureInvalidOutput FailureKind = "invalid_output"
)

// Failure is a classified engine run failure. Account faults may succeed on another account;
// everything else is reported without a cooldown or a fallback.
type Failure struct {
	Engine  string
	Kind    FailureKind
	Message string
	// ExitCode is the CLI's exit status, zero when the process did not fail.
	ExitCode int64
}

func (f *Failure) Error() string {
	if f.Engine == "" {
		return f.Message
	}
	if f.Message == "" {
		return f.Engine + " failed"
	}
	return fmt.Sprintf("%s reported: %s", f.Engine, f.Message)
}

// AccountFault reports whether trying another account can succeed for this failure.
func (f *Failure) AccountFault() bool {
	return f.Kind == FailureAuth || f.Kind == FailureRateLimited
}

// NewFailure classifies message and builds a Failure for engine.
func NewFailure(engine, message string) *Failure {
	return &Failure{Engine: engine, Kind: Classify(message), Message: message}
}

// KindOf returns the kind carried by err, or FailureUnknown.
func KindOf(err error) FailureKind {
	var failure *Failure
	if errors.As(err, &failure) && failure.Kind != "" {
		return failure.Kind
	}
	return FailureUnknown
}

// Classification patterns are lower case. Account faults are checked first because they decide
// cooldown and fallback, so a false positive costs a healthy account a cooldown.
var (
	authFailurePatterns = []string{
		"authentication expired", "authentication failed", "not authenticated",
		"not logged in", "please log in", "log in again", "login required", "sign in again",
		"invalid api key", "incorrect api key", "invalid key",
		"unauthorized", "http 401", "status 401", "oauth token", "token has expired",
		"session expired", "credentials", "credential expired",
	}
	rateLimitFailurePatterns = []string{
		"rate limit", "rate-limit", "too many requests", "http 429", "status 429",
		"429 too many", "quota exceeded", "usage limit", "resource exhausted",
		"overloaded", "try again later",
	}
	timeoutFailurePatterns = []string{"timed out", "timeout", "deadline exceeded"}
	invalidFailurePatterns = []string{
		"not supported", "unsupported model", "invalid model", "model not found",
		"does not have access to model", "context length", "context window",
		"maximum context", "400 bad request", "invalid request", "invalid parameter", "invalid schema", "invalid_request_error",
	}
)

// Classify maps engine error text to a kind. Unrecognised text stays unknown and is never
// treated as an account fault.
func Classify(message string) FailureKind {
	text := strings.ToLower(message)
	switch {
	case containsAny(text, authFailurePatterns):
		return FailureAuth
	case containsAny(text, rateLimitFailurePatterns):
		return FailureRateLimited
	case containsAny(text, timeoutFailurePatterns):
		return FailureTimeout
	case containsAny(text, invalidFailurePatterns):
		return FailureInvalidRequest
	}
	return FailureUnknown
}

func containsAny(text string, patterns []string) bool {
	for _, pattern := range patterns {
		if strings.Contains(text, pattern) {
			return true
		}
	}
	return false
}
