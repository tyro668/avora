package antigravity

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/tyro668/avora/internal/backend/cliruntime"
)

func (a *Adapter) profileEnvironment(profile, tmp string) ([]string, error) {
	if err := os.Mkdir(tmp, 0700); err != nil {
		return nil, err
	}
	userDir, err := a.userHomeDir()
	if err != nil {
		return nil, err
	}
	if err := linkFileLogin(userDir, profile); err != nil {
		return nil, err
	}
	var extra []string
	if runtime.GOOS == "linux" {
		// Keep the signed-in user's Secret Service session available to AGY.
		extra = []string{"DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR"}
	}
	env := cliruntime.Environment(extra...)
	env = cliruntime.SetEnv(env, "AGY_CLI_DISABLE_AUTO_UPDATE", "1")
	env = cliruntime.SetEnv(env, "TMPDIR", tmp)
	if runtime.GOOS == "windows" {
		env = cliruntime.SetEnv(env, "TEMP", tmp)
		env = cliruntime.SetEnv(env, "TMP", tmp)
	}
	return env, nil
}

// agy normally authenticates through the OS keyring. Its file-backed CLI
// login writes refreshes in place. Link only that existing file so the CLI
// can use its own store without importing settings, extensions or sessions.
func linkFileLogin(userDir, geminiDir string) error {
	rel := filepath.Join("antigravity-cli", "antigravity-oauth-token")
	source := filepath.Join(userDir, ".gemini", rel)
	info, err := os.Stat(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("locate Antigravity file login: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("Antigravity file login is not a regular file: %s", source)
	}
	target := filepath.Join(geminiDir, rel)
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	if err := os.Symlink(source, target); err != nil {
		// Windows can restrict symbolic links for standard users.
		if runtime.GOOS != "windows" {
			return err
		}
		return os.Link(source, target)
	}
	return nil
}
