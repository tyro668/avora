package connector

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/tyro668/avora/internal/durable"
)

func TestUpgradeStoredEffortOnce(t *testing.T) {
	for _, typ := range []string{"grok_build", "antigravity_cli"} {
		t.Run(typ, func(t *testing.T) {
			cfg := Config{DataKey: keyB, AdapterFile: filepath.Join(t.TempDir(), "adapters.enc")}
			old, _ := durable.NewCipher(keyA)
			row := map[string]any{"id": "saved", "type": typ, "models": []string{"m"},
				"reasoning_effort": "off", "capabilities": []string{"tools", "tools"}, "extra": json.RawMessage(`9007199254740993`)}
			raw, err := old.Seal([]any{row})
			if err != nil {
				t.Fatal(err)
			}
			if err := durable.Write(cfg.AdapterFile, raw); err != nil {
				t.Fatal(err)
			}
			initial := cfg
			initial.LegacyDataKeys = []string{keyA}
			x, err := New(initial)
			if err != nil {
				t.Fatal(err)
			}
			defer x.Shutdown()
			wantType := typ
			if typ == "antigravity_cli" {
				wantType = "antigravity_acp"
			}
			if a := x.adapters["saved"]; a.Type != wantType || a.ReasoningEffort != "" || len(a.Capabilities) != 1 || x.invalid[a.ID] != "" {
				t.Fatal("legacy effort was not upgraded")
			}
			saved := mustRead(t, cfg.AdapterFile)
			current, _ := durable.NewCipher(keyB)
			var rows []map[string]json.RawMessage
			if err := current.Open(saved, &rows); err != nil || len(rows) != 1 {
				t.Fatal("reseal failed", err)
			}
			if _, ok := rows[0]["reasoning_effort"]; ok || string(rows[0]["extra"]) != "9007199254740993" {
				t.Fatal("migration lost unknown fields or retained obsolete effort")
			}
			y, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer y.Shutdown()
			if !bytes.Equal(saved, mustRead(t, cfg.AdapterFile)) {
				t.Fatal("second open rewrote migrated data")
			}
			a := y.adapters["saved"]
			if a.Type != wantType || a.ID != "saved" || len(a.Models) != 1 || a.Models[0] != "m" {
				t.Fatalf("incorrect migrated adapter: %+v", a)
			}
			a.ID = "new"
			a.Name = "other"
			a.ReasoningEffort = "off"
			if _, err := y.CreateAdapter(a); err == nil {
				t.Fatal("accepted retired effort on new scheme")
			}
			a.ID = "saved"
			if _, err := y.UpdateAdapter(a); err == nil {
				t.Fatal("accepted retired effort on edit")
			}
		})
	}
}

func TestMigrationWriteFailureDoesNotRecoverAsCorruption(t *testing.T) {
	cfg := Config{DataKey: keyB, AdapterFile: filepath.Join(t.TempDir(), "adapters.enc")}
	sealAdapters(t, cfg.AdapterFile, keyB, []AdapterConfig{{ID: "g", Type: "grok_build", Models: []string{"m"}, ReasoningEffort: "off"}})
	before := mustRead(t, cfg.AdapterFile)
	denied := errors.New("save denied")
	old := writeAdapterFile
	defer func() { writeAdapterFile = old }()
	writeAdapterFile = func(string, []byte) error { return denied }
	if _, err := New(cfg); !errors.Is(err, denied) {
		t.Fatalf("expected migration write error: %v", err)
	}
	if !bytes.Equal(before, mustRead(t, cfg.AdapterFile)) || len(backups(t, filepath.Dir(cfg.AdapterFile))) > 0 {
		t.Fatal("migration failure modified source")
	}
}

func TestMigrationCommitVerification(t *testing.T) {
	for _, readable := range []bool{true, false} {
		t.Run(map[bool]string{true: "readback", false: "restore"}[readable], func(t *testing.T) {
			cfg := Config{DataKey: keyB, LegacyDataKeys: []string{keyA}, AdapterFile: filepath.Join(t.TempDir(), "adapters.enc")}
			sealAdapters(t, cfg.AdapterFile, keyA, oneAdapter)
			before := mustRead(t, cfg.AdapterFile)
			read, write := readAdapterFile, writeAdapterFile
			t.Cleanup(func() { readAdapterFile, writeAdapterFile = read, write })
			writeAdapterFile = func(path string, data []byte) error {
				writeAdapterFile = write
				if err := write(path, data); err != nil {
					return err
				}
				return &durable.WriteError{Phase: "dirsync", Committed: true, Err: errors.New("sync failed")}
			}
			if !readable {
				readAdapterFile = func(string) ([]byte, error) { return nil, errors.New("read failed") }
			}
			x, err := New(cfg)
			if !readable {
				if err == nil || !bytes.Equal(before, mustRead(t, cfg.AdapterFile)) {
					t.Fatal("missing failure or original not restored")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer x.Shutdown()
			if x.AdapterStorageWarning() == "" || len(x.ListAdapters()) != 1 {
				t.Fatal("missing sync warning or adapter")
			}
		})
	}
}

func TestMigrationPreservesSkippedRows(t *testing.T) {
	cfg := Config{DataKey: keyB, LegacyDataKeys: []string{keyA}, AdapterFile: filepath.Join(t.TempDir(), "adapters.enc")}
	first, second := oneAdapter[0], oneAdapter[0]
	second.Models = []string{"unrelated"}
	sealAdapters(t, cfg.AdapterFile, keyA, []AdapterConfig{first, second})
	x, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Shutdown()
	if x.AdapterStorageWarning() == "" || len(x.adapters) != 1 || x.adapters[first.ID].Models[0] != first.Models[0] {
		t.Fatal("duplicate ID overwrote the original scheme")
	}
	var rows []AdapterConfig
	if err := x.cipher.Open(mustRead(t, cfg.AdapterFile), &rows); err != nil || len(rows) != 2 || rows[1].Models[0] != "unrelated" {
		t.Fatal("migration discarded skipped row", err)
	}
}
