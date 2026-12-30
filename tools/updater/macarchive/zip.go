//go:build darwin || linux

package macarchive

import (
	"archive/zip"
	"encoding/binary"
	"hash/crc32"
	"io"
	"io/fs"
	"strings"
)

const (
	maxArchive = 512 << 20
	maxTotal   = 1 << 30
	maxEntries = 8192
	maxCentral = 2 << 20
	maxName    = 768
	maxLinks   = 1024
)

// ditto --norsrc emits a single-disk ZIP, not a self-extractor. Bound the
// central directory *before* archive/zip allocates objects for its records.
func readZip(r io.ReaderAt, size int64) ([]*zip.File, error) {
	var end [22]byte
	if size < int64(len(end)) || size > maxArchive {
		return nil, errInvalid
	}
	at := size - int64(len(end))
	if _, err := r.ReadAt(end[:], at); err != nil {
		return nil, errInvalid
	}
	le := binary.LittleEndian
	count := le.Uint16(end[10:])
	length := le.Uint32(end[12:])
	start := int64(le.Uint32(end[16:]))
	if string(end[:4]) != "PK\x05\x06" || le.Uint32(end[4:]) != 0 || le.Uint16(end[20:]) != 0 ||
		count == 0 || count > maxEntries || count != le.Uint16(end[8:]) ||
		length > maxCentral || start+int64(length) != at {
		return nil, errInvalid
	}
	// archive/zip also probes for a ZIP64 locator at directory size 0xffff.
	if length == 0xffff {
		var magic [4]byte
		if _, err := r.ReadAt(magic[:], at-20); err != nil || string(magic[:]) == "PK\x06\x07" {
			return nil, errInvalid
		}
	}
	z, err := zip.NewReader(r, size)
	if err != nil || len(z.File) != int(count) {
		return nil, errInvalid
	}
	var offset, records int64
	var total uint64
	for _, f := range z.File {
		if !validHeader(f) || f.UncompressedSize64 > maxTotal-total || f.CompressedSize64 > uint64(size) {
			return nil, errInvalid
		}
		total += f.UncompressedSize64
		records += int64(46 + len(f.Name) + len(f.Extra) + len(f.Comment))
		offset, err = localEnd(r, f, offset)
		if err != nil || offset > start {
			return nil, errInvalid
		}
	}
	if offset != start || records != int64(length) {
		return nil, errInvalid
	}
	return z.File, nil
}

func validHeader(f *zip.File) bool {
	// Only Unix/macOS external attributes describe the file types we expect.
	system := f.CreatorVersion >> 8
	if (system != 3 && system != 19) || len(f.Name) > maxName || !validExtra(f.Extra) ||
		f.Flags & ^uint16(0x080e) != 0 || (f.Method != zip.Store && f.Method != zip.Deflate) ||
		(f.Method == zip.Store && f.UncompressedSize64 != f.CompressedSize64) ||
		f.UncompressedSize64 > maxTotal || f.CompressedSize64 > maxArchive ||
		f.UncompressedSize64 > 512*f.CompressedSize64+(1<<20) {
		return false
	}
	// Check the raw type: FileHeader.Mode treats unknown types as regular
	// files and infers a directory from the name even for a conflicting type.
	mode := f.ExternalAttrs >> 16
	if mode&07000 != 0 {
		return false
	}
	dir := strings.HasSuffix(f.Name, "/")
	switch mode & 0170000 {
	case 0040000:
		return dir && f.CompressedSize64 == 0 && f.UncompressedSize64 == 0 && f.CRC32 == 0
	case 0100000:
		return !dir && f.Mode().IsRegular()
	case 0120000:
		return !dir && f.Mode().Type() == fs.ModeSymlink && f.UncompressedSize64 > 0 && f.UncompressedSize64 <= maxName
	}
	return false
}

// Never apply extra metadata. Reject alternate path interpretations and ZIP64.
func validExtra(extra []byte) bool {
	for len(extra) != 0 {
		if len(extra) < 4 {
			return false
		}
		tag := binary.LittleEndian.Uint16(extra)
		n := int(binary.LittleEndian.Uint16(extra[2:])) + 4
		if n > len(extra) || tag == 0x7075 || tag == 0x0001 {
			return false
		}
		extra = extra[n:]
	}
	return true
}

// Local records must agree with the central index and occupy consecutive,
// non-overlapping spans. DataOffset alone doesn't validate the local name.
func localEnd(r io.ReaderAt, f *zip.File, offset int64) (int64, error) {
	var header [30]byte
	if _, err := r.ReadAt(header[:], offset); err != nil {
		return 0, errInvalid
	}
	le := binary.LittleEndian
	n := int(le.Uint16(header[26:]))
	x := int(le.Uint16(header[28:]))
	if string(header[:4]) != "PK\x03\x04" || n != len(f.Name) || x > 4096 ||
		le.Uint16(header[6:]) != f.Flags || le.Uint16(header[8:]) != f.Method {
		return 0, errInvalid
	}
	buf := make([]byte, n+x)
	if _, err := r.ReadAt(buf, offset+30); err != nil || string(buf[:n]) != f.Name || !validExtra(buf[n:]) {
		return 0, errInvalid
	}
	body, err := f.DataOffset()
	if err != nil || body != offset+30+int64(n+x) {
		return 0, errInvalid
	}
	end := body + int64(f.CompressedSize64)
	matches := func(b []byte) bool {
		return le.Uint32(b) == f.CRC32 && le.Uint32(b[4:]) == f.CompressedSize && le.Uint32(b[8:]) == f.UncompressedSize
	}
	if f.Flags&8 == 0 {
		if !matches(header[14:]) {
			return 0, errInvalid
		}
		return end, nil
	}
	// Streaming writers append a data descriptor, with or without its magic.
	var descriptor [16]byte
	if _, err := r.ReadAt(descriptor[:], end); err != nil {
		return 0, errInvalid
	}
	if string(descriptor[:4]) == "PK\x07\x08" && matches(descriptor[4:]) {
		return end + 16, nil
	}
	if matches(descriptor[:]) {
		return end + 12, nil
	}
	return 0, errInvalid
}

// Verify even a zero CRC and read through EOF. Each entry is inflated once,
// with an independent bound, after checking the aggregate declared size.
func copyEntry(dst io.Writer, f *zip.File) error {
	in, err := f.Open()
	if err != nil {
		return errInvalid
	}
	h := crc32.NewIEEE()
	size := int64(f.UncompressedSize64)
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(in, size+1))
	closeErr := in.Close()
	if err != nil || closeErr != nil || n != size || h.Sum32() != f.CRC32 {
		return errInvalid
	}
	return nil
}
