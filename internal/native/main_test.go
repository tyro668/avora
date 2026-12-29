package native

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tyro668/avora/internal/durable"
	"github.com/tyro668/avora/internal/lmbp"
	"github.com/tyro668/avora/internal/lmbp/client"
)

func TestDeviceKeysAreEncryptedAtRest(t *testing.T) {
	dir := t.TempDir()
	id := localIdentity{DataKey: strings.Repeat("ab", 32), DeviceID: "dev_1"}
	x, _ := lmbp.NewX25519()
	v := client.Identity{GatewayURL: "https://gw.example", Tenant: "acme", DeviceID: "dev_1", PrivateKey: lmbp.B64(make([]byte, 64)), GatewayKey: lmbp.B64(make([]byte, 32)), E2EEKey: lmbp.B64(x), Issuer: "https://gw.example", Audience: lmbp.TokenAudience("https://gw.example", "acme")}
	if err := saveDevice(dir, id, v); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, deviceKeyFile))
	if strings.Contains(string(raw), v.PrivateKey) || strings.Contains(string(raw), v.E2EEKey) || strings.Contains(string(raw), "gw.example") {
		t.Fatal("device keys stored in plaintext")
	}
	got, err := loadDevice(dir, id)
	if err != nil || got.DeviceID != "dev_1" || got.E2EEKey != v.E2EEKey {
		t.Fatalf("roundtrip: %v %v", got, err)
	}
	id.DataKey = strings.Repeat("cd", 32)
	if _, err := loadDevice(dir, id); err == nil {
		t.Fatal("decrypted with the wrong key")
	}
}

// Fixtures for simulating a pre-bindings installation.
// loadDevice decrypts the lmbp identity (Ed25519 + X25519 private keys and
// the pinned gateway key) with the per-install data key.
func loadDevice(dir string, id localIdentity) (*client.Identity, error) {
	if id.DeviceID == "" {
		return nil, nil
	}
	b, err := os.ReadFile(filepath.Join(dir, deviceKeyFile))
	if err != nil {
		return nil, err
	}
	c, err := durable.NewCipher(id.DataKey)
	if err != nil {
		return nil, err
	}
	var v client.Identity
	if err := c.Open(b, &v); err != nil || !v.Valid() {
		return nil, errors.New("device key file is corrupt or encrypted with another key; pair again")
	}
	return &v, nil
}

func saveDevice(dir string, id localIdentity, v client.Identity) error {
	c, err := durable.NewCipher(id.DataKey)
	if err != nil {
		return err
	}
	b, err := c.Seal(v)
	if err != nil {
		return err
	}
	return durable.Write(filepath.Join(dir, deviceKeyFile), b)
}
