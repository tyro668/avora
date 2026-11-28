package antigravity

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProfileSharesOnlyTheCLIFileLogin(t *testing.T) {
	a := fixture(t).(*Adapter)
	userDir, err := a.userHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	configs := []string{
		"GEMINI.md", "config/hooks.json",
		"config/plugins/example/plugin.json", "antigravity-cli/settings.json",
	}
	login := "antigravity-cli/antigravity-oauth-token"
	for _, rel := range append(configs, login) {
		path := filepath.Join(userDir, ".gemini", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	o, cleanup, err := a.prepareWorkspace()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	if !slices.Contains(o.Env, "HOME="+userDir) {
		t.Fatal("AGY must see the signed-in user's home")
	}
	profile := o.geminiDir
	rel, err := filepath.Rel(o.Dir, profile)
	if err != nil || profile == "" || profile == userDir || !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		t.Fatalf("profile %q must be outside the agent workspace %q", profile, o.Dir)
	}
	for _, rel := range configs {
		if _, err := os.Stat(filepath.Join(profile, filepath.FromSlash(rel))); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("personal customization visible at %q: %v", rel, err)
		}
	}
	source := filepath.Join(userDir, ".gemini", filepath.FromSlash(login))
	target := filepath.Join(profile, filepath.FromSlash(login))
	hostFile, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	if profileFile, err := os.Stat(target); err != nil || !os.SameFile(hostFile, profileFile) {
		t.Fatal("the CLI must refresh its own file login")
	}
	if err := os.WriteFile(target, []byte("fixture refresh"), 0600); err != nil {
		t.Fatal(err)
	}
	cleanup()
	for _, dir := range []string{profile, o.Dir} {
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("temporary directory %q survived cleanup: %v", dir, err)
		}
	}
	if data, err := os.ReadFile(source); err != nil || string(data) != "fixture refresh" {
		t.Fatal("cleanup did not preserve the refreshed login")
	}
}
