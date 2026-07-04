package webhook

import (
	"errors"
	"testing"
	"time"
)

func TestErrorFromResponse(t *testing.T) {
	cases := []struct {
		status int
		code   string
	}{
		{400, CodeValidation},
		{401, CodeUnauthorized},
		{403, CodeForbidden},
		{404, CodeNotFound},
		{409, CodeEndpointPaused},
		{429, CodeRateLimited},
		{502, CodeTargetUnreachable},
	}
	for _, c := range cases {
		e := errorFromResponse(c.status, "", "", "", 0)
		if e.Code != c.code || e.Status != c.status {
			t.Errorf("status %d: got code %q status %d", c.status, e.Code, e.Status)
		}
		if e.Message != defaultMessage[c.code] {
			t.Errorf("status %d: default message not applied", c.status)
		}
	}
}

func TestErrorFromResponse_ServerMessageAndFields(t *testing.T) {
	e := errorFromResponse(400, "", "endpoint name is required", "req_abc", 0)
	if e.Message != "endpoint name is required" || e.Code != CodeValidation {
		t.Errorf("server message not preferred: %+v", e)
	}
	e = errorFromResponse(429, "", "", "req_x", 5*time.Second)
	if e.RetryAfter != 5*time.Second || e.RequestID != "req_x" {
		t.Errorf("fields not threaded: %+v", e)
	}
}

func TestErrorFromResponse_BodyCodeWins(t *testing.T) {
	e := errorFromResponse(400, CodeNotFound, "", "", 0)
	if e.Code != CodeNotFound || e.Status != 400 {
		t.Errorf("body code should win: %+v", e)
	}
}

func TestErrorFromResponse_Unmodelled(t *testing.T) {
	e := errorFromResponse(500, "", "", "", 0)
	if e.Code != "" || e.Status != 500 {
		t.Errorf("unmodelled status should have empty code: %+v", e)
	}
}

func TestErrorHelpers(t *testing.T) {
	var err error = errorFromResponse(404, "", "", "", 0)
	if !IsNotFound(err) || IsUnauthorized(err) {
		t.Errorf("Is* helpers wrong for 404")
	}
	if !errors.As(err, new(*Error)) {
		t.Errorf("errors.As should extract *Error")
	}
}
