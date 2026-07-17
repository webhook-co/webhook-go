package webhook

// The SDK route-coverage RATCHET (Go) — the twin of the TS and Python ones in the monorepo.
//
// Every route in the OpenAPI spec MUST be reachable from a public SDK method, or be listed in exemptions
// WITH A REASON. This exists because nothing enforced SDK coverage: endpoints.revealIngestUrl shipped on the
// api, cli and mcp surfaces, but no SDK ever got a method — so "the ingest URL is re-readable" stayed
// accidentally FALSE for SDK users, and the stale "capture it now" docs stayed accidentally TRUE.
//
// Coverage is EXECUTABLE, not declared: each covered route maps to a call that actually INVOKES the SDK
// method against a stub transport, and the test asserts the request really landed on that route with that
// HTTP method. A hand-kept list of "routes we cover" can lie (add the route, forget the method); a call that
// must issue the request cannot.
//
// The spec is VENDORED (testdata/openapi.json) because this repo cannot reach the monorepo. A monorepo CI
// job fails if this copy drifts from the live spec — otherwise a stale vendored spec would silently disarm
// this ratchet, which is the exact failure mode (a guard that never sees new input) that let the reveal gap
// happen in the first place.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Routes with no SDK method yet. DELETE an entry as you implement it — never add one without a reason.
// EMPTY: the Go SDK now reaches every route in the spec.
var exemptions = map[string]string{}

const testID = "11111111-1111-4111-8111-111111111111"

// coveredCall invokes the SDK method for a route. It MUST issue exactly one request, to that route.
type coveredCall struct {
	body string
	call func(ctx context.Context, c *Client) error
}

func coveredRoutes() map[string]coveredCall {
	ok := `{}`
	items := `{"items":[]}`
	page := `{"items":[],"nextCursor":null}`
	return map[string]coveredCall{
		"GET /v1/endpoints": {page, func(ctx context.Context, c *Client) error {
			_, _, err := c.Endpoints.ListPage(ctx, nil)
			return err
		}},
		"POST /v1/endpoints": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Endpoints.Create(ctx, EndpointsCreateParams{Name: "n"})
			return err
		}},
		"GET /v1/endpoints/{endpointId}": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Endpoints.Get(ctx, testID)
			return err
		}},
		"PATCH /v1/endpoints/{endpointId}": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Endpoints.Update(ctx, testID, EndpointsUpdateParams{DedupConfig: json.RawMessage("null")})
			return err
		}},
		"DELETE /v1/endpoints/{endpointId}": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Endpoints.Delete(ctx, testID)
			return err
		}},
		"POST /v1/endpoints/{endpointId}/rotate": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Endpoints.Rotate(ctx, testID)
			return err
		}},
		"POST /v1/endpoints/{endpointId}/reveal-ingest-url": {`{"ingestUrl":null}`, func(ctx context.Context, c *Client) error {
			_, err := c.Endpoints.RevealIngestURL(ctx, testID)
			return err
		}},
		"POST /v1/endpoints/{endpointId}/provider-secrets": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Endpoints.ProviderSecrets.Add(ctx, AddProviderSecretParams{EndpointID: testID, Provider: "stripe", Secret: "s"})
			return err
		}},
		"GET /v1/endpoints/{endpointId}/provider-secrets": {items, func(ctx context.Context, c *Client) error {
			_, err := c.Endpoints.ProviderSecrets.List(ctx, testID)
			return err
		}},
		"DELETE /v1/endpoints/{endpointId}/provider-secrets/{secretId}": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Endpoints.ProviderSecrets.Revoke(ctx, testID, testID)
			return err
		}},
		"GET /v1/events": {page, func(ctx context.Context, c *Client) error {
			_, _, err := c.Events.ListPage(ctx, nil)
			return err
		}},
		"GET /v1/endpoints/{endpointId}/events": {page, func(ctx context.Context, c *Client) error {
			_, _, err := c.Events.ListPageByEndpoint(ctx, testID, nil)
			return err
		}},
		"GET /v1/endpoints/{endpointId}/events/tail": {`{"items":[],"nextCursor":null}`, func(ctx context.Context, c *Client) error {
			_, err := c.Events.Tail(ctx, testID, nil)
			return err
		}},
		"GET /v1/events/{eventId}": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Events.Get(ctx, testID)
			return err
		}},
		"GET /v1/events/{eventId}/payload": {`{"bodyBase64":"","contentType":"application/json","bytes":0,"truncated":false}`, func(ctx context.Context, c *Client) error {
			_, err := c.Events.GetPayload(ctx, testID)
			return err
		}},
		"DELETE /v1/events/{eventId}": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Events.Delete(ctx, testID)
			return err
		}},
		"POST /v1/events/{eventId}/replay": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Events.Replay(ctx, testID, ReplayTarget{DestinationID: testID}, "k")
			return err
		}},
		"GET /v1/deliveries": {page, func(ctx context.Context, c *Client) error {
			_, _, err := c.Deliveries.ListPage(ctx, nil)
			return err
		}},
		"GET /v1/deliveries/{deliveryId}": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Deliveries.Get(ctx, testID)
			return err
		}},
		"POST /v1/replay-destinations": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.ReplayDestinations.Create(ctx, CreateReplayDestinationParams{URL: "https://ex.test/h"})
			return err
		}},
		"GET /v1/replay-destinations": {items, func(ctx context.Context, c *Client) error {
			_, err := c.ReplayDestinations.List(ctx)
			return err
		}},
		"DELETE /v1/replay-destinations/{destinationId}": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.ReplayDestinations.Delete(ctx, testID)
			return err
		}},
		"POST /v1/replay-destinations/{destinationId}/enable": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.ReplayDestinations.Enable(ctx, testID)
			return err
		}},
		"POST /v1/replay-destinations/{destinationId}/ordered": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.ReplayDestinations.SetOrdered(ctx, testID, true)
			return err
		}},
		"POST /v1/replay-destinations/{destinationId}/signing-secret": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.ReplayDestinations.RotateSigningSecret(ctx, testID)
			return err
		}},
		"GET /v1/replay-destinations/{destinationId}/signing-secrets": {items, func(ctx context.Context, c *Client) error {
			_, err := c.ReplayDestinations.ListSigningSecrets(ctx, testID)
			return err
		}},
		"POST /v1/subscriptions": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Subscriptions.Create(ctx, CreateSubscriptionParams{SourceEndpointID: testID, DestinationID: testID})
			return err
		}},
		"GET /v1/subscriptions": {items, func(ctx context.Context, c *Client) error {
			_, err := c.Subscriptions.List(ctx, "")
			return err
		}},
		"DELETE /v1/subscriptions/{subscriptionId}": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Subscriptions.Delete(ctx, testID)
			return err
		}},
		"GET /v1/usage": {`{"periodStart":"2026-07-01T00:00:00Z","periodEnd":null,"capKind":"lifetime","events":0,"eventCap":5000,"pausePolicy":"pause","paused":false}`, func(ctx context.Context, c *Client) error {
			_, err := c.Usage.Get(ctx)
			return err
		}},
		"GET /v1/triggers": {items, func(ctx context.Context, c *Client) error {
			_, err := c.Triggers.List(ctx, "")
			return err
		}},
		"POST /v1/triggers": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Triggers.Create(ctx, TriggersCreateParams{EndpointID: testID})
			return err
		}},
		"DELETE /v1/triggers/{triggerId}": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Triggers.Revoke(ctx, testID)
			return err
		}},
		"GET /v1/triggers/{triggerId}/wait": {`{"events":[],"nextCursor":null,"caughtUp":true}`, func(ctx context.Context, c *Client) error {
			_, err := c.Triggers.Wait(ctx, testID, TriggersWaitParams{})
			return err
		}},
		"POST /v1/audit/verify": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Audit.Verify(ctx)
			return err
		}},
		"GET /v1/whoami": {ok, func(ctx context.Context, c *Client) error {
			_, err := c.Whoami(ctx)
			return err
		}},
	}
}

func specRoutes(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile("testdata/openapi.json")
	if err != nil {
		t.Fatalf("read vendored spec: %v", err)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse vendored spec: %v", err)
	}
	methods := map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true}
	var out []string
	for path, item := range doc.Paths {
		for m := range item {
			if methods[m] {
				out = append(out, strings.ToUpper(m)+" "+path)
			}
		}
	}
	sort.Strings(out)
	return out
}

// templateToRegex turns "/v1/endpoints/{endpointId}/rotate" into ^/v1/endpoints/[^/]+/rotate$
func templateToRegex(t *testing.T, path string) *regexp.Regexp {
	t.Helper()
	var b strings.Builder
	b.WriteString("^")
	for _, seg := range strings.Split(path, "/") {
		if seg == "" {
			continue
		}
		b.WriteString("/")
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			b.WriteString("[^/]+")
		} else {
			b.WriteString(regexp.QuoteMeta(seg))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

func TestEverySpecRouteHasAMethodOrAReasonedExemption(t *testing.T) {
	covered := coveredRoutes()
	for _, route := range specRoutes(t) {
		if _, ok := covered[route]; ok {
			continue
		}
		if _, ok := exemptions[route]; !ok {
			t.Errorf("spec route has no SDK method and no exemption: %s", route)
		}
	}
}

// Vacuity guard: a stale entry naming a dead route could hide a real gap.
func TestNoEntryNamesARouteAbsentFromTheSpec(t *testing.T) {
	live := map[string]bool{}
	for _, r := range specRoutes(t) {
		live[r] = true
	}
	for r := range coveredRoutes() {
		if !live[r] {
			t.Errorf("covered call names a route absent from the spec: %s", r)
		}
	}
	for r := range exemptions {
		if !live[r] {
			t.Errorf("exemption names a route absent from the spec: %s", r)
		}
	}
}

// An exemption for a route we DO cover MASKS the coverage check for it — deleting the method would not fail
// this suite. An exemption must mean "no method exists", nothing else.
func TestNoRouteIsBothCoveredAndExempted(t *testing.T) {
	covered := coveredRoutes()
	for route := range exemptions {
		if _, ok := covered[route]; ok {
			t.Errorf("route exempted despite having an SDK method — delete the exemption: %s", route)
		}
	}
}

func TestEveryExemptionCarriesAReason(t *testing.T) {
	for route, reason := range exemptions {
		if strings.TrimSpace(reason) == "" {
			t.Errorf("exemption with no reason: %s", route)
		}
	}
}

// The teeth: claimed coverage must be REAL — each call has to issue the request it claims.
func TestCoveredRouteIsReallyReachedByItsMethod(t *testing.T) {
	for route, cc := range coveredRoutes() {
		t.Run(route, func(t *testing.T) {
			parts := strings.SplitN(route, " ", 2)
			wantMethod, wantPath := parts[0], parts[1]

			var gotMethod, gotPath string
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				gotMethod, gotPath = r.Method, r.URL.Path
				w.Header().Set("content-type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(cc.body))
			}))
			defer srv.Close()

			c, err := NewClient("whk_spec_coverage_key_abcdefgh", WithBaseURL(srv.URL))
			if err != nil {
				t.Fatalf("new client: %v", err)
			}
			if err := cc.call(context.Background(), c); err != nil {
				t.Fatalf("%s: call failed: %v", route, err)
			}
			if calls != 1 {
				t.Fatalf("%s: expected exactly 1 request, got %d", route, calls)
			}
			if gotMethod != wantMethod {
				t.Errorf("%s: request used %s", route, gotMethod)
			}
			if !templateToRegex(t, wantPath).MatchString(gotPath) {
				t.Errorf("%s: request went to %s", route, gotPath)
			}
		})
	}
}
