package native

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/audit"
	"github.com/tyro668/avora/internal/connector"
	"github.com/tyro668/avora/internal/durable"
)

func isolatedProfileDirs(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	switch goruntime.GOOS {
	case "darwin", "ios":
		t.Setenv("HOME", root)
	case "windows":
		t.Setenv("APPDATA", root)
	default:
		t.Setenv("XDG_CONFIG_HOME", root)
	}
	t.Setenv("AVORA_DATA_KEY", "")
	dir, err := DefaultDataDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(filepath.Dir(dir), "localsubproxy"), dir
}

func recordHistoricalRequest(t *testing.T, dir string) {
	t.Helper()
	log, err := audit.Open(filepath.Join(dir, "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	err = log.Record(context.Background(), audit.Record{At: time.Now(), TaskID: "old-task", Status: audit.StatusOK})
	if err := errors.Join(err, log.Close()); err != nil {
		t.Fatal(err)
	}
}

// Exercise the desktop startup entry with a real, previously initialised
// destination. Only the installation's v1 backup holds the original key.
func TestDefaultStartupImportsHistoricalProfileWithoutKey(t *testing.T) {
	old, dir := isolatedProfileDirs(t)
	startKernel(t, "") // a previous Avora version created these empty files
	must(t, map[string]any{"action": "stop"})
	oldKey, currentKey := strings.Repeat("a1", 32), strings.Repeat("b2", 32)
	v1 := localIdentity{DataKey: currentKey, DeviceID: "dev_old"}
	identity := filepath.Join(old, "identity.json")
	if err := durable.WriteJSON(identity, v1); err != nil {
		t.Fatal(err)
	}
	if err := durable.WriteJSON(identity+".v1.bak", localIdentity{JournalKey: oldKey}); err != nil {
		t.Fatal(err)
	}
	device := fakeIdentity("http://127.0.0.1:1", "acme", v1.DeviceID)
	if err := saveDevice(old, localIdentity{DataKey: oldKey}, device); err != nil {
		t.Fatal(err)
	}
	scheme := connector.AdapterConfig{ID: "saved", Type: "openai_compatible", Models: []string{"m"},
		BaseURL: "http://127.0.0.1:1/v1", APIKey: "test-only-provider-key"}
	historicalCipher, _ := durable.NewCipher(oldKey)
	sealed, err := historicalCipher.Seal([]connector.AdapterConfig{scheme})
	if err != nil {
		t.Fatal(err)
	}
	if err := durable.Write(filepath.Join(old, "adapters.enc"), sealed); err != nil {
		t.Fatal(err)
	}
	recordHistoricalRequest(t, old)

	startKernel(t, "")
	check := func() {
		t.Helper()
		status := must(t, map[string]any{"action": "status"})
		if status["adapter_recovery"] != nil || len(conns(t)) != 1 || status["tenant"] != "acme" {
			t.Fatalf("historical connection missing or broken: %v", status)
		}
		schemes := must(t, map[string]any{"action": "list_adapters"})["adapters"].([]any)
		if len(schemes) != 1 || schemes[0].(map[string]any)["has_api_key"] != true {
			t.Fatal("saved model scheme or its API key is missing")
		}
		rows := must(t, map[string]any{"action": "audit_list"})["records"].([]any)
		if len(rows) != 1 || rows[0].(map[string]any)["task_id"] != "old-task" {
			t.Fatal("historical audit request is missing")
		}
	}
	check()
	want := onDisk(t, dir)
	if want.DataKey != currentKey || len(want.Bindings) != 1 {
		t.Fatal("installation key or binding was replaced")
	}
	must(t, map[string]any{"action": "stop"})
	if err := os.Remove(filepath.Join(dir, "identity.json.v1.bak")); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "adapters.enc"))
	var saved []connector.AdapterConfig
	currentCipher, _ := durable.NewCipher(currentKey)
	if err != nil || currentCipher.Open(raw, &saved) != nil || len(saved) != 1 || saved[0].APIKey != scheme.APIKey {
		t.Fatal("model scheme was not resealed with its original API key")
	}
	got, err := loadBinding(dir, localIdentity{DataKey: currentKey}, want.Bindings[0])
	if err != nil || got.PrivateKey != device.PrivateKey || got.E2EEKey != device.E2EEKey {
		t.Fatal("device keys were not resealed under the current key")
	}
	startKernel(t, dir) // avora serve passes the default directory explicitly
	check()
	backups, _ := filepath.Glob(old + ".backup-*")
	if len(backups) != 1 {
		t.Fatalf("historical backups: %v", backups)
	}
	original, err := os.ReadFile(filepath.Join(backups[0], "adapters.enc"))
	if err != nil || !bytes.Equal(original, sealed) {
		t.Fatal("original encrypted schemes were not preserved")
	}
}

func TestMigrationWaitsForLegacyKernelAndPreservesOtherProfiles(t *testing.T) {
	old, dir := isolatedProfileDirs(t)
	if err := durable.WriteJSON(filepath.Join(old, "identity.json"), localIdentity{JournalKey: upstreamKey}); err != nil {
		t.Fatal(err)
	}
	lock, err := lockDir(old)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.release()
	if err := MigrateDefaultDataDir(t.TempDir()); err != nil {
		t.Fatalf("isolated profile accessed historical data: %v", err)
	}
	if err := MigrateDefaultDataDir(dir); !errors.Is(err, ErrDataDirInUse) {
		t.Fatalf("expected a running historical kernel to block migration, got %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published an incomplete profile: %v", err)
	}
	lock.release()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	recordHistoricalRequest(t, dir) // even a single existing audit row must survive
	if err := MigrateDefaultDataDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(old, "identity.json")); err != nil {
		t.Fatalf("moved the source over an occupied profile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "identity.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("overwrote an occupied profile")
	}
}
