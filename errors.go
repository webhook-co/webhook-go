package webhook

import (
	"errors"
	"fmt"
	"time"
)

// Capability error codes — the API's stable, machine-readable error codes.
const (
	CodeValidation        = "VALIDATION_ERROR"
	CodeUnauthorized      = "UNAUTHORIZED"
	CodeForbidden         = "FORBIDDEN"
	CodeNotFound          = "NOT_FOUND"
	CodeEndpointPaused    = "ENDPOINT_PAUSED"
	CodeRateLimited       = "RATE_LIMITED"
	CodeTargetUnreachable = "TARGET_UNREACHABLE"
)

var statusToCode = map[int]string{
	400: CodeValidation,
	401: CodeUnauthorized,
	403: CodeForbidden,
	404: CodeNotFound,
	409: CodeEndpointPaused,
	429: CodeRateLimited,
	502: CodeTargetUnreachable,
}

var defaultMessage = map[string]string{
	CodeUnauthorized:      "authentication failed — the API key is invalid, expired, or revoked",
	CodeForbidden:         "the API key is missing a required scope for this action",
	CodeNotFound:          "the requested resource was not found",
	CodeValidation:        "the request was rejected as invalid",
	CodeRateLimited:       "rate limited — retry after a short delay",
	CodeEndpointPaused:    "the endpoint is paused",
	CodeTargetUnreachable: "the delivery target was unreachable",
}

// Error is an API error response. Inspect Code (a capability code, or "" for an unexpected/unmodelled
// response) and Status; use errors.As to extract it, or the Is* helpers to narrow by code.
type Error struct {
	Status     int
	Code       string
	Message    string
	RequestID  string
	RetryAfter time.Duration // set for a rate-limit error
}

func (e *Error) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("webhook: %s (%s, HTTP %d)", e.Message, e.Code, e.Status)
	}
	return fmt.Sprintf("webhook: %s (HTTP %d)", e.Message, e.Status)
}

// ConnectionError means the request never reached the server (a transport failure or a timeout).
type ConnectionError struct{ BaseURL string }

func (e *ConnectionError) Error() string {
	return fmt.Sprintf("webhook: could not reach the API at %s", e.BaseURL)
}

// ConfigError means the client was constructed with invalid options.
type ConfigError struct{ Message string }

func (e *ConfigError) Error() string { return "webhook: " + e.Message }

// errorFromResponse builds the typed error for a failed response (message already redacted by the caller).
func errorFromResponse(status int, code, message, requestID string, retryAfter time.Duration) *Error {
	if code == "" {
		code = statusToCode[status]
	}
	if message == "" {
		if m, ok := defaultMessage[code]; ok {
			message = m
		} else {
			message = fmt.Sprintf("the API returned an unexpected response (HTTP %d)", status)
		}
	}
	return &Error{Status: status, Code: code, Message: message, RequestID: requestID, RetryAfter: retryAfter}
}

func codeIs(err error, code string) bool {
	var e *Error
	if errors.As(err, &e) {
		return e.Code == code
	}
	return false
}

// IsUnauthorized reports whether err is a 401 (invalid/expired/revoked credential).
func IsUnauthorized(err error) bool { return codeIs(err, CodeUnauthorized) }

// IsForbidden reports whether err is a 403 (missing scope).
func IsForbidden(err error) bool { return codeIs(err, CodeForbidden) }

// IsNotFound reports whether err is a 404.
func IsNotFound(err error) bool { return codeIs(err, CodeNotFound) }

// IsValidation reports whether err is a 400 (invalid request).
func IsValidation(err error) bool { return codeIs(err, CodeValidation) }

// IsRateLimited reports whether err is a 429; inspect (*Error).RetryAfter.
func IsRateLimited(err error) bool { return codeIs(err, CodeRateLimited) }

// IsEndpointPaused reports whether err is a 409 (endpoint paused).
func IsEndpointPaused(err error) bool { return codeIs(err, CodeEndpointPaused) }

// IsTargetUnreachable reports whether err is a 502 (delivery target unreachable).
func IsTargetUnreachable(err error) bool { return codeIs(err, CodeTargetUnreachable) }
