package domain

import "errors"

// Sentinel errors returned by domain operations.
// Each maps to exactly one HTTP status via the central writeError handler (L18).
var (
	// ErrUnauthorized means no valid session was presented (HTTP 401).
	ErrUnauthorized = errors.New("unauthorized")

	// ErrForbidden means the session is valid but lacks permission (HTTP 403).
	ErrForbidden = errors.New("forbidden")

	// ErrNotFound means the requested resource does not exist (HTTP 404).
	ErrNotFound = errors.New("not found")

	// ErrConsentMissing means consent has not been recorded for this operation (HTTP 409).
	ErrConsentMissing = errors.New("consent missing")

	// ErrQuotaExceeded means the quota cap would be breached (HTTP 402).
	ErrQuotaExceeded = errors.New("quota exceeded")

	// ErrRateLimited means the request exceeds the rate limit (HTTP 429).
	ErrRateLimited = errors.New("rate limited")

	// ErrOversize means the declared or actual size exceeds the allowed maximum (HTTP 413).
	ErrOversize = errors.New("oversize")

	// ErrUnsupported means the content type or format is not in the allow-list (HTTP 415).
	ErrUnsupported = errors.New("unsupported")

	// ErrDuplicate means a unique constraint would be violated (HTTP 409).
	ErrDuplicate = errors.New("duplicate")

	// ErrConflict means the operation conflicts with current state (HTTP 409).
	ErrConflict = errors.New("conflict")
)
