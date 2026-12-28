package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGatewayLiteralSQLiteFiles(t *testing.T) {
	ctx := context.Background()
	names := []string{"tenant#a.db", "tenant#b.db", "data%61.db", "dataa.db", "模型 100% +.db"}
	if runtime.GOOS != "windows" {
		names = append(names, "tenant?a.db", "tenant?b.db")
	}
	dir := t.TempDir()
	for _, name := range names {
		p := filepath.Join(dir, name)
		s, err := OpenSQLite(p, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.GetTenant(ctx, "same"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s is not independent: %v", name, err)
		}
		if err = s.PutTenant(ctx, Tenant{ID: "same", Name: name, APIKeyHash: "fixture"}); err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]string{"journal_mode": "wal", "busy_timeout": "5000", "foreign_keys": "1"} {
			var got string
			if err := s.db.QueryRow("PRAGMA " + key).Scan(&got); err != nil || got != want {
				t.Fatalf("%s=%q: %v", key, got, err)
			}
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err = os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range names {
		s, err := OpenSQLite(filepath.Join(dir, name), nil)
		if err != nil {
			t.Fatal(err)
		}
		tenant, err := s.GetTenant(ctx, "same")
		s.Close()
		if err != nil || tenant.Name != name {
			t.Fatalf("%s: read %q: %v", name, tenant.Name, err)
		}
	}
}

func TestGatewaySQLiteUpgradeDoesNotSplitOrAdopt(t *testing.T) {
	for _, name := range []string{"legacy#ignored.db", "leg%61cy", "legacy%00.db"} {
		dir := t.TempDir()
		legacy := filepath.Join(dir, "legacy")
		if err := os.WriteFile(legacy, []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if s, err := OpenSQLite(path, nil); err == nil {
			s.Close()
			t.Fatal("silent database split")
		} else if !strings.Contains(err.Error(), "legacy") {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("created %s", path)
		}
		if b, err := os.ReadFile(legacy); err != nil || string(b) != "old" {
			t.Fatal("changed the legacy file")
		}
	}
	for _, path := range []string{"", filepath.Join(t.TempDir(), "x\x00.db")} {
		if s, err := OpenSQLite(path, nil); err == nil {
			s.Close()
			t.Fatal("invalid path accepted")
		}
	}
}
