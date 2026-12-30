package connector

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/tyro668/avora/internal/audit"
	"github.com/tyro668/avora/internal/lmbp"
)

func TestUpdateIncludesAuditAndBlocksNewRequests(t *testing.T) {
	a := testLink("a", "https://gw.a", "a", &Policy{Allow: []string{"*"}})
	b := testLink("b", "https://gw.b", "b", &Policy{Allow: []string{"*"}})
	x, al, _ := newPool(t, 4, a, b)
	defer x.Shutdown()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	auditHook = func() { close(entered); <-release }
	defer func() { resume(); <-done; auditHook = nil }()
	ctx := context.Background()
	go func() {
		defer close(done)
		x.ExecuteOn(ctx, "a", task("old", "lm/m1"), func(lmbp.TaskDelta) error { return nil })
	}()
	<-entered
	if _, err := x.BeginUpdate(); err != nil {
		t.Fatal(err)
	}
	if s, err := x.CheckUpdate(true); err != nil || s.Ready || s.Active != 1 {
		t.Fatalf("pending audit: %+v %v", s, err)
	}
	for _, id := range []string{"a", "b", ""} {
		var fail *lmbp.ErrorBody
		if id != "" {
			_, fail = x.ExecuteOn(ctx, id, task("new", "lm/m1"), nil)
		} else {
			_, fail = x.Execute(ctx, task("new", "lm/m1"), nil)
		}
		if fail == nil || fail.Code != lmbp.ErrDeviceBusy || !fail.Retryable {
			t.Fatalf("admission %s: %+v", id, fail)
		}
	}
	if !errors.Is(x.SetPaused("b", true), errUpdating) || !errors.Is(x.DeleteAdapter("lm"), errUpdating) {
		t.Fatal("configuration changed during drain")
	}
	resume()
	<-done
	if s, err := x.CheckUpdate(true); err != nil || !s.Ready {
		t.Fatalf("seal: %+v %v", s, err)
	}
	recs, err := al.List(ctx, audit.Filter{})
	if err != nil || len(recs) != 1 || recs[0].TaskID != "old" {
		t.Fatalf("audit rows: %d %v", len(recs), err)
	}
}

func TestUpdateMutationAndCancellation(t *testing.T) {
	x, err := New(Config{DataKey: keyA, AdapterFile: filepath.Join(t.TempDir(), "adapters.enc"), Adapters: []AdapterConfig{{ID: "lm", Type: "openai_compatible", APIKey: "test", BaseURL: "http://127.0.0.1:1", Models: []string{"m"}, SkipModelProbe: true}}})
	if err != nil {
		t.Fatal(err)
	}
	defer x.Shutdown()
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	mutHook = func() { close(entered); <-release }
	defer func() { mutHook = nil }()
	go func() { _, err := x.PatchAdapter("lm", []byte(`{"name":"updated"}`)); done <- err }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("mutation exited early: %v", err)
	}
	_, err = x.BeginUpdate()
	s, checkErr := x.CheckUpdate(true)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err != nil || checkErr != nil || s.Ready {
		t.Fatalf("commit crossed writer: %+v %v %v", s, err, checkErr)
	}
	x.CancelUpdate()
	if err := x.DeleteAdapter("lm"); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateFailsOnLostAudit(t *testing.T) {
	x, al, _ := newPool(t, 1)
	defer x.Shutdown()
	if err := al.Close(); err != nil {
		t.Fatal(err)
	}
	x.Execute(context.Background(), task("old", "missing"), nil)
	if _, err := x.BeginUpdate(); err != nil {
		t.Fatal(err)
	}
	if s, err := x.CheckUpdate(true); err == nil || s.Ready {
		t.Fatalf("lost audit: %+v %v", s, err)
	}
}
