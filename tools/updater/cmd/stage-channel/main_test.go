package main

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sigstore/sigstore/pkg/signature"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type envelope interface {
	Sign(signature.Signer) (*metadata.Signature, error)
	ToBytes(bool) ([]byte, error)
}

func TestPrepareAndVerify(t *testing.T) {
	root := metadata.Root(time.Now().Add(365 * 24 * time.Hour))
	root.Signed.ConsistentSnapshot = true
	signers := map[string]signature.Signer{}
	for _, role := range metadata.TOP_LEVEL_ROLE_NAMES {
		pub, priv, e := ed25519.GenerateKey(rand.Reader)
		must(t, e)
		key, e := metadata.KeyFromPublicKey(pub)
		must(t, e)
		must(t, root.Signed.AddKey(key, role))
		signers[role], e = signature.LoadSigner(priv, crypto.Hash(0))
		must(t, e)
	}
	_, e := root.Sign(signers["root"])
	must(t, e)
	public, e := root.ToBytes(false)
	must(t, e)
	for _, scenario := range []string{"versioned", "withdraw", "changed", "wrong-role", "tamper"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			epoch := time.Now().UTC().Truncate(time.Second)
			file := "v2.10.0/avora-cli-2.10.0-linux-arm64.tar.gz"
			raw := []byte(`[{"target":"` + file + `"}]`)
			files := map[string]*metadata.TargetFiles{}
			if scenario == "withdraw" {
				raw = []byte("[]")
			} else {
				files[file], e = metadata.TargetFile().FromBytes(file, []byte("package"), "sha256")
				must(t, e)
			}
			files[stable], e = metadata.TargetFile().FromBytes(stable, raw, "sha256")
			must(t, e)
			table, e := json.Marshal(files)
			must(t, e)
			must(t, put(filepath.Join(dir, "targets.unsigned.json"), table))
			if scenario == "tamper" {
				raw = []byte("[]")
			}
			must(t, put(filepath.Join(dir, stable), raw))
			step := func() (string, error) { return advance(public, dir, 11, epoch) }
			for _, r := range []string{"targets", "snapshot", "timestamp"} {
				next, e := step()
				if (r == "targets" && scenario == "tamper") || (r == "snapshot" && (scenario == "wrong-role" || scenario == "changed")) {
					if e == nil {
						t.Fatal("invalid promotion succeeded")
					}
					return
				}
				must(t, e)
				if next != r {
					t.Fatal(next)
				}
				request := filepath.Join(dir, r+".request.json")
				var env envelope
				switch r {
				case "targets":
					obj, e := metadata.Targets().FromFile(request)
					must(t, e)
					if scenario == "changed" {
						obj.Signed.Version++
					}
					env = obj
				case "snapshot":
					env, e = metadata.Snapshot().FromFile(request)
				case "timestamp":
					env, e = metadata.Timestamp().FromFile(request)
				}
				must(t, e)
				signer := signers[r]
				if r == "targets" && scenario == "wrong-role" {
					signer = signers["timestamp"]
				}
				_, e = env.Sign(signer)
				must(t, e)
				result, e := env.ToBytes(false)
				must(t, e)
				must(t, put(filepath.Join(dir, r+".signed.json"), result))
			}
			for range 2 {
				next, e := step()
				must(t, e)
				if next != "verified" {
					t.Fatal(next)
				}
			}
			for _, name := range []string{"immutable/metadata/11.targets.json", "immutable/metadata/11.snapshot.json", "publish-last/metadata/timestamp.json"} {
				_, e := os.Stat(filepath.Join(dir, name))
				must(t, e)
			}
			if _, e = advance(public, dir, 12, epoch); e == nil {
				t.Fatal("reused signed envelope")
			}
		})
	}
}
