package antigravity

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/acp"
	"github.com/tyro668/avora/internal/lmbp"
)

func fixture(t *testing.T) backend.Backend {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.WriteFile(filepath.Join(home, "fixture-agy-login"), []byte("signed in"), 0600); err != nil {
		t.Fatal(err)
	}
	a := Definition().New(backend.Config{Type: "antigravity_acp", Executable: os.Args[0], Models: []string{"m"}, Enabled: true}, backend.Dependencies{}).(*Adapter)
	t.Cleanup(a.Close)
	return a
}
func TestProcessContract(t *testing.T) {
	a := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if ids, err := a.Models(ctx); err != nil || len(ids) != 5 {
		t.Fatalf("models %v %v", ids, err)
	}
	var text strings.Builder
	done, err := a.Execute(ctx, lmbp.TaskRun{Model: "m", Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("hello")}}}, &backend.Emitter{Emit: func(d lmbp.TaskDelta) error { text.WriteString(d.Text); return nil }})
	if err != nil || done.FinishReason != "stop" || text.String() != "hello world" || done.Usage.PromptTokens != 3 || done.Usage.CompletionTokens != 4 {
		t.Fatalf("result %v %v %q", done, err, text.String())
	}
}
func TestDiscoveryAndInferenceWithGlobalMCP(t *testing.T) {
	a := fixture(t).(*Adapter)
	home, err := a.userHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const config = `{"mcpServers":{"docs":{"command":"fixture-mcp"}}}`
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	models, err := a.Catalog(ctx)
	if err != nil || !backend.Has(backend.ModelIDs(models), "flash-high") {
		t.Fatalf("catalog with MCP configured: %+v, %v", models, err)
	}
	if login := a.LoginStatus(ctx); login.State != "ready" {
		t.Fatalf("login with MCP configured: %+v", login)
	}
	a.config.Models = []string{"flash-high"}
	if health := a.Probe(ctx); health.Health != "ready" || !backend.Has(health.Models, "flash-high") {
		t.Fatalf("inference readiness with MCP configured: %+v", health)
	}
	a.config.ReasoningEffort = "low"
	run := lmbp.TaskRun{Model: "flash-high", Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("hello\nexpect-model=flash-low")}}}
	var response strings.Builder
	done, err := a.Execute(ctx, run, &backend.Emitter{Emit: func(d lmbp.TaskDelta) error {
		response.WriteString(d.Text)
		return nil
	}})
	if err != nil || done == nil || done.FinishReason != "stop" || response.String() != "hello world" {
		t.Fatalf("inference with MCP configured: %+v %q %v", done, response.String(), err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != config {
		t.Fatalf("MCP configuration changed: %v", err)
	}
}

func TestCatalogReportsSignedOutAccount(t *testing.T) {
	a := fixture(t).(*Adapter)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, "fixture-agy-login")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := a.Catalog(ctx); err == nil || err.Error() != "AUTH_REQUIRED" || strings.Contains(err.Error(), "fixture-private-detail") {
		t.Fatalf("unexpected catalog error: %v", err)
	}
	if login := a.LoginStatus(ctx); login.State != "required" {
		t.Fatalf("login: %+v", login)
	}
	if health := a.Probe(ctx); health.AuthState != "required" || health.Health != "unavailable" {
		t.Fatalf("health: %+v", health)
	}
}

func TestEffortUsesAvailableVariants(t *testing.T) {
	models, err := parseCatalog([]acpModel{
		{"flash-high", "Flash (High)"}, {"flash-low", "Flash (Low)"},
		{"gpt-oss-120b-medium", "GPT-OSS 120B (Medium)"}, {"claude-thinking", "Claude (Thinking)"},
		{"other-high", "Different"}, {"other-low", "Unrelated"},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(models[0].ReasoningEfforts) != 2 || models[0].DefaultReasoningEffort != "high" || models[0].ReasoningEfforts[0].Model != "flash-low" {
		t.Fatalf("%+v", models[0])
	}
	for _, m := range models[2:] {
		if len(m.ReasoningEfforts) != 0 {
			t.Fatalf("invented capability: %+v", m)
		}
	}
}

func TestReasoningVariantWireModel(t *testing.T) {
	for _, tc := range []struct{ model, effort, want string }{
		{"flash-high", "", "flash-high"}, {"flash-high", "default", "flash-high"}, {"flash-high", "off", ""},
		{"flash-high", "low", "flash-low"}, {"flash-low", "medium", "flash-medium"}, {"flash-low", "high", "flash-high"},
		{"flash-high", "none", ""}, {"flash-high", "xhigh", ""}, {"m", "low", ""}, {"custom", "low", ""},
	} {
		t.Run(tc.model+"/"+tc.effort, func(t *testing.T) {
			a := fixture(t).(*Adapter)
			a.config.ReasoningEffort = tc.effort
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			_, err := a.Execute(ctx, lmbp.TaskRun{Model: tc.model, Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("hello\nexpect-model=" + tc.want)}}}, &backend.Emitter{Emit: func(lmbp.TaskDelta) error { return nil }})
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "CAPABILITY_UNSUPPORTED") {
					t.Fatalf("expected capability error, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCatalogSelectsXHighAndRequiresImageNegotiation(t *testing.T) {
	models, err := parseCatalog([]acpModel{{"neon-high", "Neon (High)"}, {"neon-xhigh", "Neon (XHigh)"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if model, err := backend.ResolveEffort(models, "neon-high", "xhigh"); err != nil || model != "neon-xhigh" {
		t.Fatal(model, err)
	}
	if len(models[0].InputModalities) > 0 {
		t.Fatal("advertised unsupported images")
	}
	l := lease{Lease: &acp.Lease{Server: &acp.Server{}}, catalog: models}
	if _, err := l.run(context.Background(), "neon-high", "", nil, &turn{imageBytes: 4}); err != backend.Failure("CAPABILITY_UNSUPPORTED") {
		t.Fatal(err)
	}
}
