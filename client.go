package webhook

import (
	"context"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultBaseURL = "https://api.webhook.co"

var loopbackHosts = map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}

// Client is a typed, hardened client for the webhook.co REST API. Construct it with NewClient and use the
// resource services (Endpoints, Events, Deliveries, ReplayDestinations, Subscriptions, Audit).
type Client struct {
	baseURL     string
	apiKey      string
	httpClient  *http.Client
	maxRetries  int
	timeout     time.Duration
	refreshAuth func(context.Context) (string, error)
	onDebug     func(string)
	advisory    *advisoryReporter
	sleep       func(time.Duration)
	rand        func() float64

	Endpoints          *EndpointsService
	Events             *EventsService
	Deliveries         *DeliveriesService
	ReplayDestinations *ReplayDestinationsService
	Subscriptions      *SubscriptionsService
	Usage              *UsageService
	Triggers           *TriggersService
	Audit              *AuditService
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the API origin (self-host / dev). Must be https (loopback http allowed).
func WithBaseURL(u string) Option { return func(c *Client) { c.baseURL = u } }

// WithHTTPClient supplies a custom *http.Client (for proxies/transports). The SDK enforces
// no-redirect-following on a shallow copy so your client is not mutated.
func WithHTTPClient(hc *http.Client) Option { return func(c *Client) { c.httpClient = hc } }

// WithMaxRetries sets the number of retries after the first attempt for idempotent requests (default 2).
func WithMaxRetries(n int) Option { return func(c *Client) { c.maxRetries = n } }

// WithTimeout sets the per-request timeout (default 30s).
func WithTimeout(d time.Duration) Option { return func(c *Client) { c.timeout = d } }

// WithRefreshAuth sets a hook invoked at most once per request on a 401 to obtain a rotated bearer
// (OAuth flows). Returning a non-nil error or an empty string surfaces the 401.
func WithRefreshAuth(fn func(context.Context) (string, error)) Option {
	return func(c *Client) { c.refreshAuth = fn }
}

// WithDebug sets a sink for redacted, single-line diagnostics (never the raw key).
func WithDebug(fn func(string)) Option { return func(c *Client) { c.onDebug = fn } }

// WithAdvisoryHandler is called AT MOST ONCE if the server reports this SDK version is behind. The advisory
// rides an X-Webhook-Advisory header on a response you already made — the SDK never polls the module proxy
// on your behalf. Given a handler, the SDK writes nothing to stderr: it is your log, your rules.
func WithAdvisoryHandler(fn func(Advisory)) Option {
	return func(c *Client) { c.advisory.onAdvisory = fn }
}

// WithSilentAdvisories suppresses version advisories entirely, including the one-time stderr line.
func WithSilentAdvisories() Option {
	return func(c *Client) { c.advisory.silent = true }
}

// NewClient constructs a client for the given whk_ API key.
func NewClient(apiKey string, opts ...Option) (*Client, error) {
	if apiKey == "" {
		return nil, &ConfigError{Message: "an API key is required"}
	}
	c := &Client{
		apiKey:     apiKey,
		maxRetries: defaultMaxRetries,
		timeout:    defaultTimeout,
		sleep:      time.Sleep,
		rand:       rand.Float64,
		advisory:   &advisoryReporter{},
	}
	for _, opt := range opts {
		opt(c)
	}
	base, err := resolveBaseURL(c.baseURL)
	if err != nil {
		return nil, err
	}
	c.baseURL = base
	if c.httpClient == nil {
		c.httpClient = &http.Client{CheckRedirect: noRedirect}
	} else {
		hc := *c.httpClient
		hc.CheckRedirect = noRedirect
		c.httpClient = &hc
	}
	c.Endpoints = &EndpointsService{c: c, ProviderSecrets: &ProviderSecretsService{c}}
	c.Events = &EventsService{c: c}
	c.Deliveries = &DeliveriesService{c: c}
	c.ReplayDestinations = &ReplayDestinationsService{c: c}
	c.Subscriptions = &SubscriptionsService{c: c}
	c.Usage = &UsageService{c: c}
	c.Triggers = &TriggersService{c: c}
	c.Audit = &AuditService{c: c}
	return c, nil
}

// Whoami resolves the caller's own identity (validating the key).
func (c *Client) Whoami(ctx context.Context) (*AuthContext, error) {
	body, err := c.doRequest(ctx, http.MethodGet, "/v1/whoami", nil, true)
	if err != nil {
		return nil, err
	}
	v, err := decode[AuthContext](body)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// resolveBaseURL validates + normalises a base URL (defaulting to the hosted API). https-only except
// loopback http; no query/fragment; a trailing slash is stripped.
func resolveBaseURL(raw string) (string, error) {
	if raw == "" {
		raw = defaultBaseURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", &ConfigError{Message: "invalid base URL: " + raw}
	}
	loopback := u.Scheme == "http" && loopbackHosts[u.Hostname()]
	if u.Scheme != "https" && !loopback {
		return "", &ConfigError{Message: "base URL must be https (loopback http allowed): " + raw}
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", &ConfigError{Message: "base URL must not carry a query or fragment: " + raw}
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}

func withQuery(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func enc(s string) string { return url.PathEscape(s) }

// Ptr returns a pointer to v — a convenience for the optional pointer fields on the *Params structs,
// e.g. &EndpointsListParams{Limit: webhook.Ptr(50), Name: webhook.Ptr("prod")}.
func Ptr[T any](v T) *T { return &v }
