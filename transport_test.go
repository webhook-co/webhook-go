package webhook

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const testKey = "whk_test_key_abcdefghijklmnop"

// --- shared test helpers (visible to all _test.go files in this package) ---

type recordedReq struct {
	method string
	url    string
	body   string
	header http.Header
}

type rtItem struct {
	resp *http.Response
	err  error
}

type queueRT struct {
	items []rtItem
	reqs  []recordedReq
	i     int
}

func (q *queueRT) RoundTrip(r *http.Request) (*http.Response, error) {
	body := ""
	if r.Body != nil {
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		body = string(b)
	}
	q.reqs = append(q.reqs, recordedReq{r.Method, r.URL.String(), body, r.Header.Clone()})
	it := q.items[q.i]
	q.i++
	return it.resp, it.err
}

func jsonResp(status int, body string, kv ...string) rtItem {
	h := http.Header{"Content-Type": {"application/json"}}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return rtItem{resp: &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}}
}

func textResp(status int, body string) rtItem {
	h := http.Header{"Content-Type": {"text/plain"}}
	return rtItem{resp: &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}}
}

func emptyResp(status int) rtItem {
	return rtItem{resp: &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}}
}

func transportErr() rtItem { return rtItem{err: errors.New("dial tcp: connection refused")} }

func newTestClient(t *testing.T, items []rtItem, opts ...Option) (*Client, *queueRT, *[]time.Duration) {
	t.Helper()
	rt := &queueRT{items: items}
	all := append([]Option{WithHTTPClient(&http.Client{Transport: rt})}, opts...)
	c, err := NewClient(testKey, all...)
	if err != nil {
		t.Fatal(err)
	}
	var sleeps []time.Duration
	c.sleep = func(d time.Duration) { sleeps = append(sleeps, d) }
	c.rand = func() float64 { return 0 }
	return c, rt, &sleeps
}

// --- transport behaviour ---

func TestDoRequest_BearerGet(t *testing.T) {
	c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"ok":true}`)})
	body, err := c.doRequest(context.Background(), http.MethodGet, "/v1/whoami", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != `{"ok":true}` {
		t.Errorf("body = %s", body)
	}
	req := rt.reqs[0]
	if req.url != "https://api.webhook.co/v1/whoami" || req.method != "GET" {
		t.Errorf("req = %+v", req)
	}
	if req.header.Get("Authorization") != "Bearer "+testKey {
		t.Errorf("auth header = %q", req.header.Get("Authorization"))
	}
	if req.header.Get("Accept") != "application/json" {
		t.Errorf("accept = %q", req.header.Get("Accept"))
	}
}

func TestDoRequest_PostBody(t *testing.T) {
	c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{}`)})
	_, err := c.doRequest(context.Background(), http.MethodPost, "/v1/endpoints", map[string]string{"name": "x"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if rt.reqs[0].body != `{"name":"x"}` {
		t.Errorf("body = %q", rt.reqs[0].body)
	}
	if rt.reqs[0].header.Get("Content-Type") != "application/json" {
		t.Errorf("content-type missing")
	}
}

func TestDoRequest_NoBodyNoContentType(t *testing.T) {
	c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{}`)})
	_, _ = c.doRequest(context.Background(), http.MethodPost, "/v1/audit/verify", nil, true)
	if rt.reqs[0].header.Get("Content-Type") != "" {
		t.Errorf("content-type should be empty")
	}
}

func TestDoRequest_RetryIdempotent502(t *testing.T) {
	c, rt, sleeps := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`), jsonResp(200, `{"ok":1}`)})
	_, err := c.doRequest(context.Background(), http.MethodGet, "/v1/endpoints", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.reqs) != 2 || len(*sleeps) != 1 {
		t.Errorf("reqs=%d sleeps=%d", len(rt.reqs), len(*sleeps))
	}
}

func TestDoRequest_NoRetryNonIdempotent502(t *testing.T) {
	c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`)})
	_, err := c.doRequest(context.Background(), http.MethodPost, "/v1/endpoints", map[string]any{}, false)
	if !IsTargetUnreachable(err) || len(rt.reqs) != 1 {
		t.Errorf("err=%v reqs=%d", err, len(rt.reqs))
	}
}

func TestDoRequest_RetryTransport(t *testing.T) {
	c, rt, _ := newTestClient(t, []rtItem{transportErr(), jsonResp(200, `{"ok":1}`)})
	_, err := c.doRequest(context.Background(), http.MethodGet, "/v1/endpoints", nil, true)
	if err != nil || len(rt.reqs) != 2 {
		t.Errorf("err=%v reqs=%d", err, len(rt.reqs))
	}
}

func TestDoRequest_ConnectionErrorNonIdempotent(t *testing.T) {
	c, _, _ := newTestClient(t, []rtItem{transportErr()})
	_, err := c.doRequest(context.Background(), http.MethodPost, "/v1/endpoints", map[string]any{}, false)
	var ce *ConnectionError
	if !errors.As(err, &ce) {
		t.Errorf("want ConnectionError, got %v", err)
	}
}

func TestDoRequest_HonoursRetryAfter(t *testing.T) {
	c, _, sleeps := newTestClient(t, []rtItem{jsonResp(429, `{"error":"RATE_LIMITED","message":"slow"}`, "Retry-After", "7"), jsonResp(200, `{"ok":1}`)})
	_, _ = c.doRequest(context.Background(), http.MethodGet, "/v1/endpoints", nil, true)
	if len(*sleeps) != 1 || (*sleeps)[0] != 7*time.Second {
		t.Errorf("sleeps=%v", *sleeps)
	}
}

func TestDoRequest_GivesUpAfterMaxRetries(t *testing.T) {
	items := []rtItem{
		jsonResp(429, `{"error":"RATE_LIMITED","message":"s"}`),
		jsonResp(429, `{"error":"RATE_LIMITED","message":"s"}`),
		jsonResp(429, `{"error":"RATE_LIMITED","message":"s"}`),
	}
	c, rt, _ := newTestClient(t, items, WithMaxRetries(2))
	_, err := c.doRequest(context.Background(), http.MethodGet, "/v1/endpoints", nil, true)
	if !IsRateLimited(err) || len(rt.reqs) != 3 {
		t.Errorf("err=%v reqs=%d", err, len(rt.reqs))
	}
}

func TestDoRequest_RefreshesBearerOnce(t *testing.T) {
	c, rt, _ := newTestClient(t, []rtItem{emptyResp(401), jsonResp(200, `{"ok":1}`)},
		WithRefreshAuth(func(context.Context) (string, error) { return "whk_rotated_new_token", nil }))
	_, err := c.doRequest(context.Background(), http.MethodGet, "/v1/whoami", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if rt.reqs[0].header.Get("Authorization") != "Bearer "+testKey {
		t.Errorf("first bearer = %q", rt.reqs[0].header.Get("Authorization"))
	}
	if rt.reqs[1].header.Get("Authorization") != "Bearer whk_rotated_new_token" {
		t.Errorf("second bearer = %q", rt.reqs[1].header.Get("Authorization"))
	}
}

func TestDoRequest_RefreshDeclines(t *testing.T) {
	c, rt, _ := newTestClient(t, []rtItem{emptyResp(401)},
		WithRefreshAuth(func(context.Context) (string, error) { return "", nil }))
	_, err := c.doRequest(context.Background(), http.MethodGet, "/v1/whoami", nil, true)
	if !IsUnauthorized(err) || len(rt.reqs) != 1 {
		t.Errorf("err=%v reqs=%d", err, len(rt.reqs))
	}
}

func TestDoRequest_401NoRefresh(t *testing.T) {
	c, rt, _ := newTestClient(t, []rtItem{emptyResp(401)})
	_, err := c.doRequest(context.Background(), http.MethodGet, "/v1/whoami", nil, true)
	if !IsUnauthorized(err) || len(rt.reqs) != 1 {
		t.Errorf("err=%v reqs=%d", err, len(rt.reqs))
	}
}

func TestDoRequest_Empty403DefaultMessage(t *testing.T) {
	c, _, _ := newTestClient(t, []rtItem{emptyResp(403)})
	_, err := c.doRequest(context.Background(), http.MethodGet, "/v1/endpoints", nil, true)
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeForbidden || !strings.Contains(e.Message, "scope") {
		t.Errorf("err=%v", err)
	}
}

func TestDoRequest_TextPlain404(t *testing.T) {
	c, _, _ := newTestClient(t, []rtItem{textResp(404, "Not Found")})
	_, err := c.doRequest(context.Background(), http.MethodGet, "/v1/nope", nil, true)
	if !IsNotFound(err) {
		t.Errorf("err=%v", err)
	}
}

func TestDoRequest_ThreadsRequestID(t *testing.T) {
	c, _, _ := newTestClient(t, []rtItem{jsonResp(404, `{"error":"NOT_FOUND","message":"gone"}`, "X-Request-ID", "req_123")})
	_, err := c.doRequest(context.Background(), http.MethodGet, "/v1/endpoints/x", nil, true)
	var e *Error
	if !errors.As(err, &e) || e.RequestID != "req_123" {
		t.Errorf("err=%v", err)
	}
}

func TestDoRequest_RetryAfterOnNonRetried429(t *testing.T) {
	c, _, _ := newTestClient(t, []rtItem{jsonResp(429, `{"error":"RATE_LIMITED","message":"s"}`, "Retry-After", "12")})
	_, err := c.doRequest(context.Background(), http.MethodPost, "/v1/subscriptions", map[string]any{}, false)
	var e *Error
	if !errors.As(err, &e) || e.RetryAfter != 12*time.Second {
		t.Errorf("err=%v", err)
	}
}

func TestDoRequest_RedactsAPIKey(t *testing.T) {
	c, _, _ := newTestClient(t, []rtItem{jsonResp(400, `{"error":"VALIDATION_ERROR","message":"bad token `+testKey+` sent"}`)})
	_, err := c.doRequest(context.Background(), http.MethodGet, "/v1/endpoints", nil, true)
	if strings.Contains(err.Error(), testKey) || !strings.Contains(err.Error(), "[redacted]") {
		t.Errorf("err leaked key: %v", err)
	}
}

func TestDoRequest_DebugNoLeak(t *testing.T) {
	var seen []string
	c, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{"ok":1}`)}, WithDebug(func(s string) { seen = append(seen, s) }))
	_, _ = c.doRequest(context.Background(), http.MethodGet, "/v1/whoami", nil, true)
	if len(seen) == 0 {
		t.Errorf("no debug lines")
	}
	for _, line := range seen {
		if strings.Contains(line, testKey) {
			t.Errorf("debug leaked key: %q", line)
		}
	}
}

func TestDoRequest_RedactsRotatedBearer(t *testing.T) {
	rotated := "rotated-opaque-secret-not-whk-prefixed-123456"
	c, _, _ := newTestClient(t, []rtItem{emptyResp(401), jsonResp(400, `{"error":"VALIDATION_ERROR","message":"bad `+rotated+` sent"}`)},
		WithRefreshAuth(func(context.Context) (string, error) { return rotated, nil }))
	_, err := c.doRequest(context.Background(), http.MethodGet, "/v1/whoami", nil, true)
	if strings.Contains(err.Error(), rotated) {
		t.Errorf("rotated bearer leaked: %v", err)
	}
}

func TestDoRequest_DoesNotFollowRedirect(t *testing.T) {
	// A 302 from an injected redirect-following client must still be surfaced, not followed.
	resp := &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://evil.test/"}}, Body: io.NopCloser(strings.NewReader(""))}
	rt := &queueRT{items: []rtItem{{resp: resp}}}
	c, err := NewClient(testKey, WithHTTPClient(&http.Client{Transport: rt}))
	if err != nil {
		t.Fatal(err)
	}
	c.sleep = func(time.Duration) {}
	c.rand = func() float64 { return 0 }
	_, err = c.doRequest(context.Background(), http.MethodGet, "/v1/whoami", nil, true)
	var e *Error
	if !errors.As(err, &e) || e.Status != 302 {
		t.Errorf("redirect should surface as error, got %v", err)
	}
	if len(rt.reqs) != 1 {
		t.Errorf("redirect was followed: %d reqs", len(rt.reqs))
	}
}
