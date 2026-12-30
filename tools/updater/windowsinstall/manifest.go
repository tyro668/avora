package windowsinstall

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	marker      = "avora-install.json"
	updater     = "avora-updater.exe"
	maxManifest = 1 << 20
)

type manifest struct {
	Schema       int               `json:"schema"`
	Version      string            `json:"version"`
	Distribution string            `json:"distribution"`
	Files        map[string]string `json:"files"`
}

func validHash(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == 64 && strings.ToLower(s) == s && err == nil
}

func hashBytes(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// The marker is itself pinned by the trusted release. It cannot authorize
// extra user files simply by adding them to the local manifest.
func parseManifest(data []byte, version, distribution, pin string) (map[string]string, error) {
	if len(data) > maxManifest || hashBytes(data) != pin {
		return nil, errPackage
	}
	var m manifest
	d := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || d.Decode(&struct{}{}) != io.EOF || m.Schema != 1 || m.Version != version || m.Distribution != distribution || len(m.Files) >= maxEntries {
		return nil, errPackage
	}
	used := names{}
	used.add(marker, false)
	for name, sum := range m.Files {
		if !used.add(name, false) || !validHash(sum) || strings.HasPrefix(strings.ToLower(name), "unins") {
			return nil, errPackage
		}
	}
	for _, name := range []string{"Avora.exe", updater, "avora-cli.exe", "avora.dll", "flutter_windows.dll", "data/app.so", "data/icudtl.dat"} {
		if m.Files[name] == "" {
			return nil, errPackage
		}
	}
	m.Files[marker] = pin
	return m.Files, nil
}

func extract(dir string, index map[string]*zip.File, version, pin string) error {
	meta := index[marker]
	if meta == nil || meta.UncompressedSize64 > maxManifest {
		return errPackage
	}
	r, err := meta.Open()
	if err != nil {
		return errPackage
	}
	data, err := io.ReadAll(io.LimitReader(r, maxManifest+1))
	r.Close()
	if err != nil {
		return errPackage
	}
	files, err := parseManifest(data, version, "portable", pin)
	if err != nil {
		return err
	}
	expected := names{}
	for name := range files {
		if index[name] == nil || index[name].Mode().IsDir() {
			return errPackage
		}
		expected.add(name, false)
	}
	for name, f := range index {
		if f.Mode().IsDir() {
			if expected[strings.ToLower(name)] != name+"/" {
				return errPackage
			}
		} else if files[name] == "" {
			return errPackage
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for name, sum := range files {
		f := index[name]
		in, err := f.Open()
		if err != nil {
			return errPackage
		}
		err = writeFile(root, name, in, int64(f.UncompressedSize64), sum)
		in.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Inspect each entry before descending into it. Production openEntry also
// rejects reparse points, multiple links, unsafe ACLs and files still in use.
type openEntry func(path string, dir bool) (*os.File, error)

type inventory struct {
	files map[string]string
	bytes int64
}

func inspect(dir, version, distribution, pin string, open openEntry, backup *os.Root) (inventory, error) {
	parent, err := open(dir, true)
	if err != nil {
		return inventory{}, err
	}
	defer parent.Close()
	f, err := open(filepath.Join(dir, marker), false)
	if err != nil {
		return inventory{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxManifest+1))
	f.Close()
	if err != nil {
		return inventory{}, err
	}
	files, err := parseManifest(data, version, distribution, pin)
	if err != nil {
		return inventory{}, err
	}
	expected := names{}
	for name := range files {
		expected.add(name, false)
	}
	// A managed Inno installation has exactly one generated uninstaller.
	// Keep its bytes for post-failure comparison, never restore just the EXE.
	if distribution == "inno" {
		files["unins000.exe"] = ""
		files["unins000.dat"] = ""
	}
	var inv inventory
	inv.files = make(map[string]string)
	err = filepath.WalkDir(dir, func(full string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(dir, full)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if name == "." && !entry.IsDir() || !entry.IsDir() && !entry.Type().IsRegular() {
			return errLayout
		}
		if entry.IsDir() {
			if name != "." && expected[strings.ToLower(name)] != name+"/" {
				return errLayout
			}
			h, err := open(full, true)
			if err != nil {
				return err
			}
			return h.Close()
		}
		want, ok := files[name]
		if !ok {
			return errLayout
		}
		f, err := open(full, false)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxFile || info.Size() < 0 || inv.bytes+info.Size() > maxTree {
			return errLayout
		}
		inv.bytes += info.Size()
		sum, err := digest(f, io.Discard, info.Size())
		if err != nil || want != "" && sum != want {
			return errLayout
		}
		inv.files[name] = sum
		if backup != nil {
			if _, err = f.Seek(0, io.SeekStart); err != nil {
				return err
			}
			return writeFile(backup, name, f, info.Size(), sum)
		}
		return nil
	})
	if err != nil {
		return inventory{}, err
	}
	if len(inv.files) != len(files) {
		return inventory{}, errLayout
	}
	return inv, nil
}
