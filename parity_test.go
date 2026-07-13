package webhook

// Behaviour tests for the methods added by the SDK parity lane. The route-coverage ratchet
// (spec_coverage_test.go) proves each method REACHES its route; these prove it behaves correctly —
// retry semantics, and the ack-by-cursor round-trip that the TS port got wrong.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// stub records every request and replies with the given body.
func stub(t *testing.T, body string, status int) (*Client, *[]*http.Request) {
	t.Helper()
	var got []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Clone(context.Background()))
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient("whk_parity_test_key_abcdefgh", WithBaseURL(srv.URL), WithMaxRetries(2))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return c, &got
}

// A reveal is a bearer-credential DISCLOSURE: it writes a tamper-evident audit row and is rate-limited, so
// a blind retry would double-audit. It must be sent non-idempotent — exactly one attempt, even on a 502.
func TestRevealIngestUrlIsNotRetried(t *testing.T) {
	c, got := stub(t, `{"error":"TARGET_UNREACHABLE","message":"x"}`, http.StatusBadGateway)
	if _, err := c.Endpoints.RevealIngestUrl(context.Background(), testID); err == nil {
		t.Fatal("expected an error from a 502")
	}
	if len(*got) != 1 {
		t.Fatalf("reveal must not be retried: got %d attempts, want 1", len(*got))
	}
	if (*got)[0].Method != http.MethodPost {
		t.Errorf("want POST, got %s", (*got)[0].Method)
	}
}

// A nil IngestUrl means the endpoint predates sealed storage — its plaintext is gone. Callers must be able
// to distinguish that from a URL, so it stays a *string rather than "".
func TestRevealIngestUrlNilForPreSealedEndpoint(t *testing.T) {
	c, _ := stub(t, `{"ingestUrl":null}`, http.StatusOK)
	res, err := c.Endpoints.RevealIngestUrl(context.Background(), testID)
	if err != nil {
		t.Fatalf("reveal: %v", err)
	}
	if res.IngestUrl != nil {
		t.Errorf("want nil IngestUrl, got %q", *res.IngestUrl)
	}
}

// events.Delete is idempotent (re-deleting is a no-op), so a transient failure IS retried.
func TestEventsDeleteIsRetried(t *testing.T) {
	c, got := stub(t, `{"error":"TARGET_UNREACHABLE","message":"x"}`, http.StatusBadGateway)
	if _, err := c.Events.Delete(context.Background(), testID); err == nil {
		t.Fatal("expected an error from a 502")
	}
	if len(*got) < 2 {
		t.Fatalf("events.Delete is idempotent and must be retried: got %d attempts", len(*got))
	}
}

// Each Create mints a NEW trigger, so it must never be blind-retried.
func TestTriggersCreateIsNotRetried(t *testing.T) {
	c, got := stub(t, `{"error":"TARGET_UNREACHABLE","message":"x"}`, http.StatusBadGateway)
	if _, err := c.Triggers.Create(context.Background(), TriggersCreateParams{EndpointID: testID}); err == nil {
		t.Fatal("expected an error from a 502")
	}
	if len(*got) != 1 {
		t.Fatalf("triggers.Create must not be retried: got %d attempts, want 1", len(*got))
	}
}

// The ack-by-cursor loop from the Wait docstring must actually work: a caught-up page returns
// NextCursor == nil, and the contract makes the cursor input nullable so THAT value feeds straight back in.
// If nil were serialised we would send a literal "null"/"<nil>" and earn a VALIDATION_ERROR.
func TestTriggersWaitRoundTripsACaughtUpNilCursor(t *testing.T) {
	bodies := []string{
		`{"events":[],"nextCursor":"c1","caughtUp":false}`,
		`{"events":[],"nextCursor":null,"caughtUp":true}`,
		`{"events":[],"nextCursor":null,"caughtUp":true}`,
	}
	var queries []string
	i := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		w.Header().Set("content-type", "application/json")
		body := bodies[len(bodies)-1]
		if i < len(bodies) {
			body = bodies[i]
		}
		i++
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c, err := NewClient("whk_parity_test_key_abcdefgh", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	var cursor *string
	for n := 0; n < 3; n++ {
		page, err := c.Triggers.Wait(context.Background(), testID, TriggersWaitParams{Cursor: cursor})
		if err != nil {
			t.Fatalf("wait %d: %v", n, err)
		}
		cursor = page.NextCursor // nil once caught up — must be accepted on the next call
	}

	if strings.Contains(queries[0], "cursor") {
		t.Errorf("first call must send no cursor, got %q", queries[0])
	}
	if !strings.Contains(queries[1], "cursor=c1") {
		t.Errorf("second call must resume from c1, got %q", queries[1])
	}
	if strings.Contains(queries[2], "cursor") {
		t.Errorf("a caught-up nil cursor must be OMITTED, never sent: got %q", queries[2])
	}
}

// The API's boolParam accepts ONLY "true"/"1"/"false"/"0" and SILENTLY IGNORES anything else, falling back
// to the server default (IncludeBody=true). A caller asking for summary-only must actually get it.
func TestTriggersWaitSendsLowercaseBooleans(t *testing.T) {
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"events":[],"nextCursor":null,"caughtUp":true}`))
	}))
	defer srv.Close()

	c, err := NewClient("whk_parity_test_key_abcdefgh", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	no := false
	limit := 10
	maxBytes := 4096
	if _, err := c.Triggers.Wait(context.Background(), testID, TriggersWaitParams{
		IncludeBody:  &no,
		Limit:        &limit,
		MaxBodyBytes: &maxBytes,
	}); err != nil {
		t.Fatalf("wait: %v", err)
	}
	for _, want := range []string{"includeBody=false", "limit=10", "maxBodyBytes=4096"} {
		if !strings.Contains(query, want) {
			t.Errorf("query %q is missing %q", query, want)
		}
	}
}
