package native

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// call has already decoded the typed fields. For destructive commands
// additionally reject unknown, empty and repeated selectors. A typo must
// never widen deletion, even if the request also allows unfiltered purge.
func validatePurge(raw string, days int) (bool, error) {
	if days < 1 || days > 36500 {
		return false, errors.New("days must be an integer between 1 and 36500")
	}
	d := json.NewDecoder(strings.NewReader(raw))
	confirm := false
	var object func(bool) error
	object = func(filter bool) error {
		if t, err := d.Token(); err != nil || t != json.Delim('{') {
			return errors.New("purge requires an object")
		}
		seen := map[string]bool{}
		for d.More() {
			t, err := d.Token()
			if err != nil {
				return err
			}
			key, ok := t.(string)
			if !ok || seen[key] {
				return errors.New("duplicate purge field")
			}
			seen[key] = true
			if !filter && key == "filter" {
				if err := object(true); err != nil {
					return err
				}
				continue
			}
			val, err := d.Token()
			if err != nil {
				return err
			}
			if !filter {
				switch key {
				case "action", "days":
					continue
				case "confirm_all":
					confirm, ok = val.(bool)
					if !ok {
						return errors.New("invalid confirm_all")
					}
					continue
				case "connection_id":
				default:
					return fmt.Errorf("unsupported purge field: %s", key)
				}
			} else {
				switch key {
				case "tenant", "gateway", "connection_id", "saas_name", "model", "status", "since", "until":
				default:
					return fmt.Errorf("unsupported purge filter: %s", key)
				}
			}
			if s, ok := val.(string); !ok || strings.TrimSpace(s) == "" {
				return fmt.Errorf("empty purge selector: %s", key)
			}
		}
		_, err := d.Token()
		return err
	}
	err := object(false)
	return confirm, err
}
