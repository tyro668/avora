//go:build darwin || linux

package macarchive

import (
	"archive/zip"
	"bytes"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	contents  = "Avora.app/Contents/"
	framework = contents + "Frameworks/FlutterMacOS.framework/"
)

type member struct {
	name string
	mode fs.FileMode
	data string
}

func file(name string) member         { return member{name, 0644, "data"} }
func dir(name string) member          { return member{name + "/", fs.ModeDir | 0755, ""} }
func link(name, target string) member { return member{name, fs.ModeSymlink | 0777, target} }

var mainExe = member{contents + "MacOS/Avora", 0755, "not code"}

func flutterBundle() []member {
	return []member{
		dir(bundle), mainExe,
		file(contents + "Info.plist"),
		link(framework+"FlutterMacOS", "Versions/Current/FlutterMacOS"),
		link(framework+"Resources", "Versions/Current/Resources"),
		link(framework+"Versions/Current", "A"),
		member{framework + "Versions/A/FlutterMacOS", 0755, "framework"},
		file(framework + "Versions/A/Resources/Info.plist"),
		dir(framework + "Versions/A"),
		link(contents+"Resources/Info", "../Info.plist"),
	}
}

func makeZip(t *testing.T, members ...member) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, m := range members {
		h := &zip.FileHeader{Name: m.name, Method: zip.Deflate}
		h.SetMode(m.mode)
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(m.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func staging(t *testing.T, data []byte) (string, string) {
	t.Helper()
	base := t.TempDir()
	archive, dest := filepath.Join(base, "update.zip"), filepath.Join(base, "stage")
	if err := os.WriteFile(archive, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	return archive, dest
}

func reject(t *testing.T, data []byte) {
	t.Helper()
	a, d := staging(t, data)
	if err := extractFile(a, d); err == nil {
		t.Fatal("accepted invalid archive")
	}
	if entries, err := os.ReadDir(d); err != nil || len(entries) != 0 {
		t.Fatalf("partial output: %v, %v", entries, err)
	}
}

func checkFlutter(t *testing.T, dest string) {
	t.Helper()
	if entries, err := os.ReadDir(dest); err != nil || len(entries) != 1 || !entries[0].IsDir() || entries[0].Name() != bundle {
		t.Fatalf("unexpected tree: %v, %v", entries, err)
	}
	for _, m := range flutterBundle() {
		name := filepath.Join(dest, m.name)
		info, err := os.Lstat(name)
		if err != nil || info.Mode().Type() != m.mode.Type() {
			t.Fatalf("%s: %v, %v", m.name, info, err)
		}
		if m.mode.Type() == fs.ModeSymlink {
			if target, err := os.Readlink(name); err != nil || target != m.data {
				t.Fatalf("%s: %s, %v", m.name, target, err)
			}
			if _, err := os.Stat(name); err != nil {
				t.Fatal(err)
			}
		} else if info.Mode().Perm() != m.mode.Perm() {
			t.Fatalf("%s: %v", m.name, info.Mode())
		}
	}
	if b, err := os.ReadFile(filepath.Join(dest, framework+"FlutterMacOS")); err != nil || string(b) != "framework" {
		t.Fatalf("framework: %s, %v", b, err)
	}
}

func TestFlutterBundle(t *testing.T) {
	a, d := staging(t, makeZip(t, flutterBundle()...))
	if err := extractFile(a, d); err != nil {
		t.Fatal(err)
	}
	checkFlutter(t, d)
	if err := extractFile(a, d); err == nil {
		t.Fatal("overwrote existing app")
	}
	checkFlutter(t, d)
}

func TestMacStoredEntry(t *testing.T) {
	// OSX creator, Unix time extra field, no streaming data descriptor.
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	data := []byte("binary")
	h := &zip.FileHeader{Name: mainExe.name, CRC32: crc32.ChecksumIEEE(data),
		UncompressedSize64: uint64(len(data)), CompressedSize64: uint64(len(data)),
		Extra: []byte{'U', 'X', 8, 0, 0, 0, 0, 0, 0, 0, 0, 0}}
	h.SetMode(0777)
	h.CreatorVersion = 19<<8 | 20
	w, err := z.CreateRaw(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	a, d := staging(t, buf.Bytes())
	if err := extractFile(a, d); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(d, mainExe.name)); err != nil || st.Mode().Perm() != 0755 {
		t.Fatalf("%v, %v", st, err)
	}
	corrupt := bytes.Replace(buf.Bytes(), data, []byte("broken"), 1)
	reject(t, corrupt)
}

func TestRejectNames(t *testing.T) {
	for _, name := range []string{
		"/Avora.app/Contents/x", "./Avora.app/Contents/x", "Avora.app/../x", "Avora.app/./x", "Avora.app//x",
		`Avora.app/Contents\x`, "Avora.app/Contents/x:y", "Avora.app/Contents/x\x00", "Avora.app/Contents/x\n",
		"Avora.app/Contents/x ", "Avora.app/Contents/x.", "Avora.app/Contents/ x", "Avora.app/Contents/._x",
		"Avora.app/Contents/é", "Avora.app/Contents/e\u0301", "Avora.app/Contents/\xff", "__MACOSX/._Avora.app",
		"Avora.app/__MACOSX/data", "Avora.app.bak/x", "avora.app/Contents/x", "Other.app/x", "Avora.app",
		contents + strings.Repeat("d/", maxDepth) + "x", contents + strings.Repeat("z", 256),
	} {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) { reject(t, makeZip(t, mainExe, file(name))) })
	}
}

func TestRejectTypesAndCollisions(t *testing.T) {
	x := contents + "x"
	for name, entries := range map[string][]member{
		"duplicate":        {mainExe},
		"case":             {file(contents + "MacOS/avora")},
		"implicit case":    {file(contents + "macOS/other")},
		"repeated dir":     {dir(x), dir(x)},
		"file as parent":   {file(x), file(x + "/a")},
		"late parent":      {file(x + "/a"), file(x)},
		"dir as file":      {dir(x), file(x)},
		"link as parent":   {link(x, "MacOS"), file(x + "/a")},
		"late parent link": {file(x + "/a"), link(x, "MacOS")},
		"link slash":       {link(x+"/", "")},
		"regular dir":      {{x + "/", 0644, ""}},
		"dir as leaf":      {{x, fs.ModeDir | 0755, ""}},
		"fifo":             {{x, fs.ModeNamedPipe, ""}},
		"socket":           {{x, fs.ModeSocket, ""}},
		"device":           {{x, fs.ModeDevice, ""}},
		"setuid":           {{x, fs.ModeSetuid | 0755, ""}},
		"setgid":           {{x, fs.ModeSetgid | 0755, ""}},
		"sticky":           {{x, fs.ModeSticky | 0644, ""}},
	} {
		t.Run(name, func(t *testing.T) { reject(t, makeZip(t, append([]member{mainExe}, entries...)...)) })
	}
	reject(t, makeZip(t, dir(bundle)))
}

func TestRejectLinks(t *testing.T) {
	x, y := contents+"x", contents+"y"
	for _, target := range []string{"", "..", ".", "../", "../../Avora.app/Contents/MacOS/Avora", "/etc/passwd", "../../other",
		`MacOS\Avora`, "MacOS/avora", "MacOS/Avora\x00", "MacOS/Avora/child",
		"MacOS//Avora", "MacOS/./Avora", "MacOS/../MacOS", "missing", "x", "x/y", "../Contents",
		strings.Repeat("a", maxName+1),
	} {
		t.Run(fmt.Sprintf("%q", target), func(t *testing.T) { reject(t, makeZip(t, mainExe, link(x, target))) })
	}
	for name, entries := range map[string][]member{
		"mutual":                 {link(x, "y"), link(y, "x")},
		"prefix loop":            {link(x, "y/test"), link(y, "x")},
		"sibling directory loop": {link(x+"/toY", "../y"), link(y+"/toX", "../x")},
		"intermediate missing":   {link(x, "y/Avora"), link(y, "NoSuch")},
		"case in alias":          {link(x, "y/avora"), link(y, "MacOS")},
		"link then parent":       {link(x, "y/../../outside"), link(y, "MacOS")},
	} {
		t.Run(name, func(t *testing.T) { reject(t, makeZip(t, append([]member{mainExe}, entries...)...)) })
	}
	chain := []member{mainExe, link(x+"0", "MacOS/Avora")}
	for i := 1; i <= maxHops; i++ {
		chain = append(chain, link(fmt.Sprintf("%s%d", x, i), fmt.Sprintf("x%d", i-1)))
	}
	reject(t, makeZip(t, chain...))
}

func TestPrivateStaging(t *testing.T) {
	a, d := staging(t, makeZip(t, mainExe))
	if err := os.Chmod(d, 0755); err != nil {
		t.Fatal(err)
	}
	if err := extractFile(a, d); err == nil {
		t.Fatal("public destination")
	}
	if err := os.Chmod(d, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(d, d+"-link"); err != nil {
		t.Fatal(err)
	}
	if extractFile(a, d+"-link/") == nil || extractFile(a, d+"-link/.") == nil {
		t.Fatal("followed symlink")
	}
	if err := os.Symlink(a, filepath.Join(d, bundle)); err != nil {
		t.Fatal(err)
	}
	if err := extractFile(a, d); err == nil {
		t.Fatal("accepted nonempty destination")
	}
	if p, err := os.Readlink(filepath.Join(d, bundle)); err != nil || p != a {
		t.Fatal("removed preexisting symlink")
	}
}
