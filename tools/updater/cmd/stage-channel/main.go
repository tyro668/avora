// Command stage-channel runs offline in the protected promotion environment.
// It never reads private keys, invokes a signer, or writes to a remote ref.
// Each invocation validates the previous role's externally signed envelope
// before preparing the next role. The caller pins the independently approved
// public root, UTC ceremony time and a new metadata version under its lock.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/theupdateframework/go-tuf/v2/metadata"
	"github.com/theupdateframework/go-tuf/v2/metadata/trustedmetadata"
)

const stable = "channels/stable.json"

var invalid = errors.New("invalid promotion input")
var asset = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+/(Avora-|avora-cli-)[A-Za-z0-9.-]+$`)

// Re-running a step is safe; changing an existing artifact is not.
func put(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		prev, e := os.ReadFile(path)
		if e == nil && bytes.Equal(prev, b) {
			return nil
		}
		return invalid
	}
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func bind(version int64, b []byte) *metadata.MetaFiles {
	digest := sha256.Sum256(b)
	return &metadata.MetaFiles{Version: version, Length: int64(len(b)), Hashes: metadata.Hashes{"sha256": digest[:]}}
}

func signed[T metadata.Roles](dir, role string, root *metadata.Metadata[metadata.RootType], draft *metadata.Metadata[T]) ([]byte, error) {
	raw, e := draft.ToBytes(false)
	if e != nil {
		return nil, e
	}
	if e = put(filepath.Join(dir, role+".request.json"), raw); e != nil {
		return nil, e
	}
	b, e := os.ReadFile(filepath.Join(dir, role+".signed.json"))
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	actual, e := new(metadata.Metadata[T]).FromBytes(b)
	if e != nil {
		return nil, e
	}
	if e = root.VerifyDelegate(role, actual); e != nil {
		return nil, e
	}
	// Verify the signed content against a reconstruction from the approved
	// inputs, not against a second envelope supplied by the signer.
	got, e := json.Marshal(actual.Signed)
	if e != nil {
		return nil, e
	}
	want, e := json.Marshal(draft.Signed)
	if e != nil || !bytes.Equal(got, want) {
		return nil, invalid
	}
	return b, nil
}

func loadTargets(dir string, role *metadata.Metadata[metadata.TargetsType]) ([]byte, error) {
	table, e := os.ReadFile(filepath.Join(dir, "targets.unsigned.json"))
	if e != nil {
		return nil, e
	}
	if json.Unmarshal(table, &role.Signed.Targets) != nil {
		return nil, invalid
	}
	raw, e := os.ReadFile(filepath.Join(dir, stable))
	if e != nil {
		return nil, e
	}
	var routes []struct {
		Target string `json:"target"`
	}
	if len(raw) > 96<<10 || json.Unmarshal(raw, &routes) != nil || routes == nil {
		return nil, invalid
	}
	required := map[string]bool{stable: true}
	for _, r := range routes {
		if !asset.MatchString(r.Target) {
			return nil, invalid
		}
		required[r.Target] = true
	}
	if len(required) != len(role.Signed.Targets) {
		return nil, invalid
	}
	for name := range required {
		file := role.Signed.Targets[name]
		if file == nil || file.Length < 1 || file.Length > 512<<20 || len(file.Hashes) != 1 || len(file.Hashes["sha256"]) != 32 || file.Custom != nil {
			return nil, invalid
		}
	}
	return raw, role.Signed.Targets[stable].VerifyLengthHashes(raw)
}

func advance(rootBytes []byte, dir string, seq int64, epoch time.Time) (string, error) {
	now := time.Now()
	chain, e := trustedmetadata.New(rootBytes)
	if e != nil {
		return "", e
	}
	root := chain.Root
	if seq < 1 || !root.Signed.ConsistentSnapshot || root.Signed.IsExpired(now) || epoch.After(now) || now.Sub(epoch) > 24*time.Hour {
		return "", invalid
	}
	tg := metadata.Targets(epoch.Add(90 * 24 * time.Hour))
	tg.Signed.Version = seq
	channel, e := loadTargets(dir, tg)
	if e != nil {
		return "", e
	}
	targets, e := signed(dir, "targets", root, tg)
	if e != nil || targets == nil {
		return "targets", e
	}
	ss := metadata.Snapshot(epoch.Add(30 * 24 * time.Hour))
	ss.Signed.Version = seq
	ss.Signed.Meta["targets.json"] = bind(seq, targets)
	snapshot, e := signed(dir, "snapshot", root, ss)
	if e != nil || snapshot == nil {
		return "snapshot", e
	}
	ts := metadata.Timestamp(epoch.Add(7 * 24 * time.Hour))
	ts.Signed.Version = seq
	ts.Signed.Meta["snapshot.json"] = bind(seq, snapshot)
	timestamp, e := signed(dir, "timestamp", root, ts)
	if e != nil || timestamp == nil {
		return "timestamp", e
	}
	if _, e = chain.UpdateTimestamp(timestamp); e != nil {
		return "", e
	}
	if _, e = chain.UpdateSnapshot(snapshot, false); e != nil {
		return "", e
	}
	if _, e = chain.UpdateTargets(targets); e != nil {
		return "", e
	}
	// Clients fetch the immutable files first. Keep the sole mutable pointer
	// separate so a failed upload cannot expose a partial catalog.
	for name, data := range map[string][]byte{
		fmt.Sprintf("metadata/%d.targets.json", seq):                           targets,
		fmt.Sprintf("metadata/%d.snapshot.json", seq):                          snapshot,
		fmt.Sprintf("targets/channels/%x.stable.json", sha256.Sum256(channel)): channel,
	} {
		if e = put(filepath.Join(dir, "immutable", name), data); e != nil {
			return "", e
		}
	}
	return "verified", put(filepath.Join(dir, "publish-last", "metadata", "timestamp.json"), timestamp)
}
func run(args []string) error {
	if len(args) != 4 {
		return errors.New("stage-channel APPROVED_ROOT DRAFT_DIR SEQUENCE UTC_RFC3339")
	}
	root, e := os.ReadFile(args[0])
	if e != nil {
		return e
	}
	seq, e := strconv.ParseInt(args[2], 10, 64)
	if e != nil {
		return e
	}
	epoch, e := time.Parse(time.RFC3339, args[3])
	if e != nil || epoch.UTC().Format(time.RFC3339) != args[3] {
		return invalid
	}
	next, e := advance(root, args[1], seq, epoch)
	if e != nil {
		return e
	}
	fmt.Println(next)
	return nil
}
func main() {
	if e := run(os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
