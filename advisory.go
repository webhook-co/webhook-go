package webhook

// CLIENT VERSION ADVISORIES (receiving end) + the versioned User-Agent.
//
// The SDK identifies itself in its User-Agent; when this version is behind, the API answers with an
// `x-webhook-advisory` header ON A RESPONSE THE CALLER ALREADY ASKED FOR. So the SDK never polls the module
// proxy, never makes an unsolicited network call from inside your service, and works fine offline — you
// simply hear nothing.
//
// House rules, because a library that nags is a library people fork to shut it up:
//   - report ONCE per client, not once per request;
//   - prefer the caller's own handler; fall back to a single stderr line;
//   - be silenceable, and never break a request if any of this goes wrong.

import (
	"fmt"
	"os"
	"regexp"
	"runtime"
	"sync"
)

// Version is this SDK's version, used in the User-Agent so the server can tell whether to advise an update.
//
// ⚠️ It MUST match the release tag. `go test` asserts it against the module path's expectations and the
// release workflow refuses to publish a tag that disagrees — a User-Agent that LIES about its version would
// make the server's advisory target the wrong people (or nobody).
const Version = "0.5.0"

const (
	advisoryHeader    = "X-Webhook-Advisory"
	deprecationHeader = "Deprecation"
)

// userAgent identifies the client, version and runtime. Nothing about the caller, their org, or their key.
func userAgent() string {
	return fmt.Sprintf("webhook-co-go/%s (%s; %s/%s)", Version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}

// Advisory is a version advisory from the server. Deprecated means BELOW the supported floor — a version
// that is genuinely broken, not merely old.
type Advisory struct {
	Deprecated bool
	Current    string
	Latest     string
	// Message is a ready-to-log sentence. Ignore it and use the fields if you prefer.
	Message string
}

var advisoryPattern = regexp.MustCompile(`^(update-available|deprecated);\s*current=([\w.+-]+);\s*latest=([\w.+-]+)$`)

// parseAdvisory returns nil for an absent OR malformed header. The server is not this SDK's parser: a
// garbled or hostile header must never panic inside a caller's request path. The worst it can do is nothing.
func parseAdvisory(header, deprecation string) *Advisory {
	if header == "" {
		return nil
	}
	m := advisoryPattern.FindStringSubmatch(header)
	if m == nil {
		return nil
	}
	kind, current, latest := m[1], m[2], m[3]
	deprecated := kind == "deprecated" || deprecation == "true"
	message := fmt.Sprintf(
		"webhook.co: a newer SDK is available (%s -> %s). Upgrade with: go get github.com/webhook-co/webhook-go@latest",
		current, latest,
	)
	if deprecated {
		message = fmt.Sprintf(
			"webhook.co: this SDK version (%s) is no longer supported and may misbehave. Upgrade to %s: go get github.com/webhook-co/webhook-go@latest",
			current, latest,
		)
	}
	return &Advisory{Deprecated: deprecated, Current: current, Latest: latest, Message: message}
}

// advisoryReporter fires AT MOST ONCE per client. A per-request nag would be a bug, not a feature.
type advisoryReporter struct {
	onAdvisory func(Advisory)
	silent     bool
	warn       func(string)
	once       sync.Once
}

func (r *advisoryReporter) report(header, deprecation string) {
	if r == nil || r.silent {
		return
	}
	advisory := parseAdvisory(header, deprecation)
	if advisory == nil {
		return
	}
	r.once.Do(func() {
		defer func() {
			// The caller's handler panicked. That is THEIR bug — it must not surface as a failed API call.
			_ = recover()
		}()
		switch {
		case r.onAdvisory != nil:
			r.onAdvisory(*advisory)
		case r.warn != nil:
			r.warn(advisory.Message)
		default:
			fmt.Fprintln(os.Stderr, advisory.Message)
		}
	})
}
