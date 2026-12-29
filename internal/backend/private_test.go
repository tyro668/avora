package backend

import (
	"errors"
	"strings"
	"testing"
)

func TestExternalErrorDoesNotEchoProvider(t *testing.T) {
	for _, err := range []error{errors.New("local-marker"), Failure("PROTOCOL_MISMATCH: local-marker structured tool response"), Failure("AUTH_REQUIRED: local-marker"), Failure("PROVIDER_RATE_LIMITED: local-marker")} {
		if strings.Contains(ErrorBody(err).Message, "local-marker") {
			t.Fatal(err)
		}
	}
}

func TestLocalHTTPHintRequiresTypedStatus(t *testing.T) {
	for _, err := range []error{Failure("UPSTREAM_ERROR: provider HTTP 404: marker"), HTTPFailure(999)} {
		if hint := LocalHTTPStatus(err).LocalHint("en"); hint != "" {
			t.Fatalf("unexpected hint: %s", hint)
		}
	}
}
