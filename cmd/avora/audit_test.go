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
	for _, tc := range []struct{ lang, header string }{
		{"zh", "连接 状态 方案 模型 网关 SaaS 请求数"},
		{"en", "CONNECTION STATUS ADAPTER MODEL GATEWAY SAAS REQUESTS"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			t.Setenv("AVORA_LANG", tc.lang)
			checkUsageLabels(t, tc.header)
		})
	}
}

func checkUsageLabels(t *testing.T, header string) {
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
			for i, want := range []string{header, "same ok scheme1 model1 https://a.example tenant1 1", "same ok scheme1 model1 https://b.example tenant1 1"} {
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
func TestAuditPurgeUsesSelectedFilters(t *testing.T) {
	dir := t.TempDir()
	l, err := audit.Open(filepath.Join(dir, "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tenant := range []string{"a", "b"} {
		if err := l.Record(context.Background(), audit.Record{Tenant: tenant, Model: "m", At: time.Now().Add(-240 * time.Hour), Status: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	l.Close()
	var buf bytes.Buffer
	prev := stdout
	stdout = &buf
	defer func() { stdout = prev }()
	run := func(opts ...string) error {
		buf.Reset()
		return auditCmd("audit", append([]string{"--data-dir", dir, "--json", "--purge-older-than", "168h"}, opts...))
	}
	if run() == nil || run("--saas", "a", "--limit", "1") == nil {
		t.Fatal("missing scope or unsupported limit")
	}
	for _, item := range []struct {
		opts []string
		n    string
	}{{[]string{"--saas", "missing"}, "0"}, {[]string{"--saas", "a", "--since", "200h"}, "0"}, {[]string{"--saas", "a", "--model", "m"}, "1"}, {[]string{"--confirm-all"}, "1"}} {
		if err := run(item.opts...); err != nil || strings.TrimSpace(buf.String()) != `{"removed":`+item.n+`}` {
			t.Fatal(item.opts, err, buf.String())
		}
	}
}
