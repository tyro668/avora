package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"os"
)

// These are link-time settings, never read from the route or local preferences.
var macPublicKey, macMode string

func macKey(encoded string) ed25519.PublicKey {
	key, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(key) != ed25519.PublicKeySize || base64.StdEncoding.EncodeToString(key) != encoded || bytes.Equal(key, make([]byte, ed25519.PublicKeySize)) {
		return nil
	}
	return key
}

func signedArchive(path string, c *candidate, encoded string) bool {
	f, err := openMacZip(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return authenticatedZip(f, c, encoded) != nil
}

// Keep the same file open for signature checks and macOS download metadata.
func openMacZip(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, untrusted
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !os.SameFile(info, st) || !st.Mode().IsRegular() || st.Size() > maxPackage {
		f.Close()
		return nil, untrusted
	}
	return f, nil
}

// Hand the extractor the same immutable bytes we verified.
func authenticatedZip(f *os.File, c *candidate, encoded string) []byte {
	key := macKey(encoded)
	if key == nil || c.Distribution != "adhoc" || c.Length <= 0 || c.Length > maxPackage {
		return nil
	}
	sig, err := base64.StdEncoding.Strict().DecodeString(c.Signature)
	if err != nil || len(sig) != ed25519.SignatureSize || base64.StdEncoding.EncodeToString(sig) != c.Signature {
		return nil
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != c.Length {
		return nil
	}
	// Standard Ed25519 (not Ed25519ph) signs the release bytes verbatim.
	zip := make([]byte, c.Length)
	if _, err = io.ReadFull(f, zip); err != nil {
		return nil
	}
	if n, err := f.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		return nil
	}
	digest := sha256.Sum256(zip)
	if hex.EncodeToString(digest[:]) != c.SHA256 || !ed25519.Verify(key, zip, sig) {
		return nil
	}
	return zip
}
