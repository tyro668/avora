package windowsinstall

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// Limit the work done even on a correctly signed but mispackaged release.
const (
	maxEntries = 4096
	maxFile    = 512 << 20
	maxTree    = 2 << 30
)

// Packaging uses ASCII, slash-separated names. Reject NT aliases (including
// short names), devices, streams and ambiguous names even on non-Windows CI.
func validName(name string) bool {
	if !fs.ValidPath(name) || name == "." || len(name) > 210 || strings.Count(name, "/") > 24 {
		return false
	}
	for _, c := range name {
		if c < ' ' || c > '~' || strings.ContainsRune(`\:*?"<>|~`, c) {
			return false
		}
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.TrimRight(part, " .") != part {
			return false
		}
		base, _, _ := strings.Cut(part, ".")
		base = strings.ToUpper(strings.TrimRight(base, " "))
		switch base {
		case "NUL", "CON", "PRN", "AUX", "CLOCK$", "CONIN$", "CONOUT$":
			return false
		}
		if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9' {
			return false
		}
	}
	return true
}

// Track implicit directories too: Data/x + data/y and a + a/b both collide.
type names map[string]string

func (seen names) add(name string, dir bool) bool {
	if !validName(name) {
		return false
	}
	for {
		fold := strings.ToLower(name)
		entry := name
		if dir {
			entry += "/"
		}
		if prev, ok := seen[fold]; ok {
			return dir && prev == entry
		}
		seen[fold] = entry
		name, dir = path.Dir(name), true
		if name == "." {
			return true
		}
	}
}

func checkArchive(reader io.ReaderAt, size int64) (map[string]*zip.File, int64, error) {
	// The official packager emits a single disk with no archive comment or
	// ZIP64. Bound the central directory before archive/zip allocates entries.
	var end [22]byte
	if size < int64(len(end)) || size > maxFile {
		return nil, 0, errPackage
	}
	offset := size - int64(len(end))
	if _, err := reader.ReadAt(end[:], offset); err != nil {
		return nil, 0, errPackage
	}
	le := binary.LittleEndian
	count := le.Uint16(end[10:])
	length := le.Uint32(end[12:])
	if string(end[:4]) != "PK\x05\x06" || le.Uint32(end[4:]) != 0 || le.Uint16(end[20:]) != 0 ||
		count == 0 || count > maxEntries || le.Uint16(end[8:]) != count || length > 2<<20 || int64(le.Uint32(end[16:]))+int64(length) != offset {
		return nil, 0, errPackage
	}
	z, err := zip.NewReader(reader, size)
	if err != nil || len(z.File) != int(count) {
		return nil, 0, errPackage
	}
	seen := names{}
	index := make(map[string]*zip.File)
	var total int64
	for _, f := range z.File {
		// Windows PowerShell Compress-Archive can use backslash separators.
		name := strings.ReplaceAll(f.Name, `\`, "/")
		dir := strings.HasSuffix(name, "/")
		name = strings.TrimSuffix(name, "/")
		mode := f.Mode()
		if index[name] != nil || !seen.add(name, dir) || f.Flags&1 != 0 || f.ExternalAttrs&0x400 != 0 ||
			(mode.Type() != 0 && mode.Type() != fs.ModeDir) || mode.IsDir() != dir ||
			(f.Method != zip.Deflate && f.Method != zip.Store) || (dir && f.UncompressedSize64 != 0) ||
			f.UncompressedSize64 > maxFile || f.CompressedSize64 > uint64(size) ||
			f.UncompressedSize64 > 512*f.CompressedSize64+(1<<20) {
			return nil, 0, errPackage
		}
		total += int64(f.UncompressedSize64)
		if total > maxTree {
			return nil, 0, errPackage
		}
		index[name] = f
	}
	return index, total, nil
}

// Hash exactly the bytes written. The extra read verifies EOF and ZIP CRC.
func digest(src io.Reader, dst io.Writer, size int64) (string, error) {
	if size < 0 || size > maxTree {
		return "", errPackage
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, size+1))
	if err != nil || n != size {
		return "", errPackage
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writeFile(root *os.Root, name string, src io.Reader, size int64, expected string) error {
	if !validName(name) {
		return errPackage
	}
	if err := root.MkdirAll(path.Dir(name), 0700); err != nil {
		return err
	}
	out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	sum, err := digest(src, out, size)
	if err == nil && sum != expected {
		err = errPackage
	}
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}
