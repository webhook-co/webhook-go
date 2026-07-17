package webhook

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestErrorStrings(t *testing.T) {
	e := &Error{Status: 404, Code: CodeNotFound, Message: "gone"}
	if !strings.Contains(e.Error(), "NOT_FOUND") || !strings.Contains(e.Error(), "gone") {
		t.Errorf("Error() = %q", e.Error())
	}
	un := &Error{Status: 500, Message: "boom"} // no code
	if strings.Contains(un.Error(), "()") || !strings.Contains(un.Error(), "500") {
		t.Errorf("codeless Error() = %q", un.Error())
	}
	if (&ConnectionError{BaseURL: "https://api.webhook.co"}).Error() == "" {
		t.Errorf("ConnectionError.Error() empty")
	}
	if (&ConfigError{Message: "bad"}).Error() != "webhook: bad" {
		t.Errorf("ConfigError.Error() wrong")
	}
}

func TestIsHelpers(t *testing.T) {
	cases := []struct {
		status int
		fn     func(error) bool
	}{
		{403, IsForbidden},
		{400, IsValidation},
		{409, IsEndpointPaused},
	}
	for _, c := range cases {
		err := error(errorFromResponse(c.status, "", "", "", 0))
		if !c.fn(err) {
			t.Errorf("Is helper false for status %d", c.status)
		}
		if IsNotFound(err) {
			t.Errorf("IsNotFound true for status %d", c.status)
		}
	}
	if IsForbidden(&ConnectionError{}) {
		t.Errorf("Is* should be false for a non-*Error")
	}
}

func TestListPageVariants(t *testing.T) {
	c, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":[{"id":"ev1"}],"nextCursor":"n"}`)})
	epID := "e1"
	items, next, err := c.Events.ListPage(ctx(), &EventsListParams{EndpointID: &epID})
	if err != nil || len(items) != 1 || next == nil || *next != "n" {
		t.Errorf("events ListPage: items=%v next=%v err=%v", items, next, err)
	}

	c2, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":[{"id":"d1"}],"nextCursor":null}`)})
	ditems, dnext, derr := c2.Deliveries.ListPage(ctx(), &DeliveriesListParams{Status: []string{"failed"}})
	if derr != nil || len(ditems) != 1 || dnext != nil {
		t.Errorf("deliveries ListPage: items=%v next=%v err=%v", ditems, dnext, derr)
	}
}

func TestMalformedListResponses(t *testing.T) {
	// getItems decode error
	c, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{"items":"not-an-array"}`)})
	if _, err := c.ReplayDestinations.List(ctx()); err == nil {
		t.Errorf("want decode error from getItems")
	}
	// getPage decode error surfaces via the iterator
	c2, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{not json`)})
	it := c2.Endpoints.List(nil)
	if it.Next(ctx()) {
		t.Errorf("iterator should not advance on a malformed page")
	}
	if it.Err() == nil {
		t.Errorf("iterator Err should be set")
	}
}

func TestWithTimeoutOption(t *testing.T) {
	c, _, _ := newTestClient(t, []rtItem{jsonResp(200, `{"orgId":"o1","scopes":[]}`)}, WithTimeout(5*time.Second))
	if c.timeout != 5*time.Second {
		t.Errorf("timeout = %v", c.timeout)
	}
	if _, err := c.Whoami(context.Background()); err != nil {
		t.Fatal(err)
	}
}
