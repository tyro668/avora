package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var downloads = &http.Client{
	Timeout: 12 * time.Minute,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || req.URL.Scheme != "https" || req.URL.User != nil {
			return untrusted
		}
		switch req.URL.Host {
		case "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			return nil
		}
		return untrusted
	},
}

func atomicWrite(file string, data []byte) error {
	dir := filepath.Dir(file)
	f, err := os.CreateTemp(dir, ".stage-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), file); err != nil {
		return err
	}
	return syncDir(dir)
}
func verified(path string, c *candidate) bool {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !os.SameFile(fi, st) || !st.Mode().IsRegular() || st.Size() != c.Length {
		return false
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, c.Length+1))
	return e == nil && n == c.Length && hex.EncodeToString(h.Sum(nil)) == c.SHA256
}
func etag(s string) bool {
	return len(s) > 2 && len(s) < 256 && strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) && !strings.ContainsAny(s, "\r\n")
}
func download(ctx context.Context, c *candidate, dir string) (string, error) {
	ext := filepath.Ext(c.Target)
	out := filepath.Join(dir, c.SHA256+ext)
	if verified(out, c) {
		return out, nil
	}
	if !spaceAvailable(dir, uint64(c.Length)) {
		return "", ioFailure
	}
	partial, tag := out+".part", out+".etag"
	old, _ := os.ReadFile(tag)
	var offset int64
	if fi, err := os.Lstat(partial); err == nil && fi.Mode().IsRegular() && fi.Size() < c.Length && etag(string(old)) {
		offset = fi.Size()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.URL, nil)
	if err != nil {
		return "", untrusted
	}
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
		req.Header.Set("If-Range", string(old))
	}
	resp, e := downloads.Do(req)
	if e != nil {
		return "", offline
	}
	defer resp.Body.Close()
	flags := os.O_WRONLY | os.O_CREATE
	switch resp.StatusCode {
	case 200:
		offset = 0
		flags |= os.O_EXCL
		os.Remove(partial)
		os.Remove(tag)
	case 206:
		if offset == 0 || resp.Header.Get("ETag") != string(old) || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", offset, c.Length-1, c.Length) {
			os.Remove(tag)
			return "", untrusted
		}
		flags |= os.O_APPEND
	default:
		return "", offline
	}
	if resp.ContentLength >= 0 && resp.ContentLength != c.Length-offset {
		return "", untrusted
	}
	f, e := os.OpenFile(partial, flags, 0600)
	if e != nil {
		return "", ioFailure
	}
	if s := resp.Header.Get("ETag"); etag(s) {
		_ = atomicWrite(tag, []byte(s))
	}
	n, e := io.Copy(f, io.LimitReader(resp.Body, c.Length-offset+1))
	if e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); ce != nil || e != nil || n < c.Length-offset {
		return "", ioFailure
	}
	os.Remove(tag)
	if !verified(partial, c) {
		os.Remove(partial)
		return "", untrusted
	}
	if os.Rename(partial, out) != nil || syncDir(dir) != nil {
		return "", ioFailure
	}
	return out, nil
}
