package windowsinstall

import (
	"errors"
	"strings"
	"testing"
)

func TestTransactionSyntax(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef"
	if !validTransaction(id) {
		t.Fatal("valid transaction refused")
	}
	for _, bad := range []string{"", id[:31], id + "a", strings.ToUpper(id), "/" + id[1:], "z" + id[1:]} {
		if validTransaction(bad) {
			t.Fatal("accepted invalid transaction")
		}
	}
}

func TestApplyOutcome(t *testing.T) {
	for _, tc := range []struct {
		in    error
		state string
		want  error
	}{
		{nil, "relaunched", nil}, {ErrRestart, "pending_restart", nil}, {ErrCanceled, "cancelled", nil}, {ErrRecovered, "recovered", nil},
		{ErrRepair, "repair_required", ErrRepair}, {errors.New("private OS detail"), "repair_required", ErrRepair},
		{errBusy, "handoff_busy", errBusy}, {errLayout, "manual_required", errLayout}, {errPackage, "asset_mismatch", errPackage},
	} {
		state, err := applyOutcome(tc.in)
		if state != tc.state || err != tc.want {
			t.Fatal(tc.in, state, err)
		}
	}
}

func TestLaunchOnce(t *testing.T) {
	for stop := 0; stop <= 3; stop++ {
		var calls string
		step := func(c string) error {
			calls += c
			if len(calls) == stop {
				return errBusy
			}
			return nil
		}
		err := launchOnce(func(phase string) error {
			if phase != "launching" {
				t.Fatal(phase)
			}
			return step("J")
		}, func() error { return step("G") }, func() error { return step("S") })
		if stop == 0 && (calls != "JGS" || err != nil) || stop != 0 && (calls != "JGS"[:stop] || err != ErrRepair) {
			t.Fatal(stop, calls, err)
		}
	}
}

func TestLaunchTarget(t *testing.T) {
	for _, tt := range []struct {
		err      error
		next, ok bool
	}{
		{nil, true, true}, {ErrRecovered, false, true}, {ErrCanceled, false, true},
		{ErrRestart, false, false}, {ErrRepair, false, false}, {errBusy, false, false},
		{errors.Join(ErrCanceled, ErrRepair), false, false},
	} {
		next, ok := launchTarget(tt.err)
		if next != tt.next || ok != tt.ok {
			t.Fatal(tt)
		}
	}
}
