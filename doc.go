// Package webhook is the official Go SDK for the webhook.co API.
//
// It provides a typed client with the hardening you'd otherwise hand-roll: bearer auth, bounded
// retries with jitter, cursor pagination, idempotency, and secret redaction.
//
//	client, err := webhook.NewClient(os.Getenv("WEBHOOK_API_KEY"))
//	if err != nil {
//		log.Fatal(err)
//	}
//	it := client.Endpoints.List(nil)
//	for it.Next(ctx) {
//		ep := it.Value()
//		fmt.Println(ep.ID, ep.Name)
//	}
//	if err := it.Err(); err != nil {
//		log.Fatal(err)
//	}
//
// The API key is a whk_-prefixed token from your dashboard. Keep it server-side — this SDK never
// prints it, but it's still a credential.
package webhook
