package grokbuild

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/lmbp"
)

func TestDisplayName(t *testing.T) {
	for _, locale := range []string{"zh-Hans", "en-US"} {
		d := Definition().Display(locale)
		if d.Name != "Grok Build ACP" || d.Label != d.Name {
			t.Errorf("%s: name %q, label %q", locale, d.Name, d.Label)
		}
	}
}

func fixture(t *testing.T) backend.Backend {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GROK_AUTH_PATH", filepath.Join(home, "auth.json"))
	a := Definition().New(backend.Config{Type: "grok_build", Executable: os.Args[0], Models: []string{"m", "second"}, Enabled: true}, backend.Dependencies{}).(*Adapter)
	t.Cleanup(a.Close)
	return a
}

func TestProcessContract(t *testing.T) {
	a := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if models, err := a.Models(ctx); err != nil || len(models) != 2 {
		t.Fatalf("models: %v %v", models, err)
	}
	var text strings.Builder
	done, err := a.Execute(ctx, lmbp.TaskRun{Model: "m", Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("hello")}}}, &backend.Emitter{Emit: func(d lmbp.TaskDelta) error { text.WriteString(d.Text); return nil }})
	if err != nil || done.FinishReason != "stop" || text.String() != "hello world" || done.Usage.PromptTokens != 6 || done.Usage.CompletionTokens != 4 {
		t.Fatalf("result: %v %v %q", done, err, text.String())
	}
}

func TestReasoningCatalogAndWireEffort(t *testing.T) {
	a := fixture(t).(*Adapter)
	catalog, err := a.Catalog(context.Background())
	if err != nil || len(catalog) != 2 || !catalog[0].ReasoningKnown || catalog[0].DefaultReasoningEffort != "high" || len(catalog[0].ReasoningEfforts) != 4 || len(catalog[1].ReasoningEfforts) != 0 {
		t.Fatalf("catalog: %+v %v", catalog, err)
	}
	for _, effort := range []string{"", "default", "low", "medium", "high", "xhigh", "none", "max"} {
		t.Run(effort, func(t *testing.T) {
			a := fixture(t).(*Adapter)
			a.config.ReasoningEffort = effort
			want := Definition().Effort(effort)
			if want == "" {
				want = "default"
			}
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			_, err := a.Execute(ctx, lmbp.TaskRun{Model: "m", Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("hello\nexpect-effort=" + want)}}}, &backend.Emitter{Emit: func(lmbp.TaskDelta) error { return nil }})
			if effort == "none" || effort == "max" {
				if err == nil || !strings.Contains(err.Error(), "CAPABILITY_UNSUPPORTED") {
					t.Fatalf("unsupported accepted: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCatalogDoesNotInventEfforts(t *testing.T) {
	var s session
	if err := json.Unmarshal([]byte(`{"models":{"availableModels":[{"modelId":"unknown"},{"modelId":"fixed","_meta":{"supportsReasoningEffort":false,"reasoningEfforts":[{"value":"low"}]}},{"modelId":"optional","_meta":{"supportsReasoningEffort":true,"reasoningEfforts":[{"id":"none","default":true}]}}]}}`), &s); err != nil {
		t.Fatal(err)
	}
	catalog, err := s.catalog(false)
	if err != nil || catalog[0].ReasoningKnown || !catalog[1].ReasoningKnown || len(catalog[1].ReasoningEfforts) != 0 || catalog[2].ReasoningEfforts[0].Value != "none" {
		t.Fatalf("%+v %v", catalog, err)
	}
}

func TestMaxOutputReachesGrokConfig(t *testing.T) {
	a := fixture(t).(*Adapter)
	a.config.MaxOutputTokens = 3000
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if _, err := a.Execute(ctx, lmbp.TaskRun{Model: "m", Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("hello\nexpect-max-out=3000")}}}, &backend.Emitter{Emit: func(lmbp.TaskDelta) error { return nil }}); err != nil {
		t.Fatal(err)
	}
}

func TestUnsafeSession(t *testing.T) {
	for _, tc := range []struct{ mode, want string }{
		{"signedout", "AUTH_REQUIRED"}, {"expired", "AUTH_REQUIRED"}, {"missing", "POLICY_DENIED"}, {"exposed", "POLICY_DENIED"}, {"silent", "POLICY_DENIED"}, {"ignored", "CAPABILITY_UNSUPPORTED"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			a := fixture(t).(*Adapter)
			home, _ := a.userHomeDir()
			t.Setenv("GROK_AUTH_PATH", filepath.Join(home, tc.mode))
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, err := a.Execute(ctx, request("private"), &backend.Emitter{Emit: func(lmbp.TaskDelta) error { t.Fatal("unexpected output"); return nil }})
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) || a.Idle() != nil {
				t.Fatalf("unexpected result: %v", err)
			}
			if _, err := os.Stat(filepath.Join(home, "unexpected")); !os.IsNotExist(err) {
				t.Fatal("prompt sent before session was ready")
			}
		})
	}
}

func TestPermissionRequestRefused(t *testing.T) {
	a := fixture(t)
	_, err := a.Execute(context.Background(), request("refuse-permission"), &backend.Emitter{})
	if err == nil || !strings.HasPrefix(err.Error(), "POLICY_DENIED") {
		t.Fatal(err)
	}
}
