//go:build darwin || linux

package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRejectArchive(t *testing.T) {
	for _, name := range []string{"pkg/../escaped", "/tmp/avora", "pkg/avora", "pkg/extra", "avora"} {
		dir := t.TempDir()
		path := filepath.Join(dir, "bad.tar.gz")
		f, e := os.Create(path)
		must(t, e)
		gz := gzip.NewWriter(f)
		tw := tar.NewWriter(gz)
		for _, n := range []string{"pkg/avora", "pkg/avora-updater", "pkg/headless.md", name} {
			must(t, tw.WriteHeader(&tar.Header{Name: n, Size: 1, Typeflag: tar.TypeReg}))
			_, e = tw.Write([]byte{0})
			must(t, e)
		}
		must(t, tw.Close())
		must(t, gz.Close())
		must(t, f.Close())
		stage := filepath.Join(dir, "stage")
		must(t, os.Mkdir(stage, 0700))
		if extract(path, stage, "pkg") == nil {
			t.Fatal(name)
		}
		if _, e = os.Lstat(filepath.Join(dir, "escaped")); !os.IsNotExist(e) {
			t.Fatal("archive escaped")
		}
	}
}
func TestPointerAndExclusion(t *testing.T) {
	root := t.TempDir()
	must(t, point(root, "versions/2.9.0"))
	must(t, point(root, "versions/2.10.0"))
	if point(root, "versions/../../outside") == nil {
		t.Fatal("unsafe target")
	}
	if read, e := os.Readlink(filepath.Join(root, "current")); e != nil || read != "versions/2.10.0" {
		t.Fatal(read, e)
	}
	name := filepath.Join(root, "lock")
	unlock, e := lock(name)
	must(t, e)
	defer unlock()
	if _, e = lock(name); e == nil {
		t.Fatal("double update")
	}
}

// scripts/test-user-update.sh supplies a real new CLI/helper pair and runs
// this test executable in a temporary managed installation. No network,
// substitute trust roots or production bypasses.
func TestManagedTransition(t *testing.T) {
	pkg := os.Getenv("AVORA_TEST_NEW_ARCHIVE")
	if pkg == "" {
		t.Skip("requires scripts/test-user-update.sh")
	}
	version = "2.9.0"
	product = "cli"
	root, entry := paths()
	if !managed(root, entry) {
		t.Fatal("not managed")
	}
	b, e := os.ReadFile(pkg)
	must(t, e)

	route := example()
	route.Platform = runtime.GOOS + "-" + runtime.GOARCH
	route.Target = strings.Replace(route.Target, "linux-arm64", route.Platform, 1)
	_, publish, fetch := ephemeralChannel(t, local("user-cli"), route.Target)
	expiry := time.Now().Add(time.Hour)
	publish(1, []rule{route}, b, expiry)
	c, e := fetch()
	must(t, e)
	dir, e := privateDir()
	must(t, e)
	ctx := context.Background()
	apply := func(check func() error) string { return applyCLI(ctx, c, pkg, dir, options{}, check) }
	if c == nil || !verified(pkg, c) {
		t.Fatal("signed archive missing")
	}
	check := func() error {
		current, e := fetch()
		if e != nil {
			return e
		}
		if current == nil || current.ID != c.ID {
			return revoked
		}
		return nil
	}
	publish(2, []rule{}, b, expiry)
	if state := apply(check); state != "revoked" {
		t.Fatal(state)
	}
	if !managed(root, entry) {
		t.Fatal("changed after withdrawal")
	}
	publish(3, []rule{route}, b, expiry)
	unlock, e := lock(filepath.Join(root, "runtime.lock"))
	must(t, e)
	state := apply(check)
	unlock()
	if state != "confirmation_required" && state != "busy" && state != "managed_elsewhere" {
		t.Fatal(state)
	}
	if !managed(root, entry) {
		t.Fatal("changed while locked")
	}
	// Fault between probes. The new executable must not be reported as
	// installed if it cannot start at the destination.
	state = apply(func() error {
		if e := check(); e != nil {
			return e
		}
		matches, e := filepath.Glob(filepath.Join(root, "versions", ".stage-*", "avora"))
		must(t, e)
		if len(matches) != 1 {
			t.Fatal(matches)
		}
		return os.Chmod(matches[0], 0600)
	})
	if state != "recovered" || !managed(root, entry) || status(dir).Last != "recovered" {
		t.Fatal(state)
	}
	t.Log("activation self-test failed: old entry restored")
	if state = apply(check); state != "updated" {
		t.Fatal(state)
	}
	out, e := exec.Command(entry, "--update-self-test").Output()
	must(t, e)
	t.Log(string(out))
	if !health(filepath.Join(root, "current"), c.Version) {
		t.Fatal("wrong build")
	}
}

// During the transaction tests this test runner occupies the helper slot.
// Probe the real original helper for rollback health, not the Go test runner.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "identity" {
		exe, err := os.Executable()
		if err != nil {
			os.Exit(1)
		}
		original := exec.Command(filepath.Join(filepath.Dir(exe), "previous"), "identity")
		original.Stdout = os.Stdout
		if original.Run() != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestReceiptGuardsActivation(t *testing.T) {
	d := t.TempDir()
	if pendingReceipt(d) {
		t.Fatal("unexpected transaction")
	}
	for _, s := range []string{"repair_required", "", "unknown", "updated", "recovered"} {
		must(t, record(d, receipt{State: s}))
		if pendingReceipt(d) != (s != "updated" && s != "recovered") {
			t.Fatal(s)
		}
	}
	must(t, os.WriteFile(filepath.Join(d, "receipt.json"), []byte("{"), 0600))
	if !pendingReceipt(d) {
		t.Fatal("corrupt receipt")
	}
}
