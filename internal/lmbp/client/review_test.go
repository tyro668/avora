package client

import (
	"context"
	"github.com/tyro668/avora/internal/lmbp"
	"strings"
	"testing"
)

func TestDropOrphanedStream(t *testing.T) {
	for _, finished := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		t1 := &ctask{id: "orphan", started: true, finished: finished, cancel: cancel}
		c := &Client{tasks: map[string]*ctask{"orphan": t1}, out: lmbp.NewOutbox(), in: lmbp.NewInbound(nil)}
		c.cancelTask(t1.id, "unknown_task")
		if len(c.tasks) != 0 || ctx.Err() == nil {
			t.Fatal("orphan retained")
		}
		cancel()
	}
}
func TestBoundedDocument(t *testing.T) {
	for _, s := range []string{`{} {}`, `{"k":1,"k":1}`, `{}` + strings.Repeat(" ", 256<<10)} {
		var d Discovery
		if err := readDocument(strings.NewReader(s), &d); err == nil {
			t.Fatal("invalid discovery")
		}
	}
}
