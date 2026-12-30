package connector

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSlowCLIRemainsAvailableAfterManualTest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	configDir := filepath.Join(home, ".gemini", "config")
	if err := os.MkdirAll(configDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "mcp_config.json"), []byte(`{"mcpServers":{"docs":{"command":"fixture-mcp"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	oldInterval, oldKick, oldRound := healthInterval, healthKick, healthRound
	kick, rounds := make(chan struct{}), make(chan struct{}, 4)
	healthInterval, healthKick, healthRound = time.Hour, kick, func() { rounds <- struct{}{} }
	defer func() { healthInterval, healthKick, healthRound = oldInterval, oldKick, oldRound }()

	a := AdapterConfig{ID: "agy", Type: "antigravity_acp", Executable: os.Args[0], Models: []string{"gemini-3.8-flash-high"}, Enabled: true}
	x, err := New(Config{Adapters: []AdapterConfig{a}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer func() { cancel(); x.Shutdown() }()
	h, err := x.TestAdapter(ctx, a)
	if err != nil || h.Health != "ready" {
		t.Fatalf("manual test: %+v %v", h, err)
	}

	// The fake ACP session setup takes six seconds. The old periodic
	// five-second deadline changed this successful scheme to unavailable.
	x.Start(ctx)
	for round := 0; round < 2; round++ {
		if round > 0 {
			select {
			case kick <- struct{}{}:
			case <-ctx.Done():
				t.Fatal("health loop did not accept the next round")
			}
		}
		select {
		case <-rounds:
		case <-ctx.Done():
			t.Fatal("background health check did not finish")
		}
		view := x.ListAdapters()[0]
		if view.Health != "ready" || view.HealthError != "" {
			t.Fatalf("background round %d replaced success: %+v", round, view)
		}
		if models := x.Models(); len(models) != 1 || models[0] != "agy/gemini-3.8-flash-high" {
			t.Fatalf("healthy model withdrawn: %v", models)
		}
	}

	// A shorter caller deadline still wins; no cached success masks failure.
	short, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	h, err = x.TestAdapter(short, a)
	if err != nil || h.Health != "unavailable" || !strings.Contains(h.Error, "context deadline exceeded") {
		t.Fatalf("caller deadline was ignored: %+v %v", h, err)
	}
	if strings.Contains(h.Error, "sign in") {
		t.Fatalf("timeout incorrectly diagnosed as an authentication problem: %s", h.Error)
	}
}

// Simulate a slow account lookup without contacting the model provider.
func slowAntigravityACP() {
	in := json.NewDecoder(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for {
		var req struct {
			ID     int
			Method string
		}
		if in.Decode(&req) != nil {
			return
		}
		result := json.RawMessage("{}")
		switch req.Method {
		case "initialize":
			result = json.RawMessage(`{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server"},"agentCapabilities":{"sessionCapabilities":{"close":{}}}}`)
		case "session/new":
			time.Sleep(6 * time.Second)
			result = json.RawMessage(`{"sessionId":"test","models":{"currentModelId":"gemini-3.8-flash-high","availableModels":[{"modelId":"gemini-3.8-flash-high","name":"Gemini 3.8 Flash (High)"}]}}`)
		case "session/close":
		default:
			return
		}
		if out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}) != nil {
			return
		}
	}
}
