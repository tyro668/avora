package native

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"
)

// MigrateDefaultDataDir imports the pre-rename desktop profile before the
// kernel creates a new identity or opens audit.db. A custom profile is isolated.
func MigrateDefaultDataDir(dir string) error {
	def, err := DefaultDataDir()
	if err != nil {
		return nil // an explicit data directory also works without a user config directory
	}
	dir = filepath.Clean(dir)
	if dir != def && !(goruntime.GOOS == "windows" && strings.EqualFold(dir, def)) {
		return nil
	}
	old := filepath.Join(filepath.Dir(dir), "localsubproxy")
	info, err := os.Lstat(old)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.IsDir() {
		return err
	}
	entries, err := os.ReadDir(old)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		switch entry.Name() {
		case "identity.json", "identity.json.v1.bak", "adapters.enc", "audit.db", "bindings", "lmbp-identity.json":
			return importLegacyProfile(old, dir)
		}
	}
	return nil
}

// An earlier Avora start may already have created an unused identity and
// an empty audit database. Any user configuration or audit row takes priority.
func isUnusedProfile(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	var hasDB, hasSidecar bool
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			return false, nil
		}
		switch entry.Name() {
		case lockFile, ".DS_Store":
		case "audit.db":
			hasDB = true
		case "audit.db-wal", "audit.db-shm":
			hasSidecar = true
		case "identity.json":
			var fields map[string]json.RawMessage
			raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				return false, err
			}
			if json.Unmarshal(raw, &fields) != nil || len(fields) != 2 ||
				string(fields["version"]) != fmt.Sprint(storeVersion) || fields["data_key"] == nil {
				return false, nil
			}
		default:
			return false, nil
		}
	}
	if !hasDB {
		return !hasSidecar, nil
	}
	path := url.URL{Path: filepath.ToSlash(filepath.Join(dir, "audit.db"))}
	db, err := sql.Open("sqlite", "file:"+path.EscapedPath()+"?mode=ro")
	if err != nil {
		return false, err
	}
	defer db.Close()
	var occupied bool
	err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM requests)").Scan(&occupied)
	return err == nil && !occupied, nil // an unrecognised or unreadable database is preserved
}

func importLegacyProfile(old, dir string) error {
	var current *dirLock
	info, err := os.Lstat(dir)
	if err == nil {
		if !info.IsDir() {
			return nil
		}
		current, err = lockExistingDir(dir)
		if errors.Is(err, ErrDataDirInUse) {
			return nil // a running Avora owns this profile
		}
		if err != nil {
			return err
		}
		defer current.release()
		if unused, err := isUnusedProfile(dir); err != nil || !unused {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	lock, err := lockExistingDir(old)
	if errors.Is(err, os.ErrNotExist) {
		return nil // another upgrader already moved the profile
	}
	if errors.Is(err, ErrDataDirInUse) {
		return fmt.Errorf("historical profile in use: quit LocalSubProxy and retry the migration: %w", err)
	}
	if err != nil {
		return err
	}
	defer lock.release()
	if current == nil {
		// A competing upgrader may have published the destination since our
		// first check. Only replace the directory we inspected under lock.
		if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	stage, err := os.MkdirTemp(filepath.Dir(dir), ".avora-migration-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := copyLegacyProfile(old, stage); err != nil {
		return fmt.Errorf("copy historical profile: %w", err)
	}
	stamp := time.Now().UTC().Format("20060102T150405.000000000Z")
	previous := dir + ".before-import-" + stamp
	if current != nil {
		if goruntime.GOOS == "windows" {
			current.release()
		}
		if err := os.Rename(dir, previous); err != nil {
			return err
		}
	}
	if err := os.Rename(stage, dir); err != nil {
		if current != nil {
			return errors.Join(err, os.Rename(previous, dir))
		}
		return err
	}
	// Windows disallows renaming a directory with an open lock file.
	if goruntime.GOOS == "windows" {
		lock.release()
	}
	backup := old + ".backup-" + stamp
	if err := os.Rename(old, backup); err != nil {
		log.Printf("Avora imported %s; the original profile is still at %s: %v", dir, old, err)
	}
	return nil
}

func copyLegacyProfile(src, dst string) error {
	return filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == src {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil || rel == lockFile || rel == "control.sock" {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case entry.IsDir():
			return os.Mkdir(target, 0o700)
		case entry.Type()&os.ModeSymlink != 0:
			return fmt.Errorf("cannot copy a symbolic link in the historical profile: %s", path)
		case !entry.Type().IsRegular():
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		if err == nil {
			err = out.Sync()
		}
		return errors.Join(err, out.Close())
	})
}
