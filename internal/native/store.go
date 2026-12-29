package native

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"

	"github.com/tyro668/avora/internal/connector"
	"github.com/tyro668/avora/internal/durable"
	"github.com/tyro668/avora/internal/lmbp/client"
)

// Identity store v2 (identity.json):
//
//	{"version":2,"data_key":..,"journal_key":..,"bindings":[{id,device_id,issuer,tenant,saas_name,remote_url,key_file,paired_at,paused,policy}]}
//
// Each binding (one paired SaaS gateway + tenant) has its own device key
// file bindings/<id>/device_key.enc sealed with data_key. A v1 file (one
// device_id + device_key.enc) is migrated on load; the originals are kept
// as identity.json.v1.bak and device_key.enc.v1.bak.

const storeVersion = 2

// Injected in tests to simulate write and delete failures.
var (
	writeJSON = durable.WriteJSON
	removeAll = os.RemoveAll
	removeOne = os.Remove
	readFile  = os.ReadFile
)

type binding struct {
	ID        string           `json:"id"`
	DeviceID  string           `json:"device_id"`
	Issuer    string           `json:"issuer,omitempty"`
	Tenant    string           `json:"tenant,omitempty"`
	SaaSName  string           `json:"saas_name,omitempty"`
	RemoteURL string           `json:"remote_url,omitempty"` // display origin (consent remote)
	KeyFile   string           `json:"key_file"`             // relative to the data dir
	PairedAt  string           `json:"paired_at,omitempty"`
	Paused    bool             `json:"paused,omitempty"`
	Migrated  bool             `json:"migrated,omitempty"` // came from a v1 identity.json
	Policy    connector.Policy `json:"policy"`
}

func newBindingID() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "b_" + hex.EncodeToString(b), nil
}

// Paths persisted in identity.json are data, not arbitrary deletion targets.
// Limit cleanup to our two legacy key files and generated binding directories.
var bindingID = regexp.MustCompile(`^b_[a-zA-Z0-9_-]+$`)

func checkManagedPath(dir, rel string) error {
	if !filepath.IsLocal(rel) || rel != filepath.Clean(rel) {
		return errors.New("invalid managed key path")
	}
	for p := rel; p != "."; p = filepath.Dir(p) {
		st, err := os.Lstat(filepath.Join(dir, p))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return errors.New("refusing symlink in managed key path")
		}
	}
	return nil
}
func checkBinding(dir string, b binding) error {
	if !bindingID.MatchString(b.ID) || filepath.FromSlash(b.KeyFile) != bindingKeyFile(b.ID) {
		return errors.New("invalid binding key path")
	}
	return checkManagedPath(dir, filepath.FromSlash(b.KeyFile))
}

func bindingKeyFile(id string) string { return filepath.Join("bindings", id, deviceKeyFile) }

func openKey(raw []byte, dataKey string) (*client.Identity, error) {
	c, err := durable.NewCipher(dataKey)
	if err != nil {
		return nil, err
	}
	var v client.Identity
	if err := c.Open(raw, &v); err != nil || !v.Valid() {
		return nil, errors.New("device key file is corrupt or encrypted with another key; pair again")
	}
	return &v, nil
}

func loadBinding(dir string, id localIdentity, b binding) (*client.Identity, error) {
	if err := checkBinding(dir, b); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, b.KeyFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("device key file is missing; revoke this connection and pair again")
	}
	if err != nil {
		return nil, err
	}
	return openKey(raw, id.DataKey)
}

func saveBinding(dir string, id localIdentity, b binding, v client.Identity) error {
	if err := checkBinding(dir, b); err != nil {
		return err
	}
	c, err := durable.NewCipher(id.DataKey)
	if err != nil {
		return err
	}
	raw, err := c.Seal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, b.KeyFile)), 0o700); err != nil {
		return err
	}
	return durable.Write(filepath.Join(dir, b.KeyFile), raw)
}

// removeBindingFiles deletes one binding's private keys (and, for a
// migrated binding, the v1 backup of the same key). It returns what could
// not be deleted; cleanupOrphans retries at the next start.
func removeBindingFiles(dir string, b binding) []string {
	if !bindingID.MatchString(b.ID) {
		return []string{"invalid binding id"}
	}
	_, errs := runCleanup(dir, bindingCleanupPaths(b))
	return errs
}

// bindingCleanupPaths are the private-key paths (relative to the data dir)
// to delete when a binding is revoked: its key dir and, for a migrated
// binding, the root v1 backup of the same key.
func bindingCleanupPaths(b binding) []string {
	if !bindingID.MatchString(b.ID) {
		return nil
	}
	p := []string{filepath.Join("bindings", b.ID)}
	if b.Migrated {
		p = append(p, deviceKeyFile+".v1.bak", deviceKeyFile)
	}
	return p
}

// runCleanup deletes paths; it returns those still present and why.
func runCleanup(dir string, paths []string) (left, errs []string) {
	return cleanupExcept(dir, paths, localIdentity{})
}
func cleanupExcept(dir string, paths []string, keep localIdentity) (left, errs []string) {
	for _, p := range paths {
		p = filepath.FromSlash(p)
		legacy := p == deviceKeyFile || p == deviceKeyFile+".v1.bak"
		bid := filepath.Base(p)
		valid := bindingID.MatchString(bid) && p == filepath.Join("bindings", bid) && keep.find(bid) < 0
		if (!legacy && !valid) || checkManagedPath(dir, p) != nil {
			left, errs = append(left, p), append(errs, "refusing unsafe or active key cleanup target")
			continue
		}
		full := filepath.Join(dir, p)
		var err error
		if legacy { // root-level key files: never a tree
			err = removeOne(full)
		} else {
			err = removeAll(full)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			left, errs = append(left, p), append(errs, err.Error())
		}
	}
	return left, errs
}

// cleanupOrphans deletes key directories under bindings/ that identity.json
// does not reference (a revoke whose file deletion failed, or a pairing
// whose identity.json write failed), and returns what is still left.
func cleanupOrphans(dir string, id localIdentity) []string {
	if err := checkManagedPath(dir, "bindings"); err != nil {
		return []string{err.Error()}
	}
	ents, err := os.ReadDir(filepath.Join(dir, "bindings"))
	if err != nil {
		return nil
	}
	var left []string
	for _, e := range ents {
		if !bindingID.MatchString(e.Name()) || !e.IsDir() || id.find(e.Name()) >= 0 {
			continue
		}
		if err := removeAll(filepath.Join(dir, "bindings", e.Name())); err != nil {
			left = append(left, err.Error())
		}
	}
	return left
}

func (id localIdentity) find(bid string) int {
	for i, b := range id.Bindings {
		if b.ID == bid {
			return i
		}
	}
	return -1
}

func policyAll() connector.Policy { return connector.Policy{Allow: []string{"*"}} }
