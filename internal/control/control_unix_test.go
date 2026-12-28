//go:build !windows

package control

import (
	"os"
	"path/filepath"
	"testing"
)

// short paths: unix socket paths are limited to ~104 bytes on macOS
func shortDir(t *testing.T) string {
	d, err := os.MkdirTemp("", "avorac")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

func TestSocketIsOwnerOnly(t *testing.T) {
	dir := shortDir(t)
	startServer(t, dir, func(string) string { return `{"ok":true}` })
	st, err := os.Stat(Address(dir))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0o600 {
		t.Fatalf("control socket mode %v, want socket 0600", st.Mode())
	}
}

func TestStaleSocketReplaced(t *testing.T) {
	for _, mode := range []os.FileMode{0700, 0755} {
		dir := shortDir(t)
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		l, err := Listen(dir)
		if err != nil {
			t.Fatal(err)
		}
		// simulate a crash: the file stays, nobody listens
		if ul, ok := l.(interface{ SetUnlinkOnClose(bool) }); ok {
			ul.SetUnlinkOnClose(false)
		}
		_ = l.Close()
		if _, err := os.Stat(Address(dir)); err != nil {
			t.Fatalf("stale socket file not left behind: %v", err)
		}
		l2, err := Listen(dir)
		if err != nil {
			t.Fatalf("stale socket must be replaced: %v", err)
		}
		_ = l2.Close()
	}
}

func TestRefuseUnsafeSocketLocation(t *testing.T) {
	dir := shortDir(t)
	if e := os.Chmod(dir, 0775); e != nil {
		t.Fatal(e)
	}
	if l, e := Listen(dir); e == nil {
		l.Close()
		t.Fatal("unprotected directory")
	}
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(Address(dir), []byte("regular"), 0600); e != nil {
		t.Fatal(e)
	}
	if l, e := Listen(dir); e == nil {
		l.Close()
		t.Fatal("removed regular file")
	}
}

func TestLegacyProfileAndAlias(t *testing.T) {
	for _, mode := range []os.FileMode{0700, 0755} {
		dir := shortDir(t)
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		alias := filepath.Join(shortDir(t), "alias")
		if err := os.Symlink(dir, alias); err != nil {
			t.Fatal(err)
		}
		target, err := PrepareDir(alias)
		if err != nil {
			t.Fatal(err)
		}
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || target != real {
			t.Fatalf("resolved %q, expected %q: %v", target, real, err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("modified profile before migration: %v, %v", entries, err)
		}
		startServer(t, target, func(string) string { return `{"ok":true}` })
		if second, err := Listen(target); err == nil {
			second.Close()
			t.Fatal("replaced a live socket")
		}
		for _, path := range []string{dir, alias} {
			client, err := Connect(path)
			if err != nil {
				t.Fatal(err)
			}
			reply, err := client.Do(map[string]any{"action": "status"})
			client.Close()
			if ok, _ := decode(t, reply); err != nil || !ok {
				t.Fatalf("status %q: %v", reply, err)
			}
		}
		path := Address(target)
		if mode == 0755 {
			if _, err := os.Lstat(filepath.Join(dir, SocketName)); !os.IsNotExist(err) {
				t.Fatal("socket exposed in traversable directory")
			}
		}
		for file, want := range map[string]os.FileMode{dir: mode, filepath.Dir(path): 0700, path: 0600} {
			st, err := os.Stat(file)
			if err != nil || st.Mode().Perm() != want {
				t.Fatalf("%s: want %o, got %v (%v)", file, want, st, err)
			}
		}
		if _, err := PrepareDir(dir); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUnsafeLegacyProfile(t *testing.T) {
	for _, kind := range []string{"subdir-link", "public-subdir", "readable-file", "socket-link", "socket-file"} {
		t.Run(kind, func(t *testing.T) {
			dir := shortDir(t)
			if err := os.Chmod(dir, 0755); err != nil {
				t.Fatal(err)
			}
			sub := filepath.Join(dir, socketSubdir)
			var err error
			switch kind {
			case "subdir-link":
				err = os.Symlink(shortDir(t), sub)
			case "public-subdir":
				if err = os.Mkdir(sub, 0700); err == nil {
					err = os.Chmod(sub, 0755)
				}
			case "readable-file":
				p := filepath.Join(dir, "audit.db")
				if err = os.WriteFile(p, nil, 0600); err == nil {
					err = os.Chmod(p, 0644)
				}
			case "socket-file":
				if err = os.Mkdir(sub, 0700); err == nil {
					err = os.WriteFile(Address(dir), []byte("config"), 0600)
				}
			case "socket-link":
				if err = os.Mkdir(sub, 0700); err == nil {
					err = os.Symlink(shortDir(t), Address(dir))
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := PrepareDir(dir); err == nil {
				t.Fatal("unsafe profile accepted")
			}
			if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0755 {
				t.Fatal("profile permissions changed")
			}
		})
	}
}
