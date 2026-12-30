package main

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sigstore/sigstore/pkg/signature"
	"github.com/theupdateframework/go-tuf/v2/metadata"
	"github.com/theupdateframework/go-tuf/v2/metadata/config"
)

func example() rule {
	return rule{Schema: 2, Channel: "stable", Version: "2.10.0", Tag: "v2.10.0", Product: "cli", Platform: "linux-arm64", Distribution: "user-cli", MinFrom: "2.1.0", MinUpdater: 1, Migration: "compatible", InstallMode: "user-cli", Target: "v2.10.0/avora-cli-2.10.0-linux-arm64.tar.gz", Notes: map[string]string{"zh": "测试", "en": "test"}}
}

var testIdentity = identity{"2.9.0", "cli", "linux-arm64", "user-cli", "1"}

func TestRouting(t *testing.T) {
	if !example().allowed(testIdentity) || semver("2.10.0") <= semver("2.9.0") {
		t.Fatal("valid upgrade denied")
	}
	for _, v := range []string{"2.1", "02.1.0", "2.2.0+build", "v2.2.0", "2.2.0-rc", "2.2.65536"} {
		if semver(v) != -1 {
			t.Fatal(v)
		}
	}
	for _, change := range []func(*rule){func(r *rule) { r.Tag = "build" }, func(r *rule) { r.Migration = "irreversible" }, func(r *rule) { r.Product = "desktop" }, func(r *rule) { r.Platform = "linux-amd64" }, func(r *rule) { r.Target = "../other" }, func(r *rule) { r.Target = "https://invalid.example" }, func(r *rule) { r.MinFrom = "2.9.1" }, func(r *rule) { r.MinUpdater = 2 }} {
		r := example()
		change(&r)
		if r.allowed(testIdentity) {
			t.Fatal(r)
		}
	}
}
func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

type signable interface {
	Sign(signature.Signer) (*metadata.Signature, error)
	ToBytes(bool) ([]byte, error)
}

// A real ephemeral TUF repository. Test keys are generated in memory for
// each test, never written or available to a non-test binary.
type publishFunc func(int64, []rule, []byte, time.Time)

// Route the actual production metadata fetcher into the test repository.
// No runtime URL override, no public network and no unversioned fallback.
type fixtureTransport struct{ local *url.URL }

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !strings.HasPrefix(r.URL.String(), base) || r.Header.Get("Cache-Control") != "no-cache" {
		return nil, untrusted
	}
	req := r.Clone(r.Context())
	req.Host = f.local.Host
	req.URL.Scheme, req.URL.Host = f.local.Scheme, f.local.Host
	req.URL.Path = "/" + strings.TrimPrefix(r.URL.String(), base)
	return http.DefaultTransport.RoundTrip(req)
}

func ephemeralChannel(t *testing.T, i identity, target string) (string, publishFunc, func() (*candidate, error)) {
	expiry := time.Now().Add(time.Hour)
	root := metadata.Root(expiry)
	root.Signed.ConsistentSnapshot = true
	signers := map[string]signature.Signer{}
	for _, role := range []string{"root", "targets", "timestamp", "snapshot"} {
		pub, priv, e := ed25519.GenerateKey(rand.Reader)
		must(t, e)
		key, e := metadata.KeyFromPublicKey(pub)
		must(t, e)
		must(t, root.Signed.AddKey(key, role))
		signers[role], e = signature.LoadSigner(priv, crypto.Hash(0))
		must(t, e)
	}
	sign := func(name string, m signable) []byte {
		_, e := m.Sign(signers[name])
		must(t, e)
		data, e := m.ToBytes(false)
		must(t, e)
		return data
	}
	initial := sign("root", root)
	dir := t.TempDir()
	repo := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(repo, "targets/channels"), 0700))
	must(t, os.MkdirAll(filepath.Join(repo, "metadata"), 0700))
	server := httptest.NewServer(http.FileServer(http.Dir(repo)))
	t.Cleanup(server.Close)
	endpoint, e := url.Parse(server.URL)
	must(t, e)
	publish := func(n int64, rules []rule, pkg []byte, expires time.Time) {
		tg := metadata.Targets(expiry)
		ss := metadata.Snapshot(expiry)
		ts := metadata.Timestamp(expires)
		tg.Signed.Version = n
		ss.Signed.Version = n
		ts.Signed.Version = n
		ss.Signed.Meta["targets.json"] = metadata.MetaFile(n)
		ts.Signed.Meta["snapshot.json"] = metadata.MetaFile(n)
		raw, e := json.Marshal(rules)
		must(t, e)
		must(t, os.WriteFile(filepath.Join(repo, "targets", "channels", fmt.Sprintf("%x.stable.json", sha256.Sum256(raw))), raw, 0600))
		for path, b := range map[string][]byte{stable: raw, target: pkg} {
			tg.Signed.Targets[path], e = metadata.TargetFile().FromBytes(path, b, "sha256")
			must(t, e)
		}
		for name, data := range map[string][]byte{"targets": sign("targets", tg), "snapshot": sign("snapshot", ss), "timestamp": sign("timestamp", ts)} {
			if name != "timestamp" {
				name = fmt.Sprintf("%d.%s", n, name)
			}
			must(t, os.WriteFile(filepath.Join(repo, "metadata", name+".json"), data, 0600))
		}
	}
	fetch := func() (*candidate, error) {
		cfg, e := config.New(base+"metadata", initial)
		must(t, e)
		cfg.RemoteTargetsURL = base + "targets"
		cfg.Fetcher = metadataClient{client: &http.Client{Transport: fixtureTransport{endpoint}}}
		return refresh(context.Background(), cfg, dir, i)
	}
	return repo, publish, fetch
}
func TestSignedChannel(t *testing.T) {
	expiry := time.Now().Add(time.Hour)
	repo, publish, fetch := ephemeralChannel(t, testIdentity, example().Target)
	ruleSet := []rule{example()}
	pkg := []byte("package")
	publish(1, ruleSet, pkg, expiry)
	c, e := fetch()
	must(t, e)
	if c == nil || c.Length != 7 || c.SHA256 != fmt.Sprintf("%x", sha256.Sum256(pkg)) {
		t.Fatal("target not bound")
	}
	_, e = fetch()
	must(t, e)
	channels, e := filepath.Glob(filepath.Join(repo, "targets/channels/*.stable.json"))
	must(t, e)
	if len(channels) != 1 {
		t.Fatal(channels)
	}
	must(t, os.WriteFile(channels[0], []byte("[]"), 0600))
	if _, e = fetch(); e == nil {
		t.Fatal("tampered channel accepted")
	}
	publish(2, []rule{}, pkg, expiry)
	c, e = fetch()
	must(t, e)
	if c != nil {
		t.Fatal("withdrawal lost")
	}
	publish(1, ruleSet, pkg, expiry)
	if _, e = fetch(); e == nil {
		t.Fatal("metadata rollback accepted")
	}
	publish(3, ruleSet, []byte("replaced"), expiry)
	if _, e = fetch(); e == nil {
		t.Fatal("same-version change accepted")
	}
	publish(4, ruleSet, pkg, time.Now().Add(-time.Hour))
	if _, e = fetch(); e == nil {
		t.Fatal("expired timestamp accepted")
	}
}
func TestResume(t *testing.T) {
	b := []byte("verified")
	sum := sha256.Sum256(b)
	c, e := bind(example(), int64(len(b)), sum[:])
	must(t, e)
	dir := t.TempDir()
	out := filepath.Join(dir, c.SHA256+".gz")
	must(t, os.WriteFile(out+".part", b[:3], 0600))
	must(t, os.WriteFile(out+".etag", []byte(`"same"`), 0600))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=3-" || r.Header.Get("If-Range") != `"same"` {
			t.Error("resume")
		}
		w.Header().Set("ETag", `"same"`)
		w.Header().Set("Content-Range", "bytes 3-7/8")
		w.WriteHeader(206)
		w.Write(b[3:])
	}))
	defer server.Close()
	c.URL = server.URL
	p, e := download(context.Background(), c, dir)
	must(t, e)
	if !verified(p, c) {
		t.Fatal("bad download")
	}
}
func TestNonInteractive(t *testing.T) {
	c := &candidate{rule: example()}
	for _, o := range []options{{machine: true}, {machine: true, yes: true}, {machine: true, service: true}, {machine: true, to: c.Version}} {
		if authorize(o, c) != "confirmation_required" {
			t.Fatal(o)
		}
	}
	if authorize(options{yes: true, to: c.Version}, c) != "" {
		t.Fatal("explicit consent ignored")
	}
}
