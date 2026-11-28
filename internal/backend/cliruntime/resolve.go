package cliruntime

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func Resolve(name, label string) (string, error) {
	return resolve(runtime.GOOS, name, label, os.Getenv("PATHEXT"), os.UserHomeDir, exec.LookPath)
}

func resolve(goos, name, label, pathext string, userHomeDir func() (string, error), lookPath func(string) (string, error)) (string, error) {
	home := ""
	getHome := func() string {
		if home == "" && userHomeDir != nil {
			if h, err := userHomeDir(); err == nil {
				home = h
			}
		}
		return home
	}

	target := expandHome(goos, name, getHome)
	path, err := lookPath(target)
	if err != nil {
		if isBareCommand(goos, target) {
			if found, ok := findInFallbackDirs(goos, pathext, fallbackDirs(goos, getHome()), target); ok {
				path, err = found, nil
			}
		}
		if err != nil {
			return "", fmt.Errorf("%s CLI not found: %w", label, err)
		}
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !ExecutableFor(goos, pathext, path, info) {
		return "", fmt.Errorf("%s CLI path is not executable", label)
	}
	return path, nil
}

func expandHome(goos, name string, home func() string) string {
	if strings.HasPrefix(name, "~/") || (goos == "windows" && strings.HasPrefix(name, `~\`)) {
		if h := home(); h != "" {
			return filepath.Join(h, name[2:])
		}
	}
	return name
}

func isBareCommand(goos, name string) bool {
	if name == "" || strings.Contains(name, "/") {
		return false
	}
	if goos == "windows" && (strings.Contains(name, `\`) || strings.Contains(name, ":")) {
		return false
	}
	return true
}

// fallbackDirs lists standard per-user and local-package CLI install locations
// missed when desktop apps launch with a minimal system PATH (e.g. macOS GUI
// apps inheriting only /usr/bin:/bin:/usr/sbin:/sbin).
func fallbackDirs(goos, home string) []string {
	var dirs []string
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".grok", "bin"),
			filepath.Join(home, ".gemini", "antigravity", "bin"),
		)
		switch goos {
		case "darwin":
			dirs = append(dirs,
				filepath.Join(home, "Library", "Application Support", "Antigravity", "bin"),
				filepath.Join(home, ".npm-global", "bin"),
				filepath.Join(home, ".volta", "bin"),
				filepath.Join(home, ".cargo", "bin"),
			)
		case "windows":
			dirs = append(dirs,
				filepath.Join(home, "AppData", "Roaming", "npm"),
				filepath.Join(home, ".cargo", "bin"),
			)
		default:
			dirs = append(dirs,
				filepath.Join(home, ".npm-global", "bin"),
				filepath.Join(home, ".volta", "bin"),
				filepath.Join(home, ".cargo", "bin"),
			)
		}
	}
	switch goos {
	case "darwin":
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	case "windows":
	default:
		dirs = append(dirs, "/usr/local/bin")
	}
	return dirs
}

func findInFallbackDirs(goos, pathext string, dirs []string, name string) (string, bool) {
	exts := []string{""}
	if goos == "windows" {
		winExts := windowsPathExts(pathext)
		if filepath.Ext(name) != "" {
			exts = append([]string{""}, winExts...)
		} else {
			exts = winExts
		}
	}
	for _, dir := range dirs {
		for _, ext := range exts {
			for _, suffix := range extVariants(ext) {
				candidate := filepath.Join(dir, name+suffix)
				info, err := os.Stat(candidate)
				if err != nil {
					continue
				}
				if ExecutableFor(goos, pathext, candidate, info) {
					return candidate, true
				}
			}
		}
	}
	return "", false
}

func extVariants(ext string) []string {
	lower := strings.ToLower(ext)
	if lower == ext {
		return []string{ext}
	}
	return []string{lower, ext}
}

func windowsPathExts(pathext string) []string {
	if strings.TrimSpace(pathext) == "" {
		pathext = ".COM;.EXE;.BAT;.CMD"
	}
	var out []string
	for _, e := range strings.Split(pathext, ";") {
		e = strings.TrimSpace(e)
		if e != "" {
			out = append(out, e)
		}
	}
	return out
}

// ExecutableFor reports whether path (already stat'ed as info) can be run on
// goos. It is pure so both platform rules are tested on every host.
func ExecutableFor(goos, pathext, path string, info os.FileInfo) bool {
	if info.IsDir() || !info.Mode().IsRegular() {
		return false
	}
	if goos != "windows" {
		return info.Mode()&0111 != 0
	}
	// Windows has no exec bits: runnability is the extension (PATHEXT, with
	// cmd.exe's default when unset), matched case-insensitively.
	ext := strings.ToLower(filepath.Ext(path))
	if ext == "" {
		return false
	}
	for _, e := range windowsPathExts(pathext) {
		if strings.ToLower(e) == ext {
			return true
		}
	}
	return false
}
