package native

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const (
	txA = "123456789abcdef0123456789abcdef0"
	txB = "023456789abcdef0123456789abcdef0"
)

func updateRequest(action, id string) string {
	return `{"action":"` + action + `","transaction":"` + id + `"}`
}

func bootUpdate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	updateReply(t, true, Start(`{"data_dir":`+jsonString(dir)+`}`))
	t.Cleanup(func() {
		Call(updateRequest("cancel_update", txA))
		Call(updateRequest("cancel_update", txB))
		Call(`{"action":"stop"}`)
	})
	return dir
}

func expectUpdate(t *testing.T, action, id string, ready bool) {
	t.Helper()
	r := updateReply(t, true, Call(updateRequest(action, id)))
	d, ok := r["data"].(map[string]any)
	if !ok || len(d) != 3 || d["ready"] != ready || d["active"] != float64(0) || d["pendingResults"] != float64(0) {
		t.Fatalf("%s: unexpected aggregate %v", action, d)
	}
}

func TestUpdateTransactionScopeAndStop(t *testing.T) {
	dir := bootUpdate(t)
	for _, id := range []string{"", txA[1:], strings.ToUpper(txA), txA + "0", strings.Repeat("g", 32)} {
		updateReply(t, false, Call(updateRequest("prepare_update", id)))
	}
	updateReply(t, false, Call(`{"action":"prepare_update","transaction":"`+txA+`","transaction":"`+txB+`"}`))
	updateReply(t, false, Call(`{"action":"prepare_update","transaction":"`+txA+`","extra":null}`))
	updateReply(t, false, Call(updateRequest("commit_update_stop", txA)))
	expectUpdate(t, "prepare_update", txA, true)
	expectUpdate(t, "prepare_update", txA, true)
	for _, action := range []string{"prepare_update", "update_readiness", "commit_update_stop", "cancel_update"} {
		updateReply(t, false, Call(updateRequest(action, txB)))
	}
	for _, action := range []string{"stop", "connection_revoke", "audit_purge", "pair_prepare", "update_adapter", "codex_login_start"} {
		if r := updateReply(t, false, Call(`{"action":"`+action+`"}`)); r["error"] != "update_busy" {
			t.Fatalf("not fenced %s: %v", action, r)
		}
	}
	updateReply(t, true, Call(`{"action":"status"}`))
	expectUpdate(t, "cancel_update", txA, false)
	expectUpdate(t, "cancel_update", txA, false)
	updateReply(t, false, Call(updateRequest("prepare_update", txA)))
	expectUpdate(t, "prepare_update", txB, true)
	updateReply(t, false, Call(updateRequest("commit_update_stop", txA)))
	expectUpdate(t, "update_readiness", txB, true)
	log := runtime.audit
	expectUpdate(t, "commit_update_stop", txB, true)
	expectUpdate(t, "commit_update_stop", txB, true)
	updateReply(t, false, Call(updateRequest("cancel_update", txB)))
	updateReply(t, false, Call(`{"action":"status"}`))
	if runtime.audit != nil || runtime.core != nil || runtime.lock != nil || log == nil {
		t.Fatal("incomplete stop")
	}
	lock, err := lockDir(dir)
	if err != nil {
		t.Fatalf("directory still locked: %v", err)
	}
	lock.release()
}

func TestUpdateBlocksWriterAndPairing(t *testing.T) {
	bootUpdate(t)
	leave, ok := enterCall("update_adapter")
	if !ok {
		t.Fatal("writer blocked")
	}
	out := Call(updateRequest("prepare_update", txA))
	leave()
	updateReply(t, false, out)
	runtime.Lock()
	prior := runtime.pairs
	runtime.pairs = map[string]*pairSession{"pair": {state: "pending"}}
	runtime.Unlock()
	out = Call(updateRequest("prepare_update", txA))
	runtime.Lock()
	runtime.pairs = prior
	runtime.Unlock()
	updateReply(t, false, out)
	expectUpdate(t, "prepare_update", txA, true)
}

func TestUpdateWaitsForReadersAndRechecksLease(t *testing.T) {
	bootUpdate(t)
	expectUpdate(t, "prepare_update", txA, true)
	leave, _ := enterCall("live_tasks")
	done := make(chan string, 1)
	go func() { done <- Call(updateRequest("commit_update_stop", txA)) }()
	select {
	case r := <-done:
		leave()
		t.Fatalf("commit crossed reader: %s", r)
	case <-time.After(30 * time.Millisecond):
	}
	r := Call(updateRequest("cancel_update", txA))
	leave()
	updateReply(t, true, r)
	updateReply(t, false, <-done)
	updateReply(t, true, Call(`{"action":"status"}`))
}

func TestUpdateExpiryReopensService(t *testing.T) {
	bootUpdate(t)
	expectUpdate(t, "prepare_update", txA, true)
	runtime.Lock()
	old := runtime.update
	runtime.Unlock()
	// Drive the same watchdog with an expired deadline, not a ten-minute sleep.
	watchLeaseUntil(old, nil, time.Now().Add(-time.Second))
	if r := updateReply(t, false, Call(updateRequest("commit_update_stop", txA))); r["error"] != "update_expired" {
		t.Fatal(r)
	}
	expectUpdate(t, "prepare_update", txB, true)
	watchLeaseUntil(old, nil, time.Now())
	expectUpdate(t, "update_readiness", txB, true)
}

func updateReply(t *testing.T, want bool, raw string) map[string]any {
	t.Helper()
	var r map[string]any
	if json.Unmarshal([]byte(raw), &r) != nil || r["ok"] != want {
		t.Fatalf("unexpected result: %s", raw)
	}
	return r
}

// Even a failure in the final unlock/close must not count as permission to
// switch. Repeating commit cannot convert an incomplete stop into success.
func TestUpdateStopFailureIsSticky(t *testing.T) {
	bootUpdate(t)
	expectUpdate(t, "prepare_update", txA, true)
	if err := runtime.lock.f.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r := updateReply(t, false, Call(updateRequest("commit_update_stop", txA)))
		if r["error"] != "update_stop_failed" {
			t.Fatal(r)
		}
	}
}
