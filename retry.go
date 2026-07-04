package webhook

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Retry/backoff primitives — pure and injectable (the jitter source is a parameter) so callers are
// tested with no real timers. The transport decides WHICH requests are retry-safe (idempotency gating);
// this owns only the timing math + transient-status classification.

const (
	defaultMaxRetries = 2
	defaultTimeout    = 30 * time.Second
	backoffBase       = 500 * time.Millisecond
	backoffCap        = 8 * time.Second
	retryAfterCap     = 60 * time.Second
)

var (
	retryableStatuses = map[int]bool{429: true, 502: true, 503: true, 504: true}
	// ASCII digits only — strconv would reject Unicode numerics anyway, but this also rejects a sign.
	deltaSeconds = regexp.MustCompile(`^[0-9]+$`)
)

// backoff returns a capped exponential backoff with jitter (attempt is 1-based): half the capped delay
// is fixed and half is random, so concurrent clients don't synchronise yet never wait below half the cap.
func backoff(attempt int, randFn func() float64) time.Duration {
	exp := math.Pow(2, math.Max(0, float64(attempt-1)))
	capped := math.Min(float64(backoffCap), float64(backoffBase)*exp)
	return time.Duration(capped/2 + randFn()*(capped/2))
}

// isRetryableStatus reports whether an HTTP status is a transient failure. 500 is deliberately excluded.
func isRetryableStatus(status int) bool { return retryableStatuses[status] }

// parseRetryAfter parses a Retry-After header to a delay. Only the delta-seconds form is honoured; an
// HTTP-date, negative, or non-numeric value returns ok=false. The result is clamped to retryAfterCap.
func parseRetryAfter(value string) (time.Duration, bool) {
	trimmed := strings.TrimSpace(value)
	if !deltaSeconds.MatchString(trimmed) {
		return 0, false
	}
	secs, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0, false
	}
	d := time.Duration(secs) * time.Second
	if d > retryAfterCap {
		d = retryAfterCap
	}
	return d, true
}
