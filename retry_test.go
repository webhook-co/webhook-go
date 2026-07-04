package webhook

import (
	"testing"
	"time"
)

func TestBackoff(t *testing.T) {
	if got := backoff(1, func() float64 { return 0 }); got != backoffBase/2 {
		t.Errorf("attempt 1 zero-jitter: got %v, want %v", got, backoffBase/2)
	}
	if got := backoff(1, func() float64 { return 1 }); got != backoffBase {
		t.Errorf("attempt 1 max-jitter: got %v, want %v", got, backoffBase)
	}
	if got := backoff(2, func() float64 { return 0 }); got != backoffBase {
		t.Errorf("attempt 2 zero-jitter: got %v, want %v", got, backoffBase)
	}
	if got := backoff(50, func() float64 { return 1 }); got != backoffCap {
		t.Errorf("cap max-jitter: got %v, want %v", got, backoffCap)
	}
	if got := backoff(50, func() float64 { return 0 }); got != backoffCap/2 {
		t.Errorf("cap zero-jitter: got %v, want %v", got, backoffCap/2)
	}
}

func TestIsRetryableStatus(t *testing.T) {
	for _, s := range []int{429, 502, 503, 504} {
		if !isRetryableStatus(s) {
			t.Errorf("status %d should be retryable", s)
		}
	}
	for _, s := range []int{200, 400, 401, 403, 404, 409, 500} {
		if isRetryableStatus(s) {
			t.Errorf("status %d should not be retryable", s)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"5", 5 * time.Second, true},
		{"0", 0, true},
		{"  3  ", 3 * time.Second, true},
		{"99999", retryAfterCap, true},
		{"", 0, false},
		{"soon", 0, false},
		{"-1", 0, false},
		{"²", 0, false},
		{"Wed, 21 Oct 2015 07:28:00 GMT", 0, false},
	}
	for _, tt := range tests {
		got, ok := parseRetryAfter(tt.in)
		if ok != tt.ok || got != tt.want {
			t.Errorf("parseRetryAfter(%q) = (%v, %v), want (%v, %v)", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}
