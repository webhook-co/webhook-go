package webhook

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// --- typed request helpers (Go methods can't be generic, so these are free functions) ---

func getDecode[T any](ctx context.Context, c *Client, path string) (*T, error) {
	body, err := c.doRequest(ctx, http.MethodGet, path, nil, true)
	if err != nil {
		return nil, err
	}
	v, err := decode[T](body)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func sendDecode[T any](ctx context.Context, c *Client, method, path string, reqBody any, idempotent bool) (*T, error) {
	body, err := c.doRequest(ctx, method, path, reqBody, idempotent)
	if err != nil {
		return nil, err
	}
	v, err := decode[T](body)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func getItems[T any](ctx context.Context, c *Client, path string) ([]T, error) {
	body, err := c.doRequest(ctx, http.MethodGet, path, nil, true)
	if err != nil {
		return nil, err
	}
	env, err := decode[itemsEnvelope[T]](body)
	if err != nil {
		return nil, err
	}
	return env.Items, nil
}

func getPage[T any](ctx context.Context, c *Client, path string) ([]T, *string, error) {
	body, err := c.doRequest(ctx, http.MethodGet, path, nil, true)
	if err != nil {
		return nil, nil, err
	}
	p, err := decode[page[T]](body)
	if err != nil {
		return nil, nil, err
	}
	return p.Items, p.NextCursor, nil
}

func randomIdempotencyKey() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand essentially never fails; if it does, fall back to time-based entropy so two
		// distinct calls still produce distinct keys (never a constant that could collide + dedup).
		binary.BigEndian.PutUint64(b, uint64(time.Now().UnixNano()))
	}
	return "idem-" + hex.EncodeToString(b)
}

// --- Endpoints ---

// EndpointsListParams filters endpoints.List / ListPage.
type EndpointsListParams struct {
	Limit *int
	Name  *string
}

func (p *EndpointsListParams) query(cursor string) url.Values {
	q := url.Values{}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if p != nil {
		if p.Limit != nil {
			q.Set("limit", strconv.Itoa(*p.Limit))
		}
		if p.Name != nil {
			q.Set("name", *p.Name)
		}
	}
	return q
}

// EndpointsCreateParams is the input to endpoints.Create.
type EndpointsCreateParams struct {
	Name string `json:"name"`
}

// EndpointsUpdateParams is the input to endpoints.Update. DedupConfig is REQUIRED (not omitempty): an
// explicit null RESETS the config to the default (off — log every request), which is a meaningful value.
type EndpointsUpdateParams struct {
	DedupConfig json.RawMessage `json:"dedupConfig"`
}

// TriggersCreateParams is the input to triggers.Create.
type TriggersCreateParams struct {
	EndpointID string  `json:"endpointId"`
	Name       *string `json:"name,omitempty"`
}

// TriggersWaitParams is the input to triggers.Wait. Every field is optional; a nil Cursor starts from the
// oldest retained event, and the nil NextCursor of a caught-up page feeds straight back in.
type TriggersWaitParams struct {
	Cursor       *string
	Limit        *int
	IncludeBody  *bool
	MaxBodyBytes *int
}

// AddProviderSecretParams is the input to endpoints.ProviderSecrets.Add.
type AddProviderSecretParams struct {
	EndpointID string  `json:"-"`
	Provider   string  `json:"provider"`
	Secret     string  `json:"secret"`
	Label      *string `json:"label,omitempty"`
	Kind       *string `json:"kind,omitempty"`
}

// EndpointsService accesses the org's endpoints.
type EndpointsService struct {
	c *Client
	// ProviderSecrets manages an endpoint's provider signing secrets.
	ProviderSecrets *ProviderSecretsService
}

// List returns an auto-paginating iterator over the org's endpoints.
func (s *EndpointsService) List(params *EndpointsListParams) *Iterator[Endpoint] {
	return newIterator(func(ctx context.Context, cursor string) ([]Endpoint, *string, error) {
		return getPage[Endpoint](ctx, s.c, withQuery("/v1/endpoints", params.query(cursor)))
	})
}

// ListPage returns a single page of endpoints (items + the next cursor, nil at the end).
func (s *EndpointsService) ListPage(ctx context.Context, params *EndpointsListParams) ([]Endpoint, *string, error) {
	return getPage[Endpoint](ctx, s.c, withQuery("/v1/endpoints", params.query("")))
}

// Get reads a single endpoint by id.
func (s *EndpointsService) Get(ctx context.Context, id string) (*Endpoint, error) {
	return getDecode[Endpoint](ctx, s.c, "/v1/endpoints/"+enc(id))
}

// Create creates an endpoint. NOT idempotent — each call mints a new endpoint + a fresh ingest URL.
// The returned IngestURL is re-readable later (see CreatedEndpoint.IngestURL) — it is not a one-time secret.
func (s *EndpointsService) Create(ctx context.Context, params EndpointsCreateParams) (*CreatedEndpoint, error) {
	return sendDecode[CreatedEndpoint](ctx, s.c, http.MethodPost, "/v1/endpoints", params, false)
}

// Delete soft-deletes an endpoint. Idempotent — a re-delete returns the recorded deletedAt.
func (s *EndpointsService) Delete(ctx context.Context, id string) (*DeletedEndpoint, error) {
	return sendDecode[DeletedEndpoint](ctx, s.c, http.MethodDelete, "/v1/endpoints/"+enc(id), nil, true)
}

// Update updates an endpoint's dedup config (ADR-0104). Idempotent — it sets the config to a fixed value,
// so a transient failure is safe to retry. A nil DedupConfig RESETS to the default (off — log every request).
func (s *EndpointsService) Update(ctx context.Context, id string, params EndpointsUpdateParams) (*Endpoint, error) {
	return sendDecode[Endpoint](ctx, s.c, http.MethodPatch, "/v1/endpoints/"+enc(id), params, true)
}

// RevealIngestURL re-reads an endpoint's current ingest URL. Non-destructive: it does NOT rotate.
//
// This is how you recover a FORGOTTEN url. Rotating instead would revoke a live credential and break every
// sender still posting to the old one. The token is sealed at rest, so the URL is re-readable any time — it
// is NOT a one-time secret.
//
// Gated on endpoints:write; every disclosure writes a tamper-evident audit row and is rate-limited. Sent
// NON-idempotent so a blind retry cannot double-audit.
func (s *EndpointsService) RevealIngestURL(ctx context.Context, id string) (*RevealedIngestURL, error) {
	return sendDecode[RevealedIngestURL](ctx, s.c, http.MethodPost, "/v1/endpoints/"+enc(id)+"/reveal-ingest-url", nil, false)
}

// Rotate rotates an endpoint's ingest URL (hard cutover). NOT idempotent — never blind-retried.
func (s *EndpointsService) Rotate(ctx context.Context, id string) (*CreatedEndpoint, error) {
	return sendDecode[CreatedEndpoint](ctx, s.c, http.MethodPost, "/v1/endpoints/"+enc(id)+"/rotate", nil, false)
}

// ProviderSecretsService manages provider signing secrets.
type ProviderSecretsService struct{ c *Client }

// Add registers a provider signing secret (or a verify_token / braintree_public_key). NOT idempotent.
func (s *ProviderSecretsService) Add(ctx context.Context, params AddProviderSecretParams) (*AddedProviderSecret, error) {
	return sendDecode[AddedProviderSecret](ctx, s.c, http.MethodPost, "/v1/endpoints/"+enc(params.EndpointID)+"/provider-secrets", params, false)
}

// List returns an endpoint's provider secrets as metadata (not paginated).
func (s *ProviderSecretsService) List(ctx context.Context, endpointID string) ([]ProviderSecretSummary, error) {
	return getItems[ProviderSecretSummary](ctx, s.c, "/v1/endpoints/"+enc(endpointID)+"/provider-secrets")
}

// Revoke revokes a provider secret. NOT idempotent — a re-revoke is NOT_FOUND.
func (s *ProviderSecretsService) Revoke(ctx context.Context, endpointID, secretID string) (*RevokedProviderSecret, error) {
	return sendDecode[RevokedProviderSecret](ctx, s.c, http.MethodDelete, "/v1/endpoints/"+enc(endpointID)+"/provider-secrets/"+enc(secretID), nil, false)
}

// --- Events ---

// EventsListParams filters events.List / ListPage.
type EventsListParams struct {
	Limit *int
	// EndpointID drills into ONE endpoint. Nil = the whole org (the canonical route's default). Ignored by
	// the deprecated ListByEndpoint / ListPageByEndpoint, which take the endpoint id as an argument.
	EndpointID        *string
	Provider          []string
	VerificationState []string
	ReceivedAfter     *string
	ReceivedBefore    *string
	Search            *string
	Method            []string
	DedupStrategy     []string
	EventType         *string
}

// query builds the shared filter query — everything EXCEPT endpointId, whose placement differs by route
// (a ?endpointId= query param on the canonical route, a path segment on the deprecated alias).
func (p *EventsListParams) query(cursor string) url.Values {
	q := url.Values{}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if p != nil {
		if p.Limit != nil {
			q.Set("limit", strconv.Itoa(*p.Limit))
		}
		for _, v := range p.Provider {
			q.Add("provider", v)
		}
		for _, v := range p.VerificationState {
			q.Add("verificationState", v)
		}
		if p.ReceivedAfter != nil {
			q.Set("receivedAfter", *p.ReceivedAfter)
		}
		if p.ReceivedBefore != nil {
			q.Set("receivedBefore", *p.ReceivedBefore)
		}
		if p.Search != nil {
			q.Set("search", *p.Search)
		}
		for _, v := range p.Method {
			q.Add("method", v)
		}
		for _, v := range p.DedupStrategy {
			q.Add("dedupStrategy", v)
		}
		if p.EventType != nil {
			q.Set("eventType", *p.EventType)
		}
	}
	return q
}

// canonicalQuery is the shared filter query plus the optional endpointId drill-down, for GET /v1/events.
func (p *EventsListParams) canonicalQuery(cursor string) url.Values {
	q := p.query(cursor)
	if p != nil && p.EndpointID != nil {
		q.Set("endpointId", *p.EndpointID)
	}
	return q
}

// EventsTailParams parameterises events.Tail.
type EventsTailParams struct {
	Since       *string
	SinceCursor *string
}

// ReplayTarget is the destination of a replay: a localhost tunnel session or a registered destination.
type ReplayTarget struct {
	Kind          string `json:"kind"`
	SessionID     string `json:"sessionId,omitempty"`
	DestinationID string `json:"destinationId,omitempty"`
}

type replayBody struct {
	Target         ReplayTarget `json:"target"`
	IdempotencyKey string       `json:"idempotencyKey"`
}

// EventsService accesses captured events.
type EventsService struct{ c *Client }

// List returns an auto-paginating iterator over captured events — org-wide by default, or one endpoint via
// params.EndpointID. Uses the canonical GET /v1/events route.
func (s *EventsService) List(params *EventsListParams) *Iterator[EventSummary] {
	return newIterator(func(ctx context.Context, cursor string) ([]EventSummary, *string, error) {
		return getPage[EventSummary](ctx, s.c, withQuery("/v1/events", params.canonicalQuery(cursor)))
	})
}

// ListPage returns a single page of captured events — org-wide by default, or one endpoint via
// params.EndpointID. Uses the canonical GET /v1/events route.
func (s *EventsService) ListPage(ctx context.Context, params *EventsListParams) ([]EventSummary, *string, error) {
	return getPage[EventSummary](ctx, s.c, withQuery("/v1/events", params.canonicalQuery("")))
}

// ListByEndpoint returns an auto-paginating iterator over one endpoint's events.
//
// Deprecated: use List with params.EndpointID. This hits the deprecated nested route
// GET /v1/endpoints/{endpointId}/events; the canonical List({EndpointID}) is preferred.
func (s *EventsService) ListByEndpoint(endpointID string, params *EventsListParams) *Iterator[EventSummary] {
	return newIterator(func(ctx context.Context, cursor string) ([]EventSummary, *string, error) {
		return getPage[EventSummary](ctx, s.c, withQuery("/v1/endpoints/"+enc(endpointID)+"/events", params.query(cursor)))
	})
}

// ListPageByEndpoint returns a single page of one endpoint's events.
//
// Deprecated: use ListPage with params.EndpointID. This hits the deprecated nested route
// GET /v1/endpoints/{endpointId}/events; the canonical ListPage({EndpointID}) is preferred.
func (s *EventsService) ListPageByEndpoint(ctx context.Context, endpointID string, params *EventsListParams) ([]EventSummary, *string, error) {
	return getPage[EventSummary](ctx, s.c, withQuery("/v1/endpoints/"+enc(endpointID)+"/events", params.query("")))
}

// Get reads a single event in full fidelity.
func (s *EventsService) Get(ctx context.Context, id string) (*Event, error) {
	return getDecode[Event](ctx, s.c, "/v1/events/"+enc(id))
}

// GetPayload reads an event's raw body bytes (base64 envelope decoded + length-checked).
func (s *EventsService) GetPayload(ctx context.Context, id string) (*EventPayload, error) {
	env, err := getDecode[eventsGetPayloadResponse](ctx, s.c, "/v1/events/"+enc(id)+"/payload")
	if err != nil {
		return nil, err
	}
	body, derr := base64.StdEncoding.DecodeString(env.BodyBase64)
	if derr != nil {
		return nil, &Error{Message: "the API returned a malformed base64 payload"}
	}
	if int64(len(body)) != env.Bytes {
		return nil, &Error{Message: "the API returned a corrupted payload response"}
	}
	return &EventPayload{ContentType: env.ContentType, Body: body}, nil
}

// Tail polls the newest events for an endpoint (a single read; use the tunnel for live streaming).
func (s *EventsService) Tail(ctx context.Context, endpointID string, params *EventsTailParams) (*EventsTailResponse, error) {
	q := url.Values{}
	if params != nil {
		if params.SinceCursor != nil {
			q.Set("sinceCursor", *params.SinceCursor)
		}
		if params.Since != nil {
			q.Set("since", *params.Since)
		}
	}
	return getDecode[EventsTailResponse](ctx, s.c, withQuery("/v1/endpoints/"+enc(endpointID)+"/events/tail", q))
}

// Replay replays a captured event. Idempotency-keyed → safe to retry. If idempotencyKey is empty, a
// random one is generated (so the SDK's own retries dedup and each call is distinct).
// Delete permanently deletes ONE captured event: its content is redacted immediately and its stored payload
// body is purged shortly after, so it can no longer be read or replayed. There is no bulk or filter delete.
// Idempotent — re-deleting is a no-op. This does NOT reduce metered usage: the event was already counted.
func (s *EventsService) Delete(ctx context.Context, id string) (*DeletedEvent, error) {
	return sendDecode[DeletedEvent](ctx, s.c, http.MethodDelete, "/v1/events/"+enc(id), nil, true)
}

func (s *EventsService) Replay(ctx context.Context, eventID string, target ReplayTarget, idempotencyKey string) (*DeliveryAttempt, error) {
	if idempotencyKey == "" {
		idempotencyKey = randomIdempotencyKey()
	}
	return sendDecode[DeliveryAttempt](ctx, s.c, http.MethodPost, "/v1/events/"+enc(eventID)+"/replay", replayBody{Target: target, IdempotencyKey: idempotencyKey}, true)
}

// --- Deliveries ---

// DeliveriesListParams filters deliveries.List / ListPage.
type DeliveriesListParams struct {
	Limit          *int
	DestinationID  *string
	SubscriptionID *string
	Status         []string
}

func (p *DeliveriesListParams) query(cursor string) url.Values {
	q := url.Values{}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if p != nil {
		if p.Limit != nil {
			q.Set("limit", strconv.Itoa(*p.Limit))
		}
		if p.DestinationID != nil {
			q.Set("destinationId", *p.DestinationID)
		}
		if p.SubscriptionID != nil {
			q.Set("subscriptionId", *p.SubscriptionID)
		}
		for _, v := range p.Status {
			q.Add("status", v)
		}
	}
	return q
}

// DeliveriesService accesses outbound deliveries.
type DeliveriesService struct{ c *Client }

// List returns an auto-paginating iterator over the org's outbound deliveries.
func (s *DeliveriesService) List(params *DeliveriesListParams) *Iterator[Delivery] {
	return newIterator(func(ctx context.Context, cursor string) ([]Delivery, *string, error) {
		return getPage[Delivery](ctx, s.c, withQuery("/v1/deliveries", params.query(cursor)))
	})
}

// ListPage returns a single page of deliveries.
func (s *DeliveriesService) ListPage(ctx context.Context, params *DeliveriesListParams) ([]Delivery, *string, error) {
	return getPage[Delivery](ctx, s.c, withQuery("/v1/deliveries", params.query("")))
}

// Get reads a single delivery by id.
func (s *DeliveriesService) Get(ctx context.Context, id string) (*Delivery, error) {
	return getDecode[Delivery](ctx, s.c, "/v1/deliveries/"+enc(id))
}

// --- Replay destinations ---

// CreateReplayDestinationParams is the input to replayDestinations.Create.
type CreateReplayDestinationParams struct {
	URL   string  `json:"url"`
	Label *string `json:"label,omitempty"`
}

type setOrderedBody struct {
	Ordered bool `json:"ordered"`
}

// ReplayDestinationsService manages replay destinations.
type ReplayDestinationsService struct{ c *Client }

// Create registers an allowed replay destination. Idempotent server-side (a re-add returns the existing row).
func (s *ReplayDestinationsService) Create(ctx context.Context, params CreateReplayDestinationParams) (*CreatedReplayDestination, error) {
	return sendDecode[CreatedReplayDestination](ctx, s.c, http.MethodPost, "/v1/replay-destinations", params, true)
}

// List returns the org's live replay-destination allowlist (not paginated).
func (s *ReplayDestinationsService) List(ctx context.Context) ([]ReplayDestination, error) {
	return getItems[ReplayDestination](ctx, s.c, "/v1/replay-destinations")
}

// Delete removes (soft-deletes) a replay destination. NOT idempotent — a re-delete is NOT_FOUND.
func (s *ReplayDestinationsService) Delete(ctx context.Context, id string) (*ReplayDestinationDeleted, error) {
	return sendDecode[ReplayDestinationDeleted](ctx, s.c, http.MethodDelete, "/v1/replay-destinations/"+enc(id), nil, false)
}

// Enable clears a persistent-failure auto-disable. NOT idempotent — it also resets the failure tally.
func (s *ReplayDestinationsService) Enable(ctx context.Context, id string) (*ReplayDestination, error) {
	return sendDecode[ReplayDestination](ctx, s.c, http.MethodPost, "/v1/replay-destinations/"+enc(id)+"/enable", struct{}{}, false)
}

// SetOrdered sets strict-FIFO mode. Idempotent — converges to the same state on retry.
func (s *ReplayDestinationsService) SetOrdered(ctx context.Context, id string, ordered bool) (*ReplayDestination, error) {
	return sendDecode[ReplayDestination](ctx, s.c, http.MethodPost, "/v1/replay-destinations/"+enc(id)+"/ordered", setOrderedBody{Ordered: ordered}, true)
}

// RotateSigningSecret rotates the destination's signing secret (revealed once). NOT idempotent.
func (s *ReplayDestinationsService) RotateSigningSecret(ctx context.Context, id string) (*RotatedSigningSecret, error) {
	return sendDecode[RotatedSigningSecret](ctx, s.c, http.MethodPost, "/v1/replay-destinations/"+enc(id)+"/signing-secret", struct{}{}, false)
}

// ListSigningSecrets returns a destination's signing-secret metadata (not paginated).
func (s *ReplayDestinationsService) ListSigningSecrets(ctx context.Context, id string) ([]SigningSecretMetadata, error) {
	return getItems[SigningSecretMetadata](ctx, s.c, "/v1/replay-destinations/"+enc(id)+"/signing-secrets")
}

// --- Subscriptions ---

// CreateSubscriptionParams is the input to subscriptions.Create.
type CreateSubscriptionParams struct {
	SourceEndpointID string   `json:"sourceEndpointId"`
	DestinationID    string   `json:"destinationId"`
	Provider         *string  `json:"provider,omitempty"`
	EventTypes       []string `json:"eventTypes,omitempty"`
	RequireVerified  *bool    `json:"requireVerified,omitempty"`
}

// SubscriptionsService manages delivery subscriptions.
type SubscriptionsService struct{ c *Client }

// Create creates/upserts a delivery subscription. NOT idempotent (each call appends an audit row).
func (s *SubscriptionsService) Create(ctx context.Context, params CreateSubscriptionParams) (*Subscription, error) {
	return sendDecode[Subscription](ctx, s.c, http.MethodPost, "/v1/subscriptions", params, false)
}

// List returns the org's delivery subscriptions, optionally filtered by source endpoint ("" = all).
func (s *SubscriptionsService) List(ctx context.Context, sourceEndpointID string) ([]Subscription, error) {
	q := url.Values{}
	if sourceEndpointID != "" {
		q.Set("sourceEndpointId", sourceEndpointID)
	}
	return getItems[Subscription](ctx, s.c, withQuery("/v1/subscriptions", q))
}

// Delete removes a delivery subscription. NOT idempotent — a re-delete is NOT_FOUND.
func (s *SubscriptionsService) Delete(ctx context.Context, id string) (*SubscriptionDeleted, error) {
	return sendDecode[SubscriptionDeleted](ctx, s.c, http.MethodDelete, "/v1/subscriptions/"+enc(id), nil, false)
}

// --- Audit ---

// UsageService reads the org's metered usage.
type UsageService struct{ c *Client }

// Get returns the current period's usage: events counted, the cap, and whether the org is cap-paused.
func (s *UsageService) Get(ctx context.Context) (*Usage, error) {
	return getDecode[Usage](ctx, s.c, "/v1/usage")
}

// TriggersService manages agent triggers (ADR-0106) — the webhook->agent delivery path.
type TriggersService struct{ c *Client }

// List returns the org's triggers, optionally narrowed to one endpoint (pass "" for all).
func (s *TriggersService) List(ctx context.Context, endpointID string) ([]Trigger, error) {
	q := url.Values{}
	if endpointID != "" {
		q.Set("endpointId", endpointID)
	}
	return getItems[Trigger](ctx, s.c, withQuery("/v1/triggers", q))
}

// Create creates a trigger. NOT idempotent — each call mints a new one, so it is never blind-retried.
func (s *TriggersService) Create(ctx context.Context, params TriggersCreateParams) (*Trigger, error) {
	return sendDecode[Trigger](ctx, s.c, http.MethodPost, "/v1/triggers", params, false)
}

// Revoke revokes a trigger. Idempotent.
func (s *TriggersService) Revoke(ctx context.Context, id string) (*RevokedTrigger, error) {
	return sendDecode[RevokedTrigger](ctx, s.c, http.MethodDelete, "/v1/triggers/"+enc(id), nil, true)
}

// Wait waits for a trigger's events — ack-by-cursor (ADR-0106).
//
// SHORT-poll, not long-poll: it returns immediately with whatever is past the cursor, so there is no held
// connection and no special timeout handling. Drain a backlog by re-calling promptly while CaughtUp is
// false, then poll on your own cadence once caught up.
//
// Params.Cursor is a *string so a nil NextCursor round-trips straight back in. Read the semantics carefully:
// NextCursor is nil ONLY when you sent no cursor and there were no events — an empty page ECHOES the cursor
// you sent (see agent-triggers.ts: nextCursor = resumeCursor ?? (cursorStr ?? null)). So nil means "start
// from the oldest retained event", NOT "caught up". CAUGHTUP is the caught-up signal; do not infer it from a
// nil cursor. Passing nil back is safe and correct — you simply re-read from the oldest, which is at-least-
// once by design (dedup on the event id).
//
//	var cursor *string
//	for {
//		page, err := client.Triggers.Wait(ctx, id, webhook.TriggersWaitParams{Cursor: cursor})
//		if err != nil {
//			return err
//		}
//		for _, event := range page.Events {
//			handle(event)
//		}
//		cursor = page.NextCursor // feed straight back in; nil = start from the oldest
//		if page.CaughtUp {
//			time.Sleep(time.Second)
//		}
//	}
//
// At-least-once: a crash before you persist NextCursor re-reads, never loses — dedup on the event id.
// IncludeBody DEFAULTS TO TRUE server-side (set it to false for summary-only, skipping the payload fetch);
// MaxBodyBytes clamps the inline body (<= 64 KiB). Limit is capped at 200.
func (s *TriggersService) Wait(ctx context.Context, id string, params TriggersWaitParams) (*TriggersWaitResult, error) {
	q := url.Values{}
	if params.Cursor != nil {
		q.Set("cursor", *params.Cursor)
	}
	if params.Limit != nil {
		q.Set("limit", strconv.Itoa(*params.Limit))
	}
	if params.IncludeBody != nil {
		// strconv.FormatBool gives "true"/"false" — the ONLY spellings the API accepts. Anything else is
		// silently ignored and the server default (IncludeBody=true) applies.
		q.Set("includeBody", strconv.FormatBool(*params.IncludeBody))
	}
	if params.MaxBodyBytes != nil {
		q.Set("maxBodyBytes", strconv.Itoa(*params.MaxBodyBytes))
	}
	return getDecode[TriggersWaitResult](ctx, s.c, withQuery("/v1/triggers/"+enc(id)+"/wait", q))
}

// AuditService accesses the audit chain.
type AuditService struct{ c *Client }

// Verify verifies the org's tamper-evident audit chain. A read (no mutation) → safe to retry.
func (s *AuditService) Verify(ctx context.Context) (AuditVerifyResult, error) {
	body, err := s.c.doRequest(ctx, http.MethodPost, "/v1/audit/verify", nil, true)
	if err != nil {
		return nil, err
	}
	return AuditVerifyResult(body), nil
}
