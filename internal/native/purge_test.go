package native

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/audit"
)

func TestStrictPurgeScope(t *testing.T) {
	startKernel(t, t.TempDir())
	ctx := context.Background()
	for _, tenant := range []string{"a", "b"} {
		for _, age := range []time.Duration{1, 8} {
			if err := runtime.audit.Record(ctx, audit.Record{Tenant: tenant, Model: "m", Status: "ok", At: time.Now().Add(-age * 24 * time.Hour)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(body string, ok bool, want int) {
		t.Helper()
		raw := Call(`{"action":"audit_purge",` + body + `}`)
		var r reply
		if err := json.Unmarshal([]byte(raw), &r); err != nil || r.OK != ok {
			t.Fatal(body, raw)
		}
		rows, err := runtime.audit.List(ctx, audit.Filter{})
		if err != nil || len(rows) != want {
			t.Fatal(body, len(rows), err)
		}
	}
	for _, bad := range []string{`"days":7`, `"confirm_all":true`, `"days":0,"confirm_all":true`, `"days":-1,"confirm_all":true`, `"days":36501,"confirm_all":true`, `"days":120000,"confirm_all":true`, `"days":7,"filter":{"tenant":"a","modle":"m"}`, `"days":7,"filter":{"tenant":"a","tenant":"b"}`, `"days":7,"filter":{"tenant":"a","limit":1}`, `"days":7,"filter":{"tenant":"a"},"connection_id":"wrong"`} {
		check(bad, false, 4)
	}
	check(`"days":36500,"confirm_all":true`, true, 4)
	check(`"days":7,"filter":{"tenant":"missing"}`, true, 4)
	check(`"days":7,"filter":{"tenant":"a","model":"m"}`, true, 3)
	rows, err := runtime.audit.List(ctx, audit.Filter{Tenant: "b"})
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	check(`"days":7,"confirm_all":true`, true, 2)
}
func TestConnectorLocksBeforeMutation(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	startKernel(t, a)
	if release, e := LockConnectorFiles(b+"/identity", a+"/adapters.enc"); e == nil {
		release()
		t.Fatal("shared with running kernel")
	}
	release, e := LockConnectorFiles(b+"/identity", b+"/audit.db")
	if e != nil {
		t.Fatal(e)
	}
	release()
}
