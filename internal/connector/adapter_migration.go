package connector

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/tyro668/avora/internal/durable"
	"github.com/tyro668/avora/internal/lmbp"
)

// migrateAdapterFile runs before the normal reader. Never rewrite a filtered
// runtime view: it would discard unknown fields, skipped rows and their keys.
// An undecodable file belongs to the recovery flow. A failed upgrade of a
// readable file is an I/O failure, not corruption; stop and retry next start.
func (x *Connector) migrateAdapterFile(older []string) (map[string]string, error) {
	raw, err := os.ReadFile(x.cfg.AdapterFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, rekey := migrationRows(raw, x.cipher, older)
	if rows == nil {
		return nil, nil
	}
	list := make([]AdapterConfig, len(rows))
	for i, row := range rows {
		if err := json.Unmarshal(row, &list[i]); err != nil {
			return nil, nil
		}
	}
	original := append([]AdapterConfig(nil), list...)
	for i := range list {
		if list[i].Type == "antigravity_cli" {
			list[i].Type = "antigravity_acp"
		}
	}
	settleInitialNames(list, x.adapters)
	notes := make(map[string]string)
	changed := rekey
	for i, a := range list {
		updates := map[string]any{}
		if a.Type != original[i].Type {
			updates["type"] = a.Type
		}
		if a.Name != original[i].Name {
			updates["name"] = a.Name
		}
		if (a.Type == "grok_build" || original[i].Type == "antigravity_cli") && a.ReasoningEffort == "off" {
			// These providers used off for the default, not the explicit none level.
			updates["reasoning_effort"] = nil
		}
		if caps, dups := lmbp.Unique(a.Capabilities); len(dups) > 0 {
			updates["capabilities"] = caps
			notes[a.ID] = fmt.Sprintf("duplicate capability %q removed from the saved configuration", dups[0])
		}
		if len(updates) == 0 {
			continue
		}
		rows[i], err = patchAdapterRow(rows[i], updates)
		if err != nil {
			return nil, err
		}
		changed = true
	}
	if !changed {
		return nil, nil
	}
	sealed, err := x.cipher.Seal(rows)
	if err != nil {
		return nil, err
	}
	x.lastSaved = raw
	if err := x.commitAdapterBytesLocked(sealed); err != nil {
		return nil, err
	}
	return notes, nil
}

func migrationRows(raw []byte, current *durable.Cipher, older []string) ([]json.RawMessage, bool) {
	var rows []json.RawMessage
	if current.Open(raw, &rows) == nil {
		return rows, false
	}
	for _, key := range older {
		previous, err := durable.NewCipher(key)
		if err != nil {
			continue
		}
		if previous.Open(raw, &rows) == nil {
			return rows, true
		}
	}
	return nil, false
}

func patchAdapterRow(row json.RawMessage, updates map[string]any) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(row, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return row, nil
	}
	for name, value := range updates {
		if value == nil {
			delete(fields, name)
			continue
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		fields[name] = encoded
	}
	return json.Marshal(fields)
}
