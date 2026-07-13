package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// The hardened request path shared by every method. It injects the bearer, bounds each request with a
// timeout, retries only IDEMPOTENT requests on transient failures (jittered backoff honouring
// Retry-After), performs a single reactive 401 bearer refresh, and resolves every non-2xx response into
// a typed error. Redirects are never followed (the http.Client's CheckRedirect returns ErrUseLastResponse),
// so the Authorization header can't be replayed cross-origin. Every human-facing string is redacted.

var webhookCodes = map[string]bool{
	CodeValidation: true, CodeUnauthorized: true, CodeForbidden: true, CodeNotFound: true,
	CodeEndpointPaused: true, CodeRateLimited: true, CodeTargetUnreachable: true,
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// doRequest executes a request and returns the raw response body on success.
func (c *Client) doRequest(ctx context.Context, method, path string, body any, idempotent bool) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	bearer := c.apiKey
	refreshed := false
	secrets := []string{c.apiKey}
	redact := newRedactor(secrets)
	debug := func(line string) {
		if c.onDebug != nil {
			c.onDebug(redact(line))
		}
	}

	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, &ConfigError{Message: "failed to encode request body"}
		}
	}

	for attempt := 0; ; attempt++ {
		isLast := attempt >= c.maxRetries
		debug(fmt.Sprintf("%s %s attempt=%d", method, path, attempt+1))

		reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
		var reqBody io.Reader
		if payload != nil {
			reqBody = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(reqCtx, method, c.baseURL+path, reqBody)
		if err != nil {
			cancel()
			return nil, &ConfigError{Message: "invalid request: " + err.Error()}
		}
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("Accept", "application/json")
		// Identify the client + version, so the API can ride a version advisory back on a response we
		// already asked for — instead of this SDK polling the module proxy from inside your service.
		req.Header.Set("User-Agent", userAgent())
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.httpClient.Do(req)
		if err == nil {
			// Surface the advisory (at most once) regardless of status: a client too old to work is
			// precisely the one seeing errors, so advising only on 2xx would miss exactly those people.
			c.advisory.report(resp.Header.Get(advisoryHeader), resp.Header.Get(deprecationHeader))
		}
		if err != nil {
			cancel()
			if idempotent && !isLast {
				d := backoff(attempt+1, c.rand)
				debug("transport failure; retrying")
				c.sleep(d)
				continue
			}
			return nil, &ConnectionError{BaseURL: c.baseURL}
		}
		respBody, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		if readErr != nil {
			if idempotent && !isLast {
				c.sleep(backoff(attempt+1, c.rand))
				continue
			}
			return nil, &ConnectionError{BaseURL: c.baseURL}
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return respBody, nil
		}

		// A 401 → one silent refresh + retry (any method; a 401 means the request was rejected, not
		// processed). The refreshed retry is not a spent attempt, so the counter is not advanced.
		if resp.StatusCode == 401 && c.refreshAuth != nil && !refreshed {
			refreshed = true
			next, rerr := c.refreshAuth(ctx)
			if rerr == nil && next != "" {
				bearer = next
				secrets = append(secrets, next)
				redact = newRedactor(secrets)
				debug("refreshed bearer; retrying")
				attempt--
				continue
			}
		}

		if idempotent && !isLast && isRetryableStatus(resp.StatusCode) {
			d, ok := parseRetryAfter(resp.Header.Get("Retry-After"))
			if !ok {
				d = backoff(attempt+1, c.rand)
			}
			debug("transient status; retrying")
			c.sleep(d)
			continue
		}

		return nil, buildResponseError(resp.StatusCode, resp.Header, respBody, redact)
	}
}

func buildResponseError(status int, header http.Header, body []byte, redact func(string) string) error {
	requestID := header.Get("X-Request-ID")
	var retryAfter time.Duration
	if status == 429 {
		if d, ok := parseRetryAfter(header.Get("Retry-After")); ok {
			retryAfter = d
		}
	}
	code, message := "", ""
	if strings.Contains(header.Get("Content-Type"), "application/json") {
		var env struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(body, &env) == nil {
			if webhookCodes[env.Error] {
				code = env.Error
			}
			if env.Message != "" {
				message = redact(env.Message)
			}
		}
	} else if text := strings.TrimSpace(string(body)); text != "" {
		message = redact(text)
	}
	return errorFromResponse(status, code, message, requestID, retryAfter)
}

// decode unmarshals a successful response body into T; a malformed body is an unexpected-response error.
func decode[T any](body []byte) (T, error) {
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		var zero T
		return zero, &Error{Message: "the API returned a malformed response"}
	}
	return v, nil
}
