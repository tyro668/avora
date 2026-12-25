package connector

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/audit"
)

func TestAdapterIDSkipsRetainedHistory(t *testing.T) {
	dir := t.TempDir()
	al, err := audit.Open(filepath.Join(dir, "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer al.Close()
	cfg := Config{DataKey: keyA, AdapterFile: filepath.Join(dir, "adapters.enc"), Audit: al}
	x, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a := AdapterConfig{Type: "ollama_http", BaseURL: "http://127.0.0.1:11434", Models: []string{"demo"}, SkipModelProbe: true}
	for _, want := range []string{"ollama", "ollama-2"} {
		v, err := x.CreateAdapter(a)
		if err != nil || v.ID != want {
			t.Fatalf("want %s; got %q, %v", want, v.ID, err)
		}
	}
	ctx := context.Background()
	if err := al.Record(ctx, audit.Record{At: time.Now().Add(-8 * 24 * time.Hour), Adapter: "ollama", Status: audit.StatusOK, PromptTokens: 40}); err != nil {
		t.Fatal(err)
	}
	if err := x.DeleteAdapter("ollama"); err != nil {
		t.Fatal(err)
	}
	x.Shutdown()
	y, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer y.Shutdown()
	a.ID = "ollama"
	if _, err := y.CreateAdapter(a); err == nil {
		t.Fatal("explicit reuse of ID with retained usage")
	}
	a.ID = ""
	v, err := y.CreateAdapter(a)
	if err != nil || v.ID != "ollama-3" {
		t.Fatalf("got %q, %v", v.ID, err)
	}
	groups, err := al.Stats(ctx, audit.Filter{}, []string{audit.ByAdapter}, false)
	if err != nil || len(groups) != 1 || groups[0].Adapter != "ollama" || groups[0].TotalTokens != 40 {
		t.Fatalf("history %v: %v", groups, err)
	}
}
