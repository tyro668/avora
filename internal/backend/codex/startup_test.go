//go:build !windows

package codex

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInitializedWriteFailure(t *testing.T) {
	p := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(p, []byte(`#!/bin/sh
read request
exec 0<&-
echo '{"jsonrpc":"2.0","id":1,"result":{}}'
/bin/sleep 2
`), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	s, fn, err := startCodex(ctx, p)
	if fn != nil {
		fn()
	}
	if s != nil || fn != nil || err == nil {
		t.Fatal("failed initialization must return only an error")
	}
}
