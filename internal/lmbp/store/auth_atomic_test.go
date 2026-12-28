package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestAtomicDeviceDecision(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "gateway.db")
	sq, e := OpenSQLite(path, nil)
	if e != nil {
		t.Fatal(e)
	}
	for _, st := range []Store{NewMemory(), sq} {
		a := DeviceAuth{DeviceCodeHash: "auth", UserCode: "pair", TenantID: "t", PublicKey: []byte{}, Status: "pending", ExpiresAt: time.Now().Add(time.Hour)}
		if e := st.CreateDeviceAuth(ctx, a); e != nil {
			t.Fatal(e)
		}
		old := a
		a.Status = "approved"
		a.DeviceID = "dev"
		d := Device{ID: a.DeviceID, PublicKey: []byte{}, Status: "active"}
		if e := st.(AtomicApprover).ApproveDevice(ctx, a, d); e != nil {
			t.Fatal(e)
		}
		if e := st.UpdateDeviceAuth(ctx, old); e == nil {
			t.Fatal("approval overwritten")
		}
		a.Status = "consumed"
		errs := make(chan error, 16)
		for range 16 {
			go func() { errs <- st.UpdateDeviceAuth(ctx, a) }()
		}
		n := 0
		for range 16 {
			if <-errs == nil {
				n++
			}
		}
		if n != 1 {
			t.Fatal("consumed", n)
		}
		a = old
		a.DeviceCodeHash = "exp"
		a.UserCode = "second"
		if e := st.CreateDeviceAuth(ctx, a); e != nil {
			t.Fatal(e)
		}
		a.Status = "expired"
		a.ExpiresAt = time.Now().Add(-time.Second)
		if e := st.UpdateDeviceAuth(ctx, a); e != nil {
			t.Fatal(e)
		}
		a.Status = "approved"
		if e := st.UpdateDeviceAuth(ctx, a); e == nil {
			t.Fatal("expired revived")
		}
	}
	if e := sq.Close(); e != nil {
		t.Fatal(e)
	}
	sq, e = OpenSQLite(path, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer sq.Close()
	a, e := sq.DeviceAuthByCodeHash(ctx, "exp")
	if e != nil || a.Status != "expired" || !a.ExpiresAt.Before(time.Now()) {
		t.Fatal("lost expiry", e)
	}
}
