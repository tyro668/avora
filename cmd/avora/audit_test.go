package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/audit"
)

func TestAuditDirectoryAndUsageLabels(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "audit.db")
	l, err := audit.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, gw := range []string{"https://a.example", "https://b.example"} {
		if err := l.Record(context.Background(), audit.Record{At: time.Now(), Gateway: gw, Tenant: "tenant1", ConnectionID: "same", Adapter: "scheme1", Model: "model1", Status: audit.StatusOK, PromptTokens: 12}); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	prev := stdout
	stdout = &buf
	defer func() { stdout = prev }()
	for _, name := range []string{"usage", "audit"} {
		args := []string{"--data-dir", dir}
		if name == "usage" {
			args = append(args, "--group", "connection,status,adapter,status,model")
		}
		buf.Reset()
		if err := auditCmd(name, args); err != nil {
			t.Fatal(err)
		}
		text := buf.String()
		if !strings.Contains(text, "model1") {
			t.Fatalf("%s missing selected data: %q", name, text)
		}
		if name == "usage" {
			rows := strings.Split(strings.TrimSpace(text), "\n")
			if len(rows) != 3 {
				t.Fatalf("expected one row per gateway: %s", text)
			}
			for i, want := range []string{"CONNECTION STATUS ADAPTER MODEL GATEWAY SAAS REQUESTS", "same ok scheme1 model1 https://a.example tenant1 1", "same ok scheme1 model1 https://b.example tenant1 1"} {
				if !strings.HasPrefix(strings.Join(strings.Fields(rows[i]), " "), want) {
					t.Errorf("%q missing %q", rows[i], want)
				}
			}
		}
		if err := auditCmd(name, append(args, "--audit-db", db)); err == nil {
			t.Error("ambiguous paths accepted")
		}
		buf.Reset()
		args[0], args[1] = "--audit-db", db
		if err := auditCmd(name, args); err != nil || buf.String() != text {
			t.Errorf("%s: --audit-db differs: %v", name, err)
		}
	}
}
