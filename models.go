package webhook

import (
	"encoding/json"
	"time"
)

// The entity + command types returned by the API, derived from the OpenAPI contract
// (packages/openapi/src/openapi.json in the webhook monorepo). Fields use pointers for
// nullable/optional values; a few enum fields are plain string (open, so a new server-side value
// never breaks deserialization), and genuinely polymorphic fields (verification results, tail lag)
// are left as json.RawMessage for the caller to decode as needed.

// Endpoint is a webhook ingestion endpoint.
type Endpoint struct {
	ID        string    `json:"id"`
	OrgID     string    `json:"orgId"`
	Name      string    `json:"name"`
	Paused    bool      `json:"paused"`
	CreatedAt time.Time `json:"createdAt"`
	// DedupConfig is the endpoint's per-endpoint deduplication config (ADR-0104). Nil/null = the default
	// (off — log every request). Left as raw JSON: the shape is a discriminated union on `mode`, and the
	// SDK does not need to interpret it to round-trip it through Update.
	DedupConfig json.RawMessage `json:"dedupConfig"`
}

// CreatedEndpoint is a freshly created endpoint, including its ingest URL.
type CreatedEndpoint struct {
	ID        string    `json:"id"`
	OrgID     string    `json:"orgId"`
	Name      string    `json:"name"`
	Paused    bool      `json:"paused"`
	CreatedAt time.Time `json:"createdAt"`
	// IngestURL is a bearer credential, but it is NOT a one-time reveal: the token is sealed at rest, so a
	// lost URL can be re-read any time (POST /v1/endpoints/{id}/reveal-ingest-url, `wbhk endpoints reveal
	// <id>`, or the dashboard) — you do not have to rotate to recover it.
	IngestURL string `json:"ingestUrl"`
	// DedupConfig — see Endpoint.DedupConfig.
	DedupConfig json.RawMessage `json:"dedupConfig"`
}

// RevealedIngestURL is the result of re-reading an endpoint's ingest URL (non-destructive).
type RevealedIngestURL struct {
	// IngestURL is nil ONLY for endpoints created before sealed storage (their plaintext is gone —
	// rotate to mint a fresh, re-readable one). Otherwise the current URL.
	IngestURL *string `json:"ingestUrl"`
}

// DeletedEvent is the result of permanently deleting one captured event.
type DeletedEvent struct {
	ID        string    `json:"id"`
	DeletedAt time.Time `json:"deletedAt"`
}

// Usage is the current billing period's metered usage.
type Usage struct {
	PeriodStart time.Time  `json:"periodStart"`
	PeriodEnd   *time.Time `json:"periodEnd"`
	CapKind     string     `json:"capKind"`
	Events      int64      `json:"events"`
	EventCap    *int64     `json:"eventCap"`
	PausePolicy string     `json:"pausePolicy"`
	Paused      bool       `json:"paused"`
}

// Trigger is an agent trigger (ADR-0106) — the webhook->agent primitive behind TriggersService.Wait.
type Trigger struct {
	ID         string     `json:"id"`
	OrgID      string     `json:"orgId"`
	EndpointID string     `json:"endpointId"`
	Name       *string    `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	RevokedAt  *time.Time `json:"revokedAt"`
}

// RevokedTrigger is the result of revoking a trigger.
type RevokedTrigger struct {
	ID string `json:"id"`
}

// TriggersWaitResult is one ack-by-cursor batch.
type TriggersWaitResult struct {
	Events []json.RawMessage `json:"events"`
	// NextCursor is nil once caught up. Pass it straight back into the next Wait — it is accepted.
	NextCursor *string `json:"nextCursor"`
	// CaughtUp reports whether this page reached the head (nothing more available right now).
	CaughtUp bool `json:"caughtUp"`
}

// DeletedEndpoint is the result of a (soft) endpoint delete.
type DeletedEndpoint struct {
	ID        string    `json:"id"`
	DeletedAt time.Time `json:"deletedAt"`
}

// Event is a captured webhook in full fidelity.
type Event struct {
	ID                string          `json:"id"`
	OrgID             string          `json:"orgId"`
	EndpointID        string          `json:"endpointId"`
	ReceivedAt        time.Time       `json:"receivedAt"`
	Provider          *string         `json:"provider"`
	DedupKey          string          `json:"dedupKey"`
	DedupStrategy     string          `json:"dedupStrategy"`
	Verified          bool            `json:"verified"`
	VerificationState *string         `json:"verificationState,omitempty"`
	PayloadR2Key      string          `json:"payloadR2Key"`
	PayloadBytes      int64           `json:"payloadBytes"`
	ContentType       *string         `json:"contentType"`
	Method            *string         `json:"method,omitempty"`
	Headers           [][]string      `json:"headers"`
	ProviderEventID   *string         `json:"providerEventId"`
	ExternalID        *string         `json:"externalId"`
	Verification      json.RawMessage `json:"verification"`
}

// EventSummary is the compact event shape returned by list/tail endpoints.
type EventSummary struct {
	ID                string    `json:"id"`
	OrgID             string    `json:"orgId"`
	EndpointID        string    `json:"endpointId"`
	ReceivedAt        time.Time `json:"receivedAt"`
	Provider          *string   `json:"provider"`
	DedupKey          string    `json:"dedupKey"`
	DedupStrategy     string    `json:"dedupStrategy"`
	Verified          bool      `json:"verified"`
	VerificationState *string   `json:"verificationState,omitempty"`
}

// Delivery is an outbound delivery record.
type Delivery struct {
	ID             string     `json:"id"`
	EventID        string     `json:"eventId"`
	DestinationID  *string    `json:"destinationId"`
	SubscriptionID *string    `json:"subscriptionId"`
	Status         string     `json:"status"`
	StatusCode     *int64     `json:"statusCode"`
	Attempt        int64      `json:"attempt"`
	Error          *string    `json:"error"`
	NextRetryAt    *time.Time `json:"nextRetryAt"`
	CreatedAt      time.Time  `json:"createdAt"`
	// SourceVerificationState is the inbound verification result of the event this delivery came from:
	// verified | failed | unattempted.
	SourceVerificationState string `json:"sourceVerificationState"`
}

// DeliveryAttempt is the result of a replay (a single delivery attempt).
type DeliveryAttempt struct {
	ID             string    `json:"id"`
	OrgID          string    `json:"orgId"`
	EventID        string    `json:"eventId"`
	Target         string    `json:"target"`
	IdempotencyKey *string   `json:"idempotencyKey"`
	Status         string    `json:"status"`
	StatusCode     *int64    `json:"statusCode"`
	Attempt        int64     `json:"attempt"`
	Error          *string   `json:"error"`
	CreatedAt      time.Time `json:"createdAt"`
}

// ReplayDestination is a registered replay destination.
type ReplayDestination struct {
	ID              string     `json:"id"`
	OrgID           string     `json:"orgId"`
	Url             string     `json:"url"`
	Label           *string    `json:"label"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"createdAt"`
	LastValidatedAt *time.Time `json:"lastValidatedAt"`
	Ordered         bool       `json:"ordered"`
	DisabledAt      *time.Time `json:"disabledAt"`
}

// CreatedReplayDestination is a freshly created destination; SigningSecret is revealed once.
type CreatedReplayDestination struct {
	ID              string     `json:"id"`
	OrgID           string     `json:"orgId"`
	Url             string     `json:"url"`
	Label           *string    `json:"label"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"createdAt"`
	LastValidatedAt *time.Time `json:"lastValidatedAt"`
	Ordered         bool       `json:"ordered"`
	DisabledAt      *time.Time `json:"disabledAt"`
	SigningSecret   *string    `json:"signingSecret,omitempty"`
}

// ReplayDestinationDeleted is the result of a destination delete.
type ReplayDestinationDeleted struct {
	ID        string    `json:"id"`
	DeletedAt time.Time `json:"deletedAt"`
}

// RotatedSigningSecret is the freshly minted signing secret (revealed once).
type RotatedSigningSecret struct {
	DestinationID string `json:"destinationId"`
	KeyID         string `json:"keyId"`
	SigningSecret string `json:"signingSecret"`
}

// SigningSecretMetadata is a destination signing secret's metadata (no secret material).
type SigningSecretMetadata struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

// Subscription is a delivery subscription (auto-deliver source events to a destination).
type Subscription struct {
	ID               string    `json:"id"`
	OrgID            string    `json:"orgId"`
	SourceEndpointID string    `json:"sourceEndpointId"`
	DestinationID    string    `json:"destinationId"`
	Provider         *string   `json:"provider"`
	EventTypes       []string  `json:"eventTypes"`
	RequireVerified  bool      `json:"requireVerified"`
	Enabled          bool      `json:"enabled"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// SubscriptionDeleted is the result of a subscription delete.
type SubscriptionDeleted struct {
	ID string `json:"id"`
}

// AddedProviderSecret is the result of registering a provider secret.
type AddedProviderSecret struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Status   string `json:"status"`
}

// ProviderSecretSummary is a provider secret's metadata (no secret material).
type ProviderSecretSummary struct {
	ID        string    `json:"id"`
	Provider  string    `json:"provider"`
	Status    string    `json:"status"`
	Label     *string   `json:"label"`
	CreatedAt time.Time `json:"createdAt"`
}

// RevokedProviderSecret is the result of revoking a provider secret.
type RevokedProviderSecret struct {
	ID        string    `json:"id"`
	RevokedAt time.Time `json:"revokedAt"`
}

// Organization is a bound credential's org identity — the {id, slug, name} whoami reports so a multi-org
// caller can see which org this credential acts in. Nested inline under AuthContext, not a top-level spec
// component.
type Organization struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// AuthContext is the caller's resolved identity.
type AuthContext struct {
	OrgID  string   `json:"orgId"`
	UserID *string  `json:"userId,omitempty"`
	Scopes []string `json:"scopes"`
	// Organization is the bound org's identity when the server resolves it (response-only enrichment).
	// Nil when the server does not populate it (an older server, or a degenerate org that failed to resolve).
	Organization *Organization `json:"organization,omitempty"`
}

// EventPayload is the decoded result of Events.GetPayload: the content type + exact raw body bytes.
type EventPayload struct {
	ContentType *string
	Body        []byte
}

// EventsTailResponse is a single tail poll.
type EventsTailResponse struct {
	Items      []EventSummary  `json:"items"`
	NextCursor *string         `json:"nextCursor"`
	HeadCursor *string         `json:"headCursor,omitempty"`
	CaughtUp   *bool           `json:"caughtUp,omitempty"`
	Lag        json.RawMessage `json:"lag,omitempty"`
}

// AuditVerifyResult is the tamper-evident audit-chain verification result. It is a discriminated union
// on Ok (true → RowsVerified is set; false → a break is described), returned as raw JSON for the caller.
type AuditVerifyResult = json.RawMessage

// eventsGetPayloadResponse is the wire envelope for a payload read (decoded into EventPayload).
type eventsGetPayloadResponse struct {
	ContentType *string `json:"contentType"`
	Bytes       int64   `json:"bytes"`
	BodyBase64  string  `json:"bodyBase64"`
}

// page is the generic wire shape of a paginated list read.
type page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// itemsEnvelope is the wire shape of a non-paginated list read.
type itemsEnvelope[T any] struct {
	Items []T `json:"items"`
}
