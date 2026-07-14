package webhook

// The MODEL DRIFT guard.
//
// models.go is hand-written (the TS and Python SDKs generate their types from the spec; Go does not). That
// made it the last place an SDK type could silently disagree with the wire contract: a field renamed or
// added server-side would decode into nothing, and every test would still pass. The route-coverage ratchet
// (spec_coverage_test.go) proves we CALL every route; it says nothing about whether we can READ the
// responses correctly. This closes that.
//
// For each public model we assert, against the vendored spec:
//   - every property in the schema has a matching Go field (else: a new/renamed server field decodes into
//     nothing and the caller silently sees a zero value);
//   - every Go field exists in the schema (else: we expose a field the API does not send, which is dead
//     weight at best and a lie at worst);
//   - every NULLABLE property is a POINTER in Go. This is the subtle one: JSON null decoded into a
//     non-pointer int/string silently becomes 0/"" — indistinguishable from a real zero. `Usage.EventCap`
//     nil means "no cap"; 0 would mean "cap of zero events". Getting this wrong is a correctness bug, not
//     a style nit.
//
// Rather than swap models.go for oapi-codegen output — which would rename every public type (ID -> ID, …)
// and break every user of the SDK for no behavioural gain — we keep the hand-written API and enforce that
// it MATCHES the generated truth. Same guarantee, no breaking change.

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// modelToSchema maps each public Go model to its OpenAPI component. Add an entry when you add a model; a
// model with no entry is unguarded, so `TestEveryModelIsDriftGuarded` fails until you map or exempt it.
func modelToSchema() map[string]any {
	return map[string]any{
		"Endpoint":                 Endpoint{},
		"CreatedEndpoint":          CreatedEndpoint{},
		"DeletedEndpoint":          DeletedEndpoint{},
		"Event":                    Event{},
		"EventSummary":             EventSummary{},
		"Delivery":                 Delivery{},
		"DeliveryAttempt":          DeliveryAttempt{},
		"ReplayDestination":        ReplayDestination{},
		"CreatedReplayDestination": CreatedReplayDestination{},
		"RotatedSigningSecret":     RotatedSigningSecret{},
		"SigningSecretMetadata":    SigningSecretMetadata{},
		"Subscription":             Subscription{},
		"AddedProviderSecret":      AddedProviderSecret{},
		"ProviderSecretSummary":    ProviderSecretSummary{},
		"AuthContext":              AuthContext{},
	}
}

// Models with no 1:1 component in the spec (inline/anonymous response shapes, or envelopes the SDK unwraps).
// Each needs a REASON — an entry here means the model is unguarded against the wire contract.
var modelExemptions = map[string]string{
	"RevealedIngestURL":        "inline response shape (EndpointsRevealIngestUrlResponse) — single nullable field, checked by TestRevealIngestUrlNilForPreSealedEndpoint",
	"DeletedEvent":             "inline response shape (EventsDeleteResponse)",
	"Usage":                    "inline response shape (UsageGetResponse)",
	"Trigger":                  "inline response shape (TriggersCreateResponse)",
	"RevokedTrigger":           "inline response shape (TriggersRevokeResponse) — {id} only",
	"TriggersWaitResult":       "inline response shape (TriggersWaitResponse); Events stays json.RawMessage by design",
	"ReplayDestinationDeleted": "inline response shape",
	"SubscriptionDeleted":      "inline response shape",
	"RevokedProviderSecret":    "inline response shape",
	"EventPayload":             "inline response shape (EventsGetPayloadResponse); the SDK decodes base64 into bytes",
	"EventsTailResponse":       "inline response shape (EventsTailResponse)",
	"AuditVerifyResult":        "a type alias for json.RawMessage — deliberately opaque",
	"Organization":             "inline nested object under AuthContext.organization — not a top-level spec component",
}

type schemaDoc struct {
	Components struct {
		Schemas map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		} `json:"schemas"`
	} `json:"components"`
}

func loadSchemas(t *testing.T) schemaDoc {
	t.Helper()
	raw, err := os.ReadFile("testdata/openapi.json")
	if err != nil {
		t.Fatalf("read vendored spec: %v", err)
	}
	var doc schemaDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse vendored spec: %v", err)
	}
	return doc
}

// isNullable reports whether a property schema admits JSON null (`{"anyOf":[..., {"type":"null"}]}` or
// `{"type":["string","null"]}`). Such a field MUST be a pointer in Go — otherwise null silently decodes to
// the zero value and the caller cannot tell "absent" from "zero".
func isNullable(prop json.RawMessage) bool {
	var s struct {
		Type  json.RawMessage   `json:"type"`
		AnyOf []json.RawMessage `json:"anyOf"`
		OneOf []json.RawMessage `json:"oneOf"`
	}
	if err := json.Unmarshal(prop, &s); err != nil {
		return false
	}
	for _, variant := range append(s.AnyOf, s.OneOf...) {
		var v struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(variant, &v); err == nil && v.Type == "null" {
			return true
		}
	}
	if len(s.Type) > 0 {
		var multi []string
		if err := json.Unmarshal(s.Type, &multi); err == nil {
			for _, tt := range multi {
				if tt == "null" {
					return true
				}
			}
		}
	}
	return false
}

// jsonFields maps a struct's JSON field names to their Go types, skipping `json:"-"`.
func jsonFields(v any) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	rt := reflect.TypeOf(v)
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		tag := f.Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" || name == "-" {
			continue
		}
		out[name] = f.Type
	}
	return out
}

func TestModelsMatchTheSpecSchemas(t *testing.T) {
	doc := loadSchemas(t)
	for name, model := range modelToSchema() {
		t.Run(name, func(t *testing.T) {
			schema, ok := doc.Components.Schemas[name]
			if !ok {
				t.Fatalf("no component schema named %q in the vendored spec", name)
			}
			fields := jsonFields(model)

			// 1. Every spec property must have a Go field. A missing one decodes into NOTHING.
			for prop := range schema.Properties {
				if _, ok := fields[prop]; !ok {
					t.Errorf("spec property %q has no Go field — it would decode into nothing", prop)
				}
			}

			// 2. Every Go field must exist in the spec — no invented fields.
			for field := range fields {
				if _, ok := schema.Properties[field]; !ok {
					t.Errorf("Go field %q is not in the spec schema", field)
				}
			}

			// 3. Every NULLABLE property must be a pointer, or JSON null silently becomes a zero value.
			for prop, propSchema := range schema.Properties {
				goType, ok := fields[prop]
				if !ok {
					continue // already reported above
				}
				nullable := isNullable(propSchema)
				pointerish := goType.Kind() == reflect.Ptr || goType.Kind() == reflect.Slice ||
					goType.Kind() == reflect.Map || goType.Kind() == reflect.Interface
				if nullable && !pointerish {
					t.Errorf("property %q is NULLABLE in the spec but Go field is %s (not a pointer) — "+
						"a JSON null would silently decode to the zero value", prop, goType)
				}
			}
		})
	}
}

// A model with neither a schema mapping nor an exemption is unguarded — and an unguarded hand-written model
// is exactly how a type drifts from the wire contract without anything failing.
func TestEveryModelIsDriftGuarded(t *testing.T) {
	guarded := modelToSchema()
	declared := declaredModels(t)
	var unguarded []string
	for _, name := range declared {
		if _, ok := guarded[name]; ok {
			continue
		}
		if _, ok := modelExemptions[name]; ok {
			continue
		}
		unguarded = append(unguarded, name)
	}
	sort.Strings(unguarded)
	if len(unguarded) > 0 {
		t.Errorf("models with no schema mapping and no exemption (map them in modelToSchema, or exempt "+
			"them WITH A REASON): %v", unguarded)
	}
}

// An exemption for a model we DO guard masks the check — same masking trap as the route ratchet.
func TestNoModelIsBothGuardedAndExempted(t *testing.T) {
	guarded := modelToSchema()
	for name := range modelExemptions {
		if _, ok := guarded[name]; ok {
			t.Errorf("model %q is exempted despite being drift-guarded — delete the exemption", name)
		}
	}
}

func TestEveryModelExemptionCarriesAReason(t *testing.T) {
	for name, reason := range modelExemptions {
		if strings.TrimSpace(reason) == "" {
			t.Errorf("model exemption with no reason: %s", name)
		}
	}
}

// declaredModels parses models.go for its exported type declarations, so a NEW model cannot be added without
// either a schema mapping or a reasoned exemption. (Reading the source beats a hand-kept list, which would
// itself be the kind of thing that silently rots.)
func declaredModels(t *testing.T) []string {
	t.Helper()
	src, err := os.ReadFile("models.go")
	if err != nil {
		t.Fatalf("read models.go: %v", err)
	}
	var names []string
	for _, line := range strings.Split(string(src), "\n") {
		if !strings.HasPrefix(line, "type ") {
			continue
		}
		rest := strings.TrimPrefix(line, "type ")
		name := strings.FieldsFunc(rest, func(r rune) bool { return r == ' ' || r == '\t' })[0]
		if name == "" || !strings.ContainsAny(name[:1], "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			continue
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		t.Fatal("parsed no models from models.go — the parser is broken, so this guard is vacuous")
	}
	return names
}
