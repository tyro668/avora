package lmbpserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	lmbpserver "github.com/tyro668/avora/sdk/go"
)

// B1: the public request types are driven by the spec. Every property
// spec/openapi.yaml declares for ChatRequest / MessagesRequest must be a
// field of the Go type, so callers can send it without raw JSON.
func openapiProps(t *testing.T, schema string) []string {
	t.Helper()
	b, err := os.ReadFile("../../spec/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	var out []string
	in, props := false, false
	for _, l := range lines {
		ind := len(l) - len(strings.TrimLeft(l, " "))
		switch {
		case l == "    "+schema+":":
			in = true
			continue
		case !in:
			continue
		case strings.TrimSpace(l) != "" && ind <= 4:
			return out
		case l == "      properties:":
			props = true
			continue
		case props && strings.TrimSpace(l) != "" && ind <= 6:
			props = false
		case props && ind == 8 && strings.Contains(l, ":"):
			out = append(out, strings.SplitN(strings.TrimSpace(l), ":", 2)[0])
		}
	}
	if len(out) == 0 {
		t.Fatalf("no properties for %s", schema)
	}
	return out
}

func jsonFields(v any) map[string]bool {
	m := map[string]bool{}
	rt := reflect.TypeOf(v)
	for i := 0; i < rt.NumField(); i++ {
		m[strings.Split(rt.Field(i).Tag.Get("json"), ",")[0]] = true
	}
	return m
}

func TestPublicRequestTypesCoverSchema(t *testing.T) {
	for _, c := range []struct {
		schema string
		v      any
	}{
		{"ChatRequest", lmbpserver.ChatRequest{}},
		{"MessagesRequest", lmbpserver.MessagesRequest{}},
	} {
		have := jsonFields(c.v)
		for _, p := range openapiProps(t, c.schema) {
			if !have[p] {
				t.Errorf("%s: spec property %q has no Go field", c.schema, p)
			}
		}
	}
}

func TestClientPreservesRejectedControls(t *testing.T) {
	r := newRig(t, lmbpserver.NewMemoryStore())
	r.pair(t, "u1")
	c, err := r.srv.Client("acme", "u1")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const base = `{"model":"m1","max_tokens":20,"messages":[{"role":"user","content":"hi"}],`
	for _, tc := range []struct {
		control  string
		messages bool
		reject   bool
	}{
		{`"seed":0`, false, true}, {`"parallel_tool_calls":false`, false, true},
		{`"response_format":{"type":"json_object"}`, false, true},
		{`"response_format":{"type":"text"},"presence_penalty":0`, false, false},
		{`"thinking":{"type":"enabled"}`, true, true}, {`"thinking":{"type":"disabled"}`, true, false},
	} {
		t.Run(tc.control, func(t *testing.T) {
			b := []byte(base + tc.control + `}`)
			var err error
			if tc.messages {
				var req lmbpserver.MessagesRequest
				if err := json.Unmarshal(b, &req); err != nil {
					t.Fatal(err)
				}
				_, err = c.Messages(ctx, req)
			} else {
				var req lmbpserver.ChatRequest
				if err := json.Unmarshal(b, &req); err != nil {
					t.Fatal(err)
				}
				_, err = c.ChatCompletion(ctx, req)
			}
			if tc.reject {
				var apiErr *lmbpserver.APIError
				if !errors.As(err, &apiErr) || apiErr.Status != 400 || apiErr.Code != "BAD_REQUEST" {
					t.Fatalf("want BAD_REQUEST, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
