package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/tyro668/avora/internal/lmbp"
	"github.com/tyro668/avora/internal/lmbp/store"
)

func TestConsumerModelRoutes(t *testing.T) {
	ctx := context.Background()
	st := store.NewMemory()
	g := &Gateway{cfg: Config{Store: st}, devs: map[string]*dstate{}}
	add := func(id, owner, status string, models ...string) {
		if err := st.CreateDevice(ctx, store.Device{ID: id, TenantID: "acme", OwnerID: owner, Status: status}); err != nil {
			t.Fatal(err)
		}
		if models != nil {
			g.devs[id] = &dstate{deviceID: id, models: models, conn: &websocket.Conn{}, ready: true}
		}
	}
	add("opaque", "alice", "active", "team/a/b", "same", "dev_gone/m", "single", "old/m", "offline/m")
	add("dev_two", "alice", "active", "same")
	add("old", "alice", "revoked")
	add("offline", "alice", "active")
	add("dev_foreign", "bob", "active", "single")
	for _, tt := range []struct {
		input, id, name string
		status          int
	}{
		{"opaque/team/a/b", "opaque", "team/a/b", 0}, {"team/a/b", "opaque", "team/a/b", 0},
		{"single", "opaque", "single", 0}, {"dev_two/same", "dev_two", "same", 0}, {"same", "", "", 400},
		{"offline/m", "", "", 503}, {"old/m", "", "", 404}, {"dev_gone/m", "", "", 404}, {"dev_foreign/single", "", "", 404},
	} {
		ds, name, code, status := g.resolve(ctx, "acme", "alice", tt.input)
		id := ""
		if ds != nil {
			id = ds.deviceID
		}
		if name != tt.name || status != tt.status || id != tt.id || (status == 400 && code != lmbp.ErrBadRequest) {
			t.Errorf("%q: %q %q %s %d", tt.input, id, name, code, status)
		}
	}
}

func TestConsumerRequestIdentity(t *testing.T) {
	r := newRig(t, lmbp.Flow{}, 0, 0)
	const chat = "/v1/chat/completions"
	const messages = "/v1/messages"
	original := `{"max_tokens":8,"messages":[{"content":"test","role":"user"}],"model":"echo","stream":false,"temperature":1}`
	for _, api := range []string{chat, messages} {
		key := "retry-" + api
		call := func(path, body string, status int) string {
			t.Helper()
			q := r.req(http.MethodPost, path, nil, map[string]string{"Idempotency-Key": key})
			q.Body = io.NopCloser(strings.NewReader(body))
			q.ContentLength = int64(len(body))
			resp := doReq(t, q)
			defer resp.Body.Close()
			data, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != status || status == 422 && !strings.Contains(string(data), lmbp.ErrIdempotency) {
				t.Errorf("%s → %s: %d (want %d) %v %s", api, path, resp.StatusCode, status, err, data)
			}
			return resp.Header.Get("X-Task-Id")
		}
		task := call(api, original, 200)
		for _, variant := range []string{original + " ", strings.Replace(original, `:1}`, `:1.0}`, 1), strings.Replace(original, `{"max_tokens"`, `{"metadata":{},"max_tokens"`, 1)} {
			call(api, variant, 422)
		}
		other := messages
		if api == messages {
			other = chat
		}
		call(other, original, 422)
		if again := call(api, original, 200); task == "" || task != again || r.exec.count(task) != 1 {
			t.Fatalf("unexpected dispatches for %s", api)
		}
	}
}

func TestConsumerErrorAndListShapes(t *testing.T) {
	r := newRigWith(t, lmbp.Flow{}, 0, 0, func(s store.Store) store.Store { return failRunningStore{s} })
	// spec/tools/check_consumer.py validates these synthetic responses against
	// OpenAPI, including both list variants before and after pairing.
	record := func(resp *http.Response, path string) []byte {
		t.Helper()
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		mime, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
		t.Logf("HTTP-FIXTURE %s %s %d %s %s", resp.Request.Method, path, resp.StatusCode, mime, data)
		return data
	}
	for _, anth := range []bool{false, true} {
		q := r.req(http.MethodGet, "/v1/models", nil, nil)
		if anth {
			q.Header.Set("anthropic-version", "2023-06-01")
			q.Header.Set("x-api-key", tenantKey)
			q.Header.Del("Authorization")
		}
		unpaired := q.Clone(q.Context())
		unpaired.Header.Set("X-End-User", "not-yet-paired")
		var empty map[string]any
		if err := json.Unmarshal(record(doReq(t, unpaired), q.URL.Path), &empty); err != nil {
			t.Fatal(err)
		}
		if data, ok := empty["data"].([]any); !ok || len(data) != 0 || empty["first_id"] != nil || empty["last_id"] != nil {
			t.Fatalf("empty list: %v", empty)
		}
		resp := doReq(t, q)
		var b struct {
			Object string           `json:"object"`
			First  *string          `json:"first_id"`
			Data   []map[string]any `json:"data"`
		}
		err := json.Unmarshal(record(resp, q.URL.Path), &b)
		if err != nil || resp.StatusCode != 200 || len(b.Data) == 0 {
			t.Fatalf("model list %v: %v %d", anth, err, resp.StatusCode)
		}
		m := b.Data[0]
		if anth {
			if b.First == nil || *b.First != m["id"] || m["type"] != "model" || m["created_at"] == nil || m["display_name"] == nil {
				t.Errorf("Anthropic: %+v", b)
			}
		} else if b.Object != "list" || m["object"] != "model" || m["capabilities"] == nil {
			t.Errorf("OpenAI: %+v", b)
		}
	}
	for _, tc := range []struct {
		del    string
		status int
	}{{"X-End-User", 400}, {"Authorization", 401}, {"", 404}} {
		q := r.req(http.MethodGet, "/lmbp/v1/tenant/tasks/missing/events", nil, nil)
		q.Header.Del(tc.del)
		res := doReq(t, q)
		data := record(res, "/lmbp/v1/tenant/tasks/{task}/events")
		if res.StatusCode != tc.status || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/problem+json") || !strings.Contains(string(data), `"code":`) {
			t.Errorf("event error: %v %s", res.StatusCode, data)
		}
	}
	// Pre-stream errors must use the same dialect as the POST, including a
	// storage failure after the task was created and a conflict on its key.
	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		key := "contract-" + path
		field := "code"
		if path == "/v1/messages" {
			field = "lmbp_code"
		}
		for _, tc := range []struct {
			status int
			code   string
		}{{400, lmbp.ErrBadRequest}, {401, lmbp.ErrUnauthenticated}, {500, lmbp.ErrInternal}, {422, lmbp.ErrIdempotency}} {
			body := map[string]any{"model": "echo", "messages": user("hi"), "max_tokens": 8}
			switch tc.status {
			case 400:
				body["max_tokens"] = -1
			case 422:
				body["max_tokens"] = 9
			}
			q := r.req(http.MethodPost, path, body, map[string]string{"Idempotency-Key": key})
			if tc.status == 401 {
				q.Header.Del("Authorization")
			}
			resp := doReq(t, q)
			data := record(resp, path)
			var got struct {
				Error map[string]any `json:"error"`
			}
			if json.Unmarshal(data, &got) != nil || resp.StatusCode != tc.status || got.Error[field] != tc.code {
				t.Errorf("%s: expected %d %s, got %d %s", path, tc.status, tc.code, resp.StatusCode, data)
			}
			if tc.status == 500 && (resp.Header.Get("X-Task-Id") == "" || r.exec.count(resp.Header.Get("X-Task-Id")) != 0) {
				t.Errorf("%s: failed start should carry a task id without dispatch", path)
			}
		}
	}
}
