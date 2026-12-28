package audit

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestLiteralAuditPaths(t *testing.T) {
	base := t.TempDir()
	for _, part := range []string{"甲 #1", "甲 #2", "%23", "#", "same?a", "same?b", "same%3Fa"} {
		if runtime.GOOS == "windows" && (part == "same?a" || part == "same?b") {
			continue
		}
		d := filepath.Join(base, part)
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(d, "audit.db")
		l, err := Open(p)
		if err != nil {
			t.Fatal(err)
		}
		if rows, err := l.List(context.Background(), Filter{}); err != nil || len(rows) != 0 {
			t.Fatal(part, err, rows)
		}
		if err := l.Record(context.Background(), Record{Status: "ok", At: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(p); err != nil || info.Size() == 0 || (runtime.GOOS != "windows" && info.Mode().Perm()&077 != 0) {
			t.Fatal(part, info, err)
		}
	}
}
