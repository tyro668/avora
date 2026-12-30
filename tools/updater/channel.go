package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/theupdateframework/go-tuf/v2/metadata"
	"github.com/theupdateframework/go-tuf/v2/metadata/config"
	"github.com/theupdateframework/go-tuf/v2/metadata/updater"
)

// No auth headers, ambient repository tokens or redirects on metadata requests.
type metadataClient struct{ client *http.Client }

func (f metadataClient) DownloadFile(s string, max int64, _ time.Duration) ([]byte, error) {
	return f.DownloadFileContext(context.Background(), s, max)
}
func (f metadataClient) DownloadFileContext(ctx context.Context, s string, max int64) ([]byte, error) {
	if !strings.HasPrefix(s, base) || max < 0 || max > 5<<20 {
		return nil, untrusted
	}
	req, e := http.NewRequestWithContext(ctx, "GET", s, nil)
	if e != nil {
		return nil, untrusted
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, e := f.client.Do(req)
	if e != nil {
		return nil, offline
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, &metadata.ErrDownloadHTTP{URL: s, StatusCode: resp.StatusCode}
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if e != nil {
		return nil, offline
	}
	if int64(len(b)) > max {
		return nil, untrusted
	}
	return b, nil
}

// A fresh updater is required at each authorization boundary. Keep TUF's
// persisted timestamp/snapshot versions and rotated roots across invocations.
func lookup(ctx context.Context, dir string, i identity) (*candidate, error) {
	root, e := trust.ReadFile("trust/root.json")
	if e != nil || official != "yes" || semver(version) < 0 {
		return nil, disabled
	}
	cfg, e := config.New(base+"metadata", root)
	if e != nil {
		return nil, untrusted
	}
	cfg.RemoteTargetsURL = base + "targets"
	cfg.Fetcher = metadataClient{&http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	return refresh(ctx, cfg, dir, i)
}
func refresh(parent context.Context, cfg *config.UpdaterConfig, dir string, i identity) (*candidate, error) {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	cfg.LocalMetadataDir = filepath.Join(dir, "metadata")
	cfg.LocalTargetsDir = filepath.Join(dir, "targets")
	u, e := updater.NewContext(ctx, cfg)
	if e != nil {
		return nil, untrusted
	}
	if e = u.RefreshContext(ctx); e != nil {
		if errors.Is(e, offline) || ctx.Err() != nil {
			return nil, offline
		}
		return nil, untrusted
	}
	file, e := u.GetTargetInfoContext(ctx, stable)
	if e != nil || file.Length <= 0 || file.Length > maxChannel || len(file.Hashes["sha256"]) != 32 {
		return nil, untrusted
	}
	_, b, e := u.DownloadTargetContext(ctx, file, filepath.Join(cfg.LocalTargetsDir, "stable.json"), "")
	if e != nil {
		return nil, untrusted
	}
	var rules []rule
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&rules) != nil || rules == nil || d.Decode(new(any)) != io.EOF {
		return nil, untrusted
	}
	var found *candidate
	seen := false
	for _, r := range rules {
		if !r.matches(i) {
			continue
		}
		if seen {
			return nil, untrusted
		}
		seen = true
		if semver(r.Version) < 0 || semver(i.current) < 0 {
			return nil, untrusted
		}
		if semver(r.Version) <= semver(i.current) {
			continue
		}
		if !r.allowed(i) {
			return nil, untrusted
		}
		target, e := u.GetTargetInfoContext(ctx, r.Target)
		if e != nil {
			return nil, untrusted
		}
		found, e = bind(r, target.Length, target.Hashes["sha256"])
		if e != nil {
			return nil, e
		}
		// Never accept another digest for an already observed version, or move
		// an installation back when a stale release finishes late.
		path := filepath.Join(dir, "high-water-"+i.distribution+".json")
		if data, e := os.ReadFile(path); e == nil {
			var high candidate
			if json.Unmarshal(data, &high) != nil || semver(high.Version) > semver(found.Version) || (high.Version == found.Version && (high.SHA256 != found.SHA256 || high.Target != found.Target)) {
				return nil, untrusted
			}
		} else if !os.IsNotExist(e) {
			return nil, ioFailure
		}
		data, _ := json.Marshal(found)
		if atomicWrite(path, data) != nil {
			return nil, ioFailure
		}
	}
	return found, nil
}
