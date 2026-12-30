//go:build darwin || linux

package macarchive

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"testing"
)

func TestArchiveBoundaries(t *testing.T) {
	data := makeZip(t, mainExe)
	a, d := staging(t, data)
	if err := os.Truncate(a, maxArchive+1); err != nil {
		t.Fatal(err)
	}
	if err := extractFile(a, d); err == nil {
		t.Fatal("oversize zip")
	}
	reject(t, nil)
	reject(t, makeZip(t))
	reject(t, append(bytes.Clone(data), 0))
	reject(t, data[:len(data)-1])
	reject(t, append([]byte("preamble"), data...))
	le := binary.LittleEndian
	cd := bytes.Index(data, []byte("PK\x01\x02"))
	end := len(data) - 22
	dd := cd - 16
	for name, edit := range map[string]func([]byte){
		"too many entries":  func(b []byte) { le.PutUint16(b[end+8:], maxEntries+1); le.PutUint16(b[end+10:], maxEntries+1) },
		"disk":              func(b []byte) { b[end+4] = 1 },
		"local name":        func(b []byte) { b[30] = '/' },
		"local method":      func(b []byte) { b[8] = 0 },
		"encrypted":         func(b []byte) { b[6] |= 1; b[cd+8] |= 1 },
		"method":            func(b []byte) { b[8] = 99; b[cd+10] = 99 },
		"creator":           func(b []byte) { b[cd+5] = 0 },
		"unknown type":      func(b []byte) { b[cd+41] = 0xf0 },
		"overlap":           func(b []byte) { b[cd+42] = 3 },
		"descriptor":        func(b []byte) { b[dd+8]++ },
		"CRC":               func(b []byte) { b[dd+4]++; b[cd+16]++ },
		"short body":        func(b []byte) { b[dd+12]++; b[cd+24]++ },
		"long body":         func(b []byte) { b[dd+12]--; b[cd+24]-- },
		"compression limit": func(b []byte) { le.PutUint32(b[dd+12:], 1<<28); le.PutUint32(b[cd+24:], 1<<28) },
	} {
		t.Run(name, func(t *testing.T) { b := bytes.Clone(data); edit(b); reject(t, b) })
	}
}

func TestAggregateLimit(t *testing.T) {
	// Check the preflight without allocating a GiB or decompressing a bomb.
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	const packed = 1 << 20
	for _, name := range []string{contents + "a", contents + "b"} {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, UncompressedSize64: maxTotal / 2, CompressedSize64: packed}
		h.SetMode(0644)
		w, err := z.CreateRaw(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(make([]byte, packed)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	if _, err := readZip(bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	cd := bytes.Index(data, []byte("PK\x01\x02"))
	data[22]++
	data[cd+24]++
	if _, err := readZip(bytes.NewReader(data), int64(len(data))); err == nil {
		t.Fatal("accepted over-limit aggregate")
	}
}

func TestCleanupLateCorruption(t *testing.T) {
	data := makeZip(t, mainExe, file(contents+"last"))
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	offset, err := z.File[1].DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	data[offset] ^= 0xff
	reject(t, data)
}
