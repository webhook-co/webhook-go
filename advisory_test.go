package webhook

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUserAgentIdentifiesClientAndVersion(t *testing.T) {
	ua := userAgent()
	if !strings.HasPrefix(ua, "webhook-co-go/"+Version+" ") {
		t.Errorf("user-agent must lead with the client id and version, got %q", ua)
	}
}

func TestParseAdvisory(t *testing.T) {
	a := parseAdvisory("update-available; current=0.2.0; latest=0.3.0", "")
	if a == nil || a.Current != "0.2.0" || a.Latest != "0.3.0" || a.Deprecated {
		t.Fatalf("bad parse: %+v", a)
	}

	d := parseAdvisory("deprecated; current=0.1.0; latest=0.3.0", "true")
	if d == nil || !d.Deprecated || !strings.Contains(d.Message, "no longer supported") {
		t.Fatalf("a deprecation must be louder than an update: %+v", d)
	}

	// The server is not this SDK's parser: garbage must yield nothing, never a panic.
	for _, bad := range []string{"", "garbage", "update-available", "update-available; current=; latest="} {
		if got := parseAdvisory(bad, ""); got != nil {
			t.Errorf("parseAdvisory(%q) = %+v, want nil", bad, got)
		}
	}
}

func TestReporterFiresAtMostOnce(t *testing.T) {
	var seen []Advisory
	r := &advisoryReporter{onAdvisory: func(a Advisory) { seen = append(seen, a) }}
	for i := 0; i < 5; i++ {
		r.report("update-available; current=0.2.0; latest=0.3.0", "")
	}
	if len(seen) != 1 {
		t.Errorf("a per-request nag is a bug: got %d reports, want 1", len(seen))
	}
}

func TestReporterCanBeSilenced(t *testing.T) {
	var warned []string
	r := &advisoryReporter{silent: true, warn: func(m string) { warned = append(warned, m) }}
	r.report("deprecated; current=0.1.0; latest=0.3.0", "true")
	if len(warned) != 0 {
		t.Errorf("silent reporter must say nothing, got %v", warned)
	}
}

// The caller's logging bug must not become a failed API call.
func TestReporterSurvivesAPanickingHandler(t *testing.T) {
	r := &advisoryReporter{onAdvisory: func(Advisory) { panic("caller's bug") }}
	r.report("update-available; current=0.2.0; latest=0.3.0", "") // must not panic
}

// End to end through the real client: we identify ourselves, the server rides an advisory on a response we
// already asked for, and we surface it exactly once.
func TestAdvisoryEndToEnd(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.Header().Set("content-type", "application/json")
		w.Header().Set("X-Webhook-Advisory", "update-available; current=0.0.0; latest=9.9.9")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	var seen []Advisory
	c, err := NewClient("whk_advisory_test_key_abc",
		WithBaseURL(srv.URL),
		WithAdvisoryHandler(func(a Advisory) { seen = append(seen, a) }),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := c.Whoami(ctx); err != nil {
			t.Fatalf("whoami: %v", err)
		}
	}

	if !strings.HasPrefix(gotUA, "webhook-co-go/") {
		t.Errorf("the server must be able to recognise us; got user-agent %q", gotUA)
	}
	if len(seen) != 1 {
		t.Fatalf("advisory must fire once per client, not per request: got %d", len(seen))
	}
	if seen[0].Latest != "9.9.9" {
		t.Errorf("unexpected advisory: %+v", seen[0])
	}
}

func TestNoAdvisoryHeaderMeansSilence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	var seen []Advisory
	c, _ := NewClient("whk_advisory_test_key_abc", WithBaseURL(srv.URL),
		WithAdvisoryHandler(func(a Advisory) { seen = append(seen, a) }))
	if _, err := c.Whoami(context.Background()); err != nil {
		t.Fatalf("whoami: %v", err)
	}
	if len(seen) != 0 {
		t.Errorf("the common case must be silent, got %+v", seen)
	}
}
