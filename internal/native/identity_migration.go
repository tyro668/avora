package native

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/tyro668/avora/internal/connector"
	"github.com/tyro668/avora/internal/durable"
	"github.com/tyro668/avora/internal/lmbp/client"
)

// localIdentity is identity.json: the per-install data key plus display
// fields. The device private keys live encrypted in device_key.enc.
type localIdentity struct {
	Version   int       `json:"version,omitempty"`
	DataKey   string    `json:"data_key"`
	RemoteURL string    `json:"remote_url,omitempty"` // retained on disk during migration
	DeviceID  string    `json:"device_id,omitempty"`  // v1 only; cleared on upgrade
	Bindings  []binding `json:"bindings,omitempty"`
	// PendingCleanup lists key files (relative to the data dir) of revoked
	// connections that still have to be deleted; retried at every start.
	PendingCleanup []string `json:"pending_cleanup,omitempty"`
	// JournalKey is the upstream app's name for the same key (dda2be5 sealed
	// adapters.enc with it). It is kept on disk so a downgrade still works,
	// and tried as a legacy key when it differs from DataKey.
	JournalKey string   `json:"journal_key,omitempty"`
	backupKeys []string // keys read from this installation's v1 identity backup
}

// Complete key upgrades before handing the identity to the runtime. A
// broken or missing key remains isolated to that binding. A failed write
// of a readable key is not corruption and must not be silently accepted.
func loadIdentity(dir string) (localIdentity, error) {
	id, err := readIdentityForMigration(dir)
	if err != nil {
		return id, err
	}
	if len(id.legacyKeys()) > 0 {
		for _, b := range id.Bindings {
			if err := migrateBindingKey(dir, id, b); err != nil {
				return id, fmt.Errorf("migrate binding %s: %w", b.ID, err)
			}
		}
	}
	return id, nil
}

func migrateBindingKey(dir string, id localIdentity, b binding) error {
	// loadBinding reports invalid paths and inaccessible keys per binding.
	if err := checkBinding(dir, b); err != nil {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, b.KeyFile))
	if err != nil {
		return nil
	}
	device, rekey, err := openStoredDevice(raw, id)
	if err != nil || !rekey {
		return nil
	}
	return saveBinding(dir, id, b, *device)
}

// Only startup migration can use old keys; the connector discards them
// before retaining its runtime configuration.
func startupConfig(dir string, id localIdentity) connector.Config {
	return connector.Config{
		DataKey:        id.DataKey,
		LegacyDataKeys: id.legacyKeys(),
		AdapterFile:    filepath.Join(dir, "adapters.enc"),
	}
}

// Keep the installation's current data key, or adopt the first historical
// key when upgrading an identity that has none. Never restore bindings
// from the v1 backup: the user may already have revoked them.
func readIdentityForMigration(dir string) (localIdentity, error) {
	var id localIdentity
	f := filepath.Join(dir, "identity.json")
	if err := durable.ReadJSON(f, &id); err != nil {
		return id, err
	}
	if id.Version > storeVersion {
		return id, fmt.Errorf("unsupported identity version %d", id.Version)
	}
	var backup localIdentity
	if err := durable.ReadJSON(f+".v1.bak", &backup); err == nil && (backup.DataKey != "" || backup.JournalKey != "") {
		id.backupKeys = []string{backup.DataKey, backup.JournalKey}
	} else if err != nil && id.DataKey == "" && id.JournalKey == "" {
		return id, fmt.Errorf("read historical identity: %w", err)
	}
	if id.DataKey != "" {
		return id, migrateV1(dir, &id)
	}
	if keys := id.legacyKeys(); len(keys) > 0 {
		for _, key := range keys {
			if _, err := durable.NewCipher(key); err == nil {
				id.DataKey = key
				break
			}
		}
		if id.DataKey == "" {
			return id, errors.New("invalid historical data key in the local identity files")
		}
	} else {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return id, err
		}
		id.DataKey = hex.EncodeToString(key)
	}
	if id.Version < storeVersion {
		return id, migrateV1(dir, &id)
	}
	return id, durable.WriteJSON(f, id)
}

func (id localIdentity) legacyKeys() []string {
	var keys []string
	for _, k := range append([]string{id.JournalKey}, id.backupKeys...) {
		if k != "" && k != id.DataKey && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	return keys
}

func copyIfAbsent(src, dst string) error {
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return durable.Write(dst, b)
}

// migrateV1 turns a v1 single pairing into the first binding. It never
// deletes the only copy of a key: the v1 files are backed up first and the
// new key file is verified before the old one is renamed to its backup.
func migrateV1(dir string, id *localIdentity) error {
	if id.Version >= storeVersion {
		return nil
	}
	f := filepath.Join(dir, "identity.json")
	if id.DeviceID != "" {
		old := filepath.Join(dir, deviceKeyFile)
		raw, rerr := readFile(old)
		missing := errors.Is(rerr, os.ErrNotExist)
		if rerr != nil && !missing {
			// Permission or I/O error: the key may well exist. Touch
			// nothing (the v1 state stays as it is) and retry next start.
			return fmt.Errorf("read v1 device key %s (nothing was changed; fix access and restart): %w", old, rerr)
		}
		if err := copyIfAbsent(f, f+".v1.bak"); err != nil {
			return fmt.Errorf("backup identity.json: %w", err)
		}
		if rerr == nil {
			if err := copyIfAbsent(old, old+".v1.bak"); err != nil {
				return fmt.Errorf("backup device key: %w", err)
			}
		}
		bid, err := newBindingID()
		if err != nil {
			return err
		}
		b := binding{ID: bid, DeviceID: id.DeviceID, RemoteURL: id.RemoteURL, KeyFile: bindingKeyFile(bid), Migrated: true,
			PairedAt: time.Now().UTC().Format(time.RFC3339),
			// keep serving what the single pairing served before
			Policy: connector.Policy{Allow: []string{"*"}}}
		if missing {
			// The v1 key is gone: keep the pairing as a broken binding (state
			// error in status) the user can revoke and pair again, instead
			// of refusing to start.
			id.Bindings = append(id.Bindings, b)
			id.DeviceID, id.Version = "", storeVersion
			return writeJSON(f, id)
		}
		if v, _, err := openStoredDevice(raw, *id); err == nil {
			b.Issuer, b.Tenant, b.SaaSName = v.Issuer, v.Tenant, v.SaaSName
		}
		// loadBinding reports invalid paths and inaccessible keys per binding.
		if err := checkBinding(dir, b); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(dir, "bindings", bid), 0o700); err != nil {
			return err
		}
		if err := durable.Write(filepath.Join(dir, b.KeyFile), raw); err != nil {
			return err
		}
		if back, err := os.ReadFile(filepath.Join(dir, b.KeyFile)); err != nil || string(back) != string(raw) {
			return errors.New("migrate pairing: key copy verification failed")
		}
		id.Bindings = append(id.Bindings, b)
		id.DeviceID = ""
		id.Version = storeVersion
		if err := writeJSON(f, id); err != nil {
			if !durable.Committed(err) {
				// old identity.json intact: the new key copy is unreferenced
				_ = os.RemoveAll(filepath.Join(dir, "bindings", bid))
				return err
			}
			// Renamed, directory sync failed: the v2 file may reference the
			// new key, so never delete it. If it reads back as written the
			// migration is done; otherwise the next start decides (v1 again
			// → re-migrate, orphan cleanup drops this copy; v2 → uses it).
			want, _ := json.Marshal(id)
			if got, rerr := readFile(f); rerr != nil || !bytes.Equal(got, want) {
				return fmt.Errorf("migrate pairing: identity.json state uncertain, restart to retry: %w", err)
			}
		}
		// the .v1.bak copy stays. Review7 #16: if the original key cannot
		// be removed it is a plaintext-path leftover of the private key:
		// persist it for cleanup so every start retries (and revoke deletes it).
		if err := removeOne(old); err != nil && !errors.Is(err, os.ErrNotExist) {
			id.PendingCleanup = appendNew(id.PendingCleanup, deviceKeyFile)
			if werr := writeJSON(f, id); werr != nil {
				return fmt.Errorf("migrate pairing: record v1 key cleanup: %w", werr)
			}
		}
		return nil
	}
	id.Version = storeVersion
	return writeJSON(f, id)
}

// The returned flag means the device key must be sealed with the current
// data key before a later start can dispense with the historical keys.
func openStoredDevice(raw []byte, id localIdentity) (*client.Identity, bool, error) {
	device, err := openKey(raw, id.DataKey)
	if err == nil {
		return device, false, nil
	}
	for _, old := range id.legacyKeys() {
		if device, err := openKey(raw, old); err == nil {
			return device, true, nil
		}
	}
	return nil, false, err
}
