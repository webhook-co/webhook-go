package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestNewClient_Validation(t *testing.T) {
	if _, err := NewClient(""); !errors.As(err, new(*ConfigError)) {
		t.Errorf("empty key: want ConfigError, got %v", err)
	}
	if _, err := NewClient("whk_x", WithBaseURL("http://api.webhook.co")); !errors.As(err, new(*ConfigError)) {
		t.Errorf("plaintext base URL: want ConfigError, got %v", err)
	}
}

func TestResolveBaseURL(t *testing.T) {
	ok := map[string]string{
		"":                          "https://api.webhook.co",
		"https://api.webhook.co/":   "https://api.webhook.co",
		"https://example.test/api/": "https://example.test/api",
		"http://localhost:8787":     "http://localhost:8787",
		"http://127.0.0.1:8787":     "http://127.0.0.1:8787",
	}
	for in, want := range ok {
		got, err := resolveBaseURL(in)
		if err != nil || got != want {
			t.Errorf("resolveBaseURL(%q) = (%q, %v), want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"http://api.webhook.co", "https://api.webhook.co?x=1", "https://api.webhook.co#f", "not a url"} {
		if _, err := resolveBaseURL(bad); err == nil {
			t.Errorf("resolveBaseURL(%q) should error", bad)
		}
	}
}

func ctx() context.Context { return context.Background() }

func bodyOf(t *testing.T, s string) map[string]any {
	t.Helper()
	if s == "" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("bad body json %q: %v", s, err)
	}
	return m
}

func eq(a, b map[string]any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestWhoami(t *testing.T) {
	c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"orgId":"o1","scopes":["endpoints:read"]}`)})
	me, err := c.Whoami(ctx())
	if err != nil || me.OrgID != "o1" {
		t.Fatalf("me=%+v err=%v", me, err)
	}
	if rt.reqs[0].url != "https://api.webhook.co/v1/whoami" {
		t.Errorf("url=%s", rt.reqs[0].url)
	}
}

func TestEndpoints(t *testing.T) {
	t.Run("Get", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"id":"e 1","name":"n"}`)})
		ep, err := c.Endpoints.Get(ctx(), "e 1")
		if err != nil || ep.ID != "e 1" {
			t.Fatalf("ep=%+v err=%v", ep, err)
		}
		if rt.reqs[0].url != "https://api.webhook.co/v1/endpoints/e%201" {
			t.Errorf("url=%s", rt.reqs[0].url)
		}
	})
	t.Run("Create not retried", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`)})
		_, err := c.Endpoints.Create(ctx(), EndpointsCreateParams{Name: "prod"})
		if !IsTargetUnreachable(err) || len(rt.reqs) != 1 {
			t.Fatalf("err=%v reqs=%d", err, len(rt.reqs))
		}
		if !eq(bodyOf(t, rt.reqs[0].body), map[string]any{"name": "prod"}) {
			t.Errorf("body=%s", rt.reqs[0].body)
		}
	})
	t.Run("Delete idempotent", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`), jsonResp(200, `{"id":"e1"}`)})
		if _, err := c.Endpoints.Delete(ctx(), "e1"); err != nil {
			t.Fatal(err)
		}
		if len(rt.reqs) != 2 || rt.reqs[0].method != "DELETE" {
			t.Errorf("reqs=%d method=%s", len(rt.reqs), rt.reqs[0].method)
		}
	})
	t.Run("Rotate not retried no body", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`)})
		_, err := c.Endpoints.Rotate(ctx(), "e1")
		if !IsTargetUnreachable(err) || len(rt.reqs) != 1 || rt.reqs[0].body != "" {
			t.Errorf("err=%v reqs=%d body=%q", err, len(rt.reqs), rt.reqs[0].body)
		}
		if !strings.HasSuffix(rt.reqs[0].url, "/rotate") {
			t.Errorf("url=%s", rt.reqs[0].url)
		}
	})
	t.Run("List paginates", func(t *testing.T) {
		c, _, _ := newTestClient(t, []rtItem{
			jsonResp(200, `{"items":[{"id":"a"},{"id":"b"}],"nextCursor":"c1"}`),
			jsonResp(200, `{"items":[{"id":"c"}],"nextCursor":null}`),
		})
		var ids []string
		it := c.Endpoints.List(nil)
		for it.Next(ctx()) {
			ids = append(ids, it.Value().ID)
		}
		if err := it.Err(); err != nil || strings.Join(ids, ",") != "a,b,c" {
			t.Errorf("ids=%v err=%v", ids, err)
		}
	})
	t.Run("List filters", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":[],"nextCursor":null}`)})
		lim := 10
		name := "prod"
		_, _ = c.Endpoints.List(&EndpointsListParams{Limit: &lim, Name: &name}).All(ctx())
		if !strings.Contains(rt.reqs[0].url, "limit=10") || !strings.Contains(rt.reqs[0].url, "name=prod") {
			t.Errorf("url=%s", rt.reqs[0].url)
		}
	})
	t.Run("ListPage", func(t *testing.T) {
		c, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":[{"id":"a"}],"nextCursor":"next"}`)})
		items, next, err := c.Endpoints.ListPage(ctx(), nil)
		if err != nil || len(items) != 1 || next == nil || *next != "next" {
			t.Errorf("items=%v next=%v err=%v", items, next, err)
		}
	})
	t.Run("ProviderSecrets Add optional", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"id":"ps1"}`)})
		_, err := c.Endpoints.ProviderSecrets.Add(ctx(), AddProviderSecretParams{EndpointID: "e1", Provider: "stripe", Secret: "whsec_x"})
		if err != nil {
			t.Fatal(err)
		}
		if !eq(bodyOf(t, rt.reqs[0].body), map[string]any{"provider": "stripe", "secret": "whsec_x"}) {
			t.Errorf("body=%s", rt.reqs[0].body)
		}
		if rt.reqs[0].url != "https://api.webhook.co/v1/endpoints/e1/provider-secrets" {
			t.Errorf("url=%s", rt.reqs[0].url)
		}
	})
	t.Run("ProviderSecrets Add with kind", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"id":"ps1"}`)})
		label, kind := "prod", "braintree_public_key"
		_, _ = c.Endpoints.ProviderSecrets.Add(ctx(), AddProviderSecretParams{EndpointID: "e1", Provider: "braintree", Secret: "pk_x", Label: &label, Kind: &kind})
		want := map[string]any{"provider": "braintree", "secret": "pk_x", "label": "prod", "kind": "braintree_public_key"}
		if !eq(bodyOf(t, rt.reqs[0].body), want) {
			t.Errorf("body=%s", rt.reqs[0].body)
		}
	})
	t.Run("ProviderSecrets List unwraps", func(t *testing.T) {
		c, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":[{"id":"ps1"},{"id":"ps2"}]}`)})
		secrets, err := c.Endpoints.ProviderSecrets.List(ctx(), "e1")
		if err != nil || len(secrets) != 2 {
			t.Errorf("secrets=%v err=%v", secrets, err)
		}
	})
	t.Run("ProviderSecrets Revoke not retried", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`)})
		_, err := c.Endpoints.ProviderSecrets.Revoke(ctx(), "e1", "ps1")
		if !IsTargetUnreachable(err) || len(rt.reqs) != 1 {
			t.Errorf("err=%v reqs=%d", err, len(rt.reqs))
		}
		if !strings.HasSuffix(rt.reqs[0].url, "/provider-secrets/ps1") {
			t.Errorf("url=%s", rt.reqs[0].url)
		}
	})
}

func TestEvents(t *testing.T) {
	t.Run("List multi-select query (canonical /v1/events with endpointId)", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":[],"nextCursor":null}`)})
		lim := 25
		search := "checkout"
		ep := "e1"
		et := "charge.succeeded"
		_, _ = c.Events.List(&EventsListParams{EndpointID: &ep, Limit: &lim, Provider: []string{"stripe", "github"}, VerificationState: []string{"verified"}, Search: &search, Method: []string{"GET", "POST"}, DedupStrategy: []string{"unique"}, EventType: &et}).All(ctx())
		u := rt.reqs[0].url
		if !strings.Contains(u, "/v1/events?") {
			t.Errorf("expected canonical /v1/events, got %s", u)
		}
		for _, want := range []string{"endpointId=e1", "provider=stripe&provider=github", "verificationState=verified", "search=checkout", "method=GET&method=POST", "dedupStrategy=unique", "eventType=charge.succeeded", "limit=25"} {
			if !strings.Contains(u, want) {
				t.Errorf("url %s missing %s", u, want)
			}
		}
	})

	t.Run("ListByEndpoint hits the deprecated nested route", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":[],"nextCursor":null}`)})
		_, _, _ = c.Events.ListPageByEndpoint(ctx(), "e1", &EventsListParams{})
		if !strings.Contains(rt.reqs[0].url, "/v1/endpoints/e1/events") {
			t.Errorf("expected deprecated nested route, got %s", rt.reqs[0].url)
		}
	})
	t.Run("Get", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"id":"ev1"}`)})
		if _, err := c.Events.Get(ctx(), "ev1"); err != nil {
			t.Fatal(err)
		}
		if rt.reqs[0].url != "https://api.webhook.co/v1/events/ev1" {
			t.Errorf("url=%s", rt.reqs[0].url)
		}
	})
	t.Run("GetPayload decodes", func(t *testing.T) {
		c, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{"contentType":"application/json","bytes":5,"bodyBase64":"aGVsbG8="}`)})
		p, err := c.Events.GetPayload(ctx(), "ev1")
		if err != nil || string(p.Body) != "hello" || p.ContentType == nil || *p.ContentType != "application/json" {
			t.Errorf("p=%+v err=%v", p, err)
		}
	})
	t.Run("GetPayload corruption", func(t *testing.T) {
		c, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{"contentType":null,"bytes":999,"bodyBase64":"aGVsbG8="}`)})
		if _, err := c.Events.GetPayload(ctx(), "ev1"); err == nil {
			t.Errorf("want corruption error")
		}
	})
	t.Run("Tail", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":[],"nextCursor":null}`)})
		since, cur := "now", "cur"
		if _, err := c.Events.Tail(ctx(), "e1", &EventsTailParams{Since: &since, SinceCursor: &cur}); err != nil {
			t.Fatal(err)
		}
		if rt.reqs[0].url != "https://api.webhook.co/v1/endpoints/e1/events/tail?since=now&sinceCursor=cur" {
			t.Errorf("url=%s", rt.reqs[0].url)
		}
	})
	t.Run("Replay retried + body", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`), jsonResp(200, `{"id":"att1"}`)})
		_, err := c.Events.Replay(ctx(), "ev1", ReplayTarget{Kind: "localhost-tunnel", SessionID: "s1"}, "idem-1")
		if err != nil || len(rt.reqs) != 2 {
			t.Fatalf("err=%v reqs=%d", err, len(rt.reqs))
		}
		want := map[string]any{"target": map[string]any{"kind": "localhost-tunnel", "sessionId": "s1"}, "idempotencyKey": "idem-1"}
		if !eq(bodyOf(t, rt.reqs[0].body), want) {
			t.Errorf("body=%s", rt.reqs[0].body)
		}
	})
	t.Run("Replay auto key", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"id":"att1"}`)})
		_, _ = c.Events.Replay(ctx(), "ev1", ReplayTarget{Kind: "localhost-tunnel", SessionID: "s1"}, "")
		b := bodyOf(t, rt.reqs[0].body)
		if k, ok := b["idempotencyKey"].(string); !ok || k == "" {
			t.Errorf("auto key missing: %s", rt.reqs[0].body)
		}
	})
}

func TestDeliveries(t *testing.T) {
	t.Run("List filters", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":[],"nextCursor":null}`)})
		d := "d1"
		_, _ = c.Deliveries.List(&DeliveriesListParams{DestinationID: &d, Status: []string{"failed", "delivered"}}).All(ctx())
		u := rt.reqs[0].url
		if !strings.Contains(u, "destinationId=d1") || !strings.Contains(u, "status=failed&status=delivered") {
			t.Errorf("url=%s", u)
		}
	})
	t.Run("Get", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"id":"del1"}`)})
		if _, err := c.Deliveries.Get(ctx(), "del1"); err != nil {
			t.Fatal(err)
		}
		if rt.reqs[0].url != "https://api.webhook.co/v1/deliveries/del1" {
			t.Errorf("url=%s", rt.reqs[0].url)
		}
	})
}

func TestReplayDestinations(t *testing.T) {
	t.Run("Create idempotent", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`), jsonResp(200, `{"id":"d1"}`)})
		label := "prod"
		if _, err := c.ReplayDestinations.Create(ctx(), CreateReplayDestinationParams{URL: "https://ex.test/hook", Label: &label}); err != nil {
			t.Fatal(err)
		}
		if len(rt.reqs) != 2 {
			t.Errorf("reqs=%d", len(rt.reqs))
		}
		if !eq(bodyOf(t, rt.reqs[0].body), map[string]any{"url": "https://ex.test/hook", "label": "prod"}) {
			t.Errorf("body=%s", rt.reqs[0].body)
		}
	})
	t.Run("List unwraps", func(t *testing.T) {
		c, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":[{"id":"d1"}]}`)})
		ds, err := c.ReplayDestinations.List(ctx())
		if err != nil || len(ds) != 1 {
			t.Errorf("ds=%v err=%v", ds, err)
		}
	})
	t.Run("Delete not retried", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`)})
		_, err := c.ReplayDestinations.Delete(ctx(), "d1")
		if !IsTargetUnreachable(err) || len(rt.reqs) != 1 {
			t.Errorf("err=%v reqs=%d", err, len(rt.reqs))
		}
	})
	t.Run("Enable empty body not retried", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`)})
		_, err := c.ReplayDestinations.Enable(ctx(), "d1")
		if !IsTargetUnreachable(err) || rt.reqs[0].body != "{}" || !strings.HasSuffix(rt.reqs[0].url, "/enable") {
			t.Errorf("err=%v body=%q url=%s", err, rt.reqs[0].body, rt.reqs[0].url)
		}
	})
	t.Run("SetOrdered idempotent", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`), jsonResp(200, `{"id":"d1"}`)})
		if _, err := c.ReplayDestinations.SetOrdered(ctx(), "d1", true); err != nil {
			t.Fatal(err)
		}
		if len(rt.reqs) != 2 || rt.reqs[0].body != `{"ordered":true}` {
			t.Errorf("reqs=%d body=%q", len(rt.reqs), rt.reqs[0].body)
		}
	})
	t.Run("RotateSigningSecret not retried", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`)})
		_, err := c.ReplayDestinations.RotateSigningSecret(ctx(), "d1")
		if !IsTargetUnreachable(err) || !strings.HasSuffix(rt.reqs[0].url, "/signing-secret") {
			t.Errorf("err=%v url=%s", err, rt.reqs[0].url)
		}
	})
	t.Run("ListSigningSecrets unwraps", func(t *testing.T) {
		c, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":[{"id":"k1"},{"id":"k2"}]}`)})
		ks, err := c.ReplayDestinations.ListSigningSecrets(ctx(), "d1")
		if err != nil || len(ks) != 2 {
			t.Errorf("ks=%v err=%v", ks, err)
		}
	})
}

func TestSubscriptions(t *testing.T) {
	t.Run("Create minimal not retried", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`)})
		_, err := c.Subscriptions.Create(ctx(), CreateSubscriptionParams{SourceEndpointID: "e1", DestinationID: "d1"})
		if !IsTargetUnreachable(err) || len(rt.reqs) != 1 {
			t.Fatalf("err=%v reqs=%d", err, len(rt.reqs))
		}
		if !eq(bodyOf(t, rt.reqs[0].body), map[string]any{"sourceEndpointId": "e1", "destinationId": "d1"}) {
			t.Errorf("body=%s", rt.reqs[0].body)
		}
	})
	t.Run("Create with fields", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"id":"sub1"}`)})
		prov := "stripe"
		rv := true
		_, _ = c.Subscriptions.Create(ctx(), CreateSubscriptionParams{SourceEndpointID: "e1", DestinationID: "d1", Provider: &prov, EventTypes: []string{"a", "b"}, RequireVerified: &rv})
		want := map[string]any{"sourceEndpointId": "e1", "destinationId": "d1", "provider": "stripe", "eventTypes": []any{"a", "b"}, "requireVerified": true}
		if !eq(bodyOf(t, rt.reqs[0].body), want) {
			t.Errorf("body=%s", rt.reqs[0].body)
		}
	})
	t.Run("List filter + unwrap", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":[{"id":"sub1"}]}`)})
		subs, err := c.Subscriptions.List(ctx(), "e1")
		if err != nil || len(subs) != 1 {
			t.Fatalf("subs=%v err=%v", subs, err)
		}
		if rt.reqs[0].url != "https://api.webhook.co/v1/subscriptions?sourceEndpointId=e1" {
			t.Errorf("url=%s", rt.reqs[0].url)
		}
	})
	t.Run("Delete not retried", func(t *testing.T) {
		c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`)})
		_, err := c.Subscriptions.Delete(ctx(), "sub1")
		if !IsTargetUnreachable(err) || len(rt.reqs) != 1 {
			t.Errorf("err=%v reqs=%d", err, len(rt.reqs))
		}
	})
}

func TestAudit(t *testing.T) {
	c, rt, _ := newTestClient(t, []rtItem{jsonResp(502, `{"error":"TARGET_UNREACHABLE","message":"x"}`), jsonResp(200, `{"ok":true,"rowsVerified":3}`)})
	res, err := c.Audit.Verify(ctx())
	if err != nil || !strings.Contains(string(res), "rowsVerified") {
		t.Fatalf("res=%s err=%v", res, err)
	}
	if len(rt.reqs) != 2 || rt.reqs[0].body != "" || rt.reqs[0].url != "https://api.webhook.co/v1/audit/verify" {
		t.Errorf("reqs=%d body=%q url=%s", len(rt.reqs), rt.reqs[0].body, rt.reqs[0].url)
	}
}

func TestMalformedJSON(t *testing.T) {
	c, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{not json`)})
	_, err := c.Endpoints.Get(ctx(), "e1")
	var e *Error
	if !errors.As(err, &e) || !strings.Contains(e.Message, "malformed") {
		t.Errorf("want malformed error, got %v", err)
	}
}

func TestPtr(t *testing.T) {
	if *Ptr(5) != 5 || *Ptr("x") != "x" {
		t.Errorf("Ptr wrong")
	}
}
