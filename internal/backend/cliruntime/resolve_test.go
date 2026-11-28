package cliruntime

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestResolveTildeExpansion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod exec bits are not representable on Windows")
	}
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	want, _ := writeFile(t, binDir, "grok", 0o755)

	got, err := resolve("darwin", "~/.local/bin/grok", "Grok Build", "", func() (string, error) {
		return home, nil
	}, func(p string) (string, error) {
		if p == want {
			return p, nil
		}
		return "", errors.New("unexpected path: " + p)
	})
	if err != nil {
		t.Fatalf("resolve tilde path: %v", err)
	}
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolveFallbackDirsWhenMissingFromPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod exec bits are not representable on Windows")
	}
	home := t.TempDir()
	grokDir := filepath.Join(home, ".grok", "bin")
	if err := os.MkdirAll(grokDir, 0o755); err != nil {
		t.Fatal(err)
	}
	want, _ := writeFile(t, grokDir, "grok", 0o755)

	// Non-executable file in an earlier fallback dir must be skipped.
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, localBin, "grok", 0o644)

	notFound := func(string) (string, error) { return "", errors.New("not in PATH") }
	got, err := resolve("darwin", "grok", "Grok Build", "", func() (string, error) {
		return home, nil
	}, notFound)
	if err != nil {
		t.Fatalf("resolve fallback: %v", err)
	}
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolvePrefersPATHOverFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod exec bits are not representable on Windows")
	}
	home := t.TempDir()
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, localBin, "grok", 0o755)

	pathDir := t.TempDir()
	want, _ := writeFile(t, pathDir, "grok", 0o755)

	got, err := resolve("darwin", "grok", "Grok Build", "", func() (string, error) {
		return home, nil
	}, func(name string) (string, error) {
		if name == "grok" {
			return want, nil
		}
		return "", errors.New("not found")
	})
	if err != nil {
		t.Fatalf("resolve PATH: %v", err)
	}
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolveExplicitPathDoesNotUseFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod exec bits are not representable on Windows")
	}
	home := t.TempDir()
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, localBin, "grok", 0o755)

	notFound := func(string) (string, error) { return "", errors.New("no such file") }
	if _, err := resolve("darwin", "./grok", "Grok Build", "", func() (string, error) {
		return home, nil
	}, notFound); err == nil {
		t.Fatal("explicit relative path must not fall back to user bin dirs")
	}
}

func TestResolveFallbackDirsWindows(t *testing.T) {
	home := t.TempDir()
	grokDir := filepath.Join(home, ".grok", "bin")
	if err := os.MkdirAll(grokDir, 0o755); err != nil {
		t.Fatal(err)
	}
	want, _ := writeFile(t, grokDir, "grok.exe", 0o644)

	notFound := func(string) (string, error) { return "", errors.New("not in PATH") }
	got, err := resolve("windows", "grok", "Grok Build", ".COM;.EXE;.BAT;.CMD", func() (string, error) {
		return home, nil
	}, notFound)
	if err != nil {
		t.Fatalf("resolve windows fallback: %v", err)
	}
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
