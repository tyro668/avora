//go:build darwin || linux

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/tools/updater/macarchive"
)

func macRelease(t *testing.T) (identity, rule, []byte, string) {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	h := &zip.FileHeader{Name: "Avora.app/Contents/MacOS/Avora"}
	h.SetMode(0755)
	f, err := w.CreateHeader(h)
	must(t, err)
	_, err = f.Write([]byte("2.10.0"))
	must(t, err)
	must(t, w.Close())
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	r := example()
	r.Product, r.Distribution, r.InstallMode, r.Platform = "desktop", "adhoc", "adhoc", "macos-arm64"
	r.Build = "56"
	r.Target = r.Tag + "/Avora-" + r.Version + "-macos-arm64.zip"
	r.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, b.Bytes()))
	return identity{"2.9.0", r.Product, r.Platform, r.Distribution, "55"}, r, b.Bytes(), base64.StdEncoding.EncodeToString(pub)
}

func TestMacSignedZip(t *testing.T) {
	i, r, pkg, key := macRelease(t)
	_, publish, fetch := ephemeralChannel(t, i, r.Target)
	exp := time.Now().Add(time.Hour)
	publish(1, []rule{r}, pkg, exp)
	c, err := fetch()
	must(t, err)
	if c == nil || c.Feed != "" {
		t.Fatal("ad-hoc route must not use an appcast")
	}
	path := filepath.Join(t.TempDir(), "update.zip")
	must(t, os.WriteFile(path, pkg, 0600))
	archive, err := openMacZip(path)
	must(t, err)
	data := authenticatedZip(archive, c, key)
	must(t, archive.Close())
	if !bytes.Equal(data, pkg) {
		t.Fatal("signed archive denied")
	}
	_, _, _, otherKey := macRelease(t)
	for _, bad := range []string{"", key + "\n", otherKey, base64.StdEncoding.EncodeToString(make([]byte, 32))} {
		if signedArchive(path, c, bad) {
			t.Fatal("invalid signer accepted")
		}
	}
	link := path + ".link"
	must(t, os.Symlink(path, link))
	if signedArchive(link, c, key) {
		t.Fatal("followed cache alias")
	}
	invalid := *c
	invalid.Signature += "\n"
	if signedArchive(path, &invalid, key) {
		t.Fatal("malformed signature accepted")
	}
	pkg[0] ^= 1
	must(t, os.WriteFile(path, pkg, 0600))
	if signedArchive(path, c, key) {
		t.Fatal("tampered archive accepted")
	}
	sum := sha256.Sum256(pkg)
	invalid = *c
	invalid.SHA256 = hex.EncodeToString(sum[:])
	if signedArchive(path, &invalid, key) {
		t.Fatal("digest alone authorized the archive")
	}
	// The extractor must see the verified bytes even if the cache changes.
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	must(t, macarchive.Extract(data, dir))
	b, err := os.ReadFile(filepath.Join(dir, "Avora.app/Contents/MacOS/Avora"))
	must(t, err)
	if string(b) != r.Version {
		t.Fatal("staged wrong executable")
	}
	publish(2, []rule{}, pkg, exp)
	if fresh, err := fetch(); fresh != nil || err != nil {
		t.Fatal("withdrawal ignored", err)
	}
}

func TestMacModes(t *testing.T) {
	i, r, pkg, _ := macRelease(t)
	s, j := r, i
	s.Distribution, s.InstallMode, j.distribution = "sparkle", "sparkle", "sparkle"
	if !r.allowed(i) || !s.allowed(j) || r.allowed(j) || s.allowed(i) {
		t.Fatal("invalid distribution binding")
	}
	sum := sha256.Sum256(pkg)
	ad, err := bind(r, int64(len(pkg)), sum[:])
	must(t, err)
	formal, err := bind(s, int64(len(pkg)), sum[:])
	must(t, err)
	if ad.ID == formal.ID || ad.Feed != "" || formal.Feed == "" {
		t.Fatal("mixed installers")
	}
	for _, bad := range []string{"0", "55", "054", "056", "4294967296"} {
		r.Build = bad
		if r.allowed(i) {
			t.Fatal("accepted build", bad)
		}
	}
	r.Build = "56"
	r.InstallMode = "sparkle"
	if r.allowed(i) {
		t.Fatal("installer fallback")
	}
	r.InstallMode = "adhoc"
	otherArch := i
	otherArch.platform = "macos-x64"
	if r.allowed(otherArch) {
		t.Fatal("cross-architecture macOS update accepted")
	}
	r.Platform = "macos-x64"
	r.Target = r.Tag + "/Avora-" + r.Version + "-macos-x64.zip"
	if !r.allowed(otherArch) {
		t.Fatal("valid macos-x64 upgrade denied")
	}
}

func TestMacSwitch(t *testing.T) {
	old, newer := macVersion{"2.9.0", "55"}, macVersion{"2.10.0", "56"}
	for _, test := range []struct {
		name, expected string
		swaps          int
		launches       string
	}{
		{"upgrade", "installed", 1, "56"}, {"revoked", "recovered", 0, "55"},
		{"bad-bundle", "recovered", 0, "55"}, {"source-changed", string(manual), 0, ""},
		{"swap-error", "recovered", 1, "55"}, {"post-swap-error", "recovered", 2, "55"},
		{"gatekeeper-denied", "recovered", 2, "5655"}, {"failed-kernel", "recovered", 2, "5655"},
		{"possibly-running", string(manual), 1, "56"}, {"restore-failed", string(manual), 2, "56"},
		{"backup-missing", string(manual), 1, ""}, {"old-blocked", string(manual), 2, "5655"},
	} {
		t.Run(test.name, func(t *testing.T) {
			slots := map[string]macVersion{"current": old, "staged": newer}
			swaps := 0
			launched := ""
			s := macSwitch{current: "current", staged: "staged", before: old, after: newer,
				isBundle: func(path string, v macVersion) bool {
					if test.name == "source-changed" && v == old || test.name == "bad-bundle" && v == newer || test.name == "backup-missing" && swaps == 1 && v == old {
						return false
					}
					return slots[path] == v
				},
				authorize: func() bool { return test.name != "revoked" },
				exchange: func(a, b string) error {
					swaps++
					if test.name == "swap-error" || test.name == "restore-failed" && swaps == 2 {
						return ioFailure
					}
					slots[a], slots[b] = slots[b], slots[a]
					return nil
				},
				sync: func(string) error {
					if swaps == 1 && test.name == "post-swap-error" {
						return ioFailure
					}
					return nil
				},
				launch: func(v macVersion) launchResult {
					if v != slots["current"] {
						t.Fatal("wrong launch path")
					}
					launched += v.Build
					if test.name == "possibly-running" {
						return uncertain
					}
					if test.name == "old-blocked" || v == newer && test.name != "upgrade" {
						return exited
					}
					return healthy
				},
			}
			if got := s.run(); got != test.expected || swaps != test.swaps || launched != test.launches {
				t.Fatalf("got %s, %d swaps, launches %s", got, swaps, launched)
			}
			if test.expected == "recovered" && slots["current"] != old {
				t.Fatal("did not restore")
			}
		})
	}
}

func TestMacHandshake(t *testing.T) {
	t.Chdir(t.TempDir())
	tx := strings.Repeat("e", 32)
	expected := macLaunch{macVersion{"2.10.0", "56"}, tx, strings.Repeat("3", 64), "/Applications/Avora.app"}
	listen := func() *net.UnixListener {
		l, e := net.ListenUnix("unix", &net.UnixAddr{Name: macSocket(tx), Net: "unix"})
		must(t, e)
		return l
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	l := listen()
	result := make(chan launchResult, 1)
	go func() { result <- awaitMacHealth(ctx, l, nil, expected) }()
	h := macHello{expected, "mac-confirm", 1024}
	if macSignal(h) {
		t.Fatal("skipped start")
	}
	h.Phase = "mac-start"
	h.Build = "54"
	if macSignal(h) {
		t.Fatal("wrong build")
	}
	h.Build = expected.Build
	h.ID = "stale"
	if macSignal(h) {
		t.Fatal("wrong candidate")
	}
	h.ID = expected.ID
	if !macSignal(h) || macSignal(h) {
		t.Fatal("duplicate start")
	}
	h.Phase = "mac-confirm"
	h.PID++
	if macSignal(h) {
		t.Fatal("wrong process")
	}
	h.PID--
	if !macSignal(h) || <-result != healthy {
		t.Fatal("failed confirmation")
	}
	l.Close()
	if macSignal(h) {
		t.Fatal("stale transaction accepted")
	}
	l = listen()
	defer l.Close()
	done := make(chan error, 1)
	done <- nil
	if awaitMacHealth(ctx, l, done, expected) != exited {
		t.Fatal("missed app exit")
	}
	cancel()
	if awaitMacHealth(ctx, l, nil, expected) != uncertain {
		t.Fatal("timeout is not proof of exit")
	}
}

// Real sibling directories, a TUF fixture, Ed25519 ZIP, inode preservation
// and OS-level exchange. Only Apple signing and application launch are fakes.
func TestMacRealExchange(t *testing.T) {
	for _, result := range []string{"installed", "recovered"} {
		t.Run(result, func(t *testing.T) {
			i, r, pkg, key := macRelease(t)
			_, publish, fetch := ephemeralChannel(t, i, r.Target)
			publish(1, []rule{r}, pkg, time.Now().Add(time.Hour))
			c, err := fetch()
			must(t, err)
			if c == nil {
				t.Fatal("missing channel")
			}
			dir := t.TempDir()
			path := filepath.Join(dir, c.SHA256+".zip")
			must(t, os.WriteFile(path, pkg, 0600))
			current := filepath.Join(dir, "Avora.app")
			work := filepath.Join(dir, "private")
			const exe = "Contents/MacOS/Avora"
			must(t, os.MkdirAll(filepath.Dir(filepath.Join(current, exe)), 0700))
			must(t, os.WriteFile(filepath.Join(current, exe), []byte(i.current), 0700))
			must(t, os.Mkdir(work, 0700))
			archive, err := openMacZip(path)
			must(t, err)
			data := authenticatedZip(archive, c, key)
			must(t, archive.Close())
			must(t, macarchive.Extract(data, work))
			next := filepath.Join(work, "Avora.app")
			before, after := macVersion{i.current, i.build}, macVersion{c.Version, c.Build}
			old, err := os.Lstat(current)
			must(t, err)
			staged, err := os.Lstat(next)
			must(t, err)
			valid := func(path string, v macVersion) bool {
				root := old
				if v == after {
					root = staged
				}
				b, e := os.ReadFile(filepath.Join(path, exe))
				return sameDirectory(path, root) && e == nil && string(b) == v.Version
			}
			s := macSwitch{current: current, staged: next, before: before, after: after,
				isBundle: valid, exchange: testExchange, sync: syncDir,
				authorize: func() bool {
					fresh, e := fetch()
					return e == nil && fresh != nil && fresh.ID == c.ID && signedArchive(path, fresh, key)
				},
				launch: func(v macVersion) launchResult {
					if !valid(current, v) {
						t.Fatal("wrong executable")
					}
					if result == "recovered" && v == after {
						return exited
					}
					return healthy
				},
			}
			if got := s.run(); got != result {
				t.Fatal(got)
			}
			wantCurrent, wantStaged := after, before
			if result == "recovered" {
				wantCurrent, wantStaged = before, after
			}
			if !valid(current, wantCurrent) || !valid(next, wantStaged) {
				t.Fatal("incorrect directory identity after exchange")
			}
		})
	}
}
