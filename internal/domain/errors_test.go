package domain

import "testing"

func TestR2Errors_MapToSentinels(t *testing.T) {
	table := []struct {
		code string
		want error
	}{
		{"NoSuchKey", ErrNotFound},
		{"NotFound", ErrNotFound},
		{"EntityTooLarge", ErrOversize},
		{"SlowDown", ErrRateLimited},
		{"TooManyRequests", ErrRateLimited},
		{"AccessDenied", ErrForbidden},
	}
	for _, tc := range table {
		t.Run(tc.code, func(t *testing.T) {
			got := MapR2ErrorCode(tc.code)
			if got != tc.want {
				t.Errorf("MapR2ErrorCode(%q) = %v, want %v", tc.code, got, tc.want)
			}
		})
	}

	// Transient / retryable codes must return nil (no sentinel mapping).
	for _, code := range []string{"RequestTimeout", "ServiceUnavailable", "InternalError", ""} {
		if got := MapR2ErrorCode(code); got != nil {
			t.Errorf("MapR2ErrorCode(%q) = %v, want nil (retryable)", code, got)
		}
	}
}
