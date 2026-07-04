package webhook

import (
	"regexp"
	"strings"
)

// Secret redaction. The SDK holds a bearer credential; a leaked key in an error message or a debug
// line is a credential-disclosure bug. Every string that could reach a human is passed through a
// redactor. Two layers: exact (replace the registered secret(s) verbatim) + structural (a backstop that
// redacts platform tokens whk_/whsec_ and Bearer credentials even when the exact value wasn't registered).

const redacted = "[redacted]"

// Below this length a "secret" is too short to be a real credential; redacting it risks nuking output.
const minRedactableLength = 6

var (
	wellKnownToken = regexp.MustCompile(`(whk|whsec)_[A-Za-z0-9_-]{4,}`)
	bearerToken    = regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9._~+/=-]+`)
)

// redactWellKnown redacts platform tokens + Bearer credentials from arbitrary text (a structural backstop).
func redactWellKnown(s string) string {
	s = wellKnownToken.ReplaceAllString(s, redacted)
	return bearerToken.ReplaceAllString(s, "Bearer "+redacted)
}

// newRedactor builds a redactor bound to the caller's known secret(s). Each registered secret is
// replaced verbatim (regex-free, so a secret with regex-special characters is treated literally), then
// the structural backstop is applied. Secrets shorter than minRedactableLength are ignored.
func newRedactor(secrets []string) func(string) string {
	seen := make(map[string]bool)
	var known []string
	for _, s := range secrets {
		if len(s) >= minRedactableLength && !seen[s] {
			seen[s] = true
			known = append(known, s)
		}
	}
	return func(s string) string {
		for _, secret := range known {
			s = strings.ReplaceAll(s, secret, redacted)
		}
		return redactWellKnown(s)
	}
}
