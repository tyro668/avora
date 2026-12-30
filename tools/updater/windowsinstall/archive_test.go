package windowsinstall

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func testPackage(version, distribution string) map[string]string {
	files := map[string]string{}
	hashes := map[string]string{}
	for _, name := range []string{"Avora.exe", updater, "avora-cli.exe", "avora.dll", "resources/notice.txt"} {
		files[name] = version + name
		hashes[name] = hashBytes([]byte(files[name]))
	}
	m, _ := json.Marshal(manifest{1, version, distribution, hashes})
	files[marker] = string(m)
	return files
}

func zipFiles(t *testing.T, files map[string]string) *bytes.Reader {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(b.Bytes())
}

func installFixture(t *testing.T, files map[string]string, root, pin string) error {
	r := zipFiles(t, files)
	index, _, err := checkArchive(r, r.Size())
	if err != nil {
		return err
	}
	return extract(root, index, "2.1.2", pin)
}

func fixtureOpen(name string, dir bool) (*os.File, error) { return os.Open(name) }

func TestCompleteTree(t *testing.T) {
	files := testPackage("2.1.2", "portable")
	pin := hashBytes([]byte(files[marker]))
	dir := t.TempDir()
	if err := installFixture(t, files, dir, pin); err != nil {
		t.Fatal(err)
	}
	inv, err := inspect(dir, "2.1.2", "portable", pin, fixtureOpen, nil)
	if err != nil || len(inv.files) != len(files) {
		t.Fatal(inv, err)
	}
	if err := installFixture(t, files, dir, pin); err == nil {
		t.Fatal("overwrote existing files")
	}
	for _, name := range []string{"notes.txt", "avora.dll"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("user"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := inspect(dir, "2.1.2", "portable", pin, fixtureOpen, nil); err == nil {
			t.Fatal(name)
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := inspect(dir, "2.1.2", "portable", pin, fixtureOpen, nil); err == nil {
		t.Fatal("missing DLL")
	}
}

func TestBadPackages(t *testing.T) {
	files := testPackage("2.1.2", "portable")
	pin := hashBytes([]byte(files[marker]))
	for _, name := range []string{"../user", `resources\..\..\escape`, "/x", "//host/x", "C:/x", "resources/COM1.txt", "lpt2", "CON .cfg", "aux", "x. ", "x.", "foo~1.bar", "a:x", "resources/\x00", "a//b", "resources/./foo", "RESOURCES/notice.txt", "RESOURCES/name", "resources", "unlisted.dll", "avora.dll", "Avora.exe", "resources/new/", "avora-install.json"} {
		t.Run(name, func(t *testing.T) {
			bad := maps.Clone(files)
			bad[name] = "changed"
			if name == "resources/new/" {
				bad[name] = ""
			}
			if err := installFixture(t, bad, t.TempDir(), pin); err == nil {
				t.Fatal("accepted", name)
			}
		})
	}
	for _, name := range []string{marker, "avora.dll", updater} {
		bad := maps.Clone(files)
		delete(bad, name)
		if err := installFixture(t, bad, t.TempDir(), pin); err == nil {
			t.Fatal("accepted missing", name)
		}
	}
	if err := installFixture(t, files, t.TempDir(), hashBytes(nil)); err == nil {
		t.Fatal("wrong pin")
	}
	for _, other := range []map[string]string{testPackage("2.1.2", "inno"), testPackage("2.1.3", "portable")} {
		if err := installFixture(t, other, t.TempDir(), hashBytes([]byte(other[marker]))); err == nil {
			t.Fatal("wrong identity")
		}
	}
}

func TestUnsafeArchiveEntries(t *testing.T) {
	for _, attack := range []string{"symlink", "device", "reparse", "duplicate", "alias", "directory alias", "bomb", "file as directory"} {
		t.Run(attack, func(t *testing.T) {
			var b bytes.Buffer
			w := zip.NewWriter(&b)
			first, err := w.Create("data/file")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = first.Write([]byte("file")); err != nil {
				t.Fatal(err)
			}
			h := &zip.FileHeader{Name: "data/other", Method: zip.Deflate}
			body := []byte("..")
			switch attack {
			case "symlink":
				h.SetMode(os.ModeSymlink | 0777)
			case "device":
				h.SetMode(os.ModeDevice | 0600)
			case "reparse":
				h.ExternalAttrs |= 0x400
			case "duplicate":
				h.Name = "data/file"
			case "alias":
				h.Name = `data\FILE`
			case "directory alias":
				h.Name = "Data/other"
			case "file as directory":
				h.Name = "data/file/x"
			case "bomb":
				body = make([]byte, 4<<20)
			}
			f, err := w.CreateHeader(h)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.Write(body); err != nil {
				t.Fatal(err)
			}
			if err = w.Close(); err != nil {
				t.Fatal(err)
			}
			if _, _, err = checkArchive(bytes.NewReader(b.Bytes()), int64(b.Len())); err == nil {
				t.Fatal(attack)
			}
		})
	}
}

func TestInnoSnapshot(t *testing.T) {
	files := testPackage("2.1.2", "inno")
	files["unins000.exe"], files["unins000.dat"] = "uninstaller", "log"
	pin := hashBytes([]byte(files[marker]))
	dir, backup := t.TempDir(), t.TempDir()
	for name, body := range files {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := os.OpenRoot(backup)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	snap, err := inspect(dir, "2.1.2", "inno", pin, fixtureOpen, out)
	if err != nil || len(snap.files) != len(files) {
		t.Fatal(snap, err)
	}
	copy, err := inspect(backup, "2.1.2", "inno", pin, fixtureOpen, nil)
	if err != nil || !maps.Equal(copy.files, snap.files) {
		t.Fatal(copy, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unins000.dat"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	modified, err := inspect(dir, "2.1.2", "inno", pin, fixtureOpen, nil)
	if err != nil || maps.Equal(modified.files, snap.files) {
		t.Fatal(modified, err)
	}
	if err := os.Remove(filepath.Join(dir, "unins000.exe")); err != nil {
		t.Fatal(err)
	}
	if _, err := inspect(dir, "2.1.2", "inno", pin, fixtureOpen, nil); err == nil {
		t.Fatal("missing uninstaller")
	}
}

func TestWindowsPathsAndArchiveFooter(t *testing.T) {
	files := testPackage("2.1.2", "portable")
	pin := hashBytes([]byte(files[marker]))
	files[`resources\notice.txt`] = files["resources/notice.txt"]
	delete(files, "resources/notice.txt")
	if err := installFixture(t, files, t.TempDir(), pin); err != nil {
		t.Fatal(err)
	}
	archive := zipFiles(t, files)
	for _, offset := range []int64{22, 18, 14, 12, 10, 6, 2} {
		b := make([]byte, archive.Size())
		if _, err := archive.ReadAt(b, 0); err != nil {
			t.Fatal(err)
		}
		b[int64(len(b))-offset] ^= 1
		if _, _, err := checkArchive(bytes.NewReader(b), archive.Size()); err == nil {
			t.Fatal(offset)
		}
	}
}
