package native

import (
	"encoding/json"
	"testing"
)

func TestLiveTasksActionEmpty(t *testing.T) {
	dir := t.TempDir()
	// jsonString escapes Windows backslashes in the temp dir path.
	startResp := Start(`{"data_dir":` + jsonString(dir) + `}`)
	var parsed struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(startResp), &parsed); err != nil || !parsed.OK {
		t.Fatalf("Start failed: %s", startResp)
	}
	defer Call(`{"action":"stop"}`)

	raw := Call(`{"action":"live_tasks","wait_ms":0}`)
	var resp struct {
		OK   bool `json:"ok"`
		Data struct {
			Seq     uint64 `json:"seq"`
			Changed bool   `json:"changed"`
			Tasks   []any  `json:"tasks"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &resp); err != nil || !resp.OK {
		t.Fatalf("live_tasks failed: %s", raw)
	}
	if !resp.Data.Changed || len(resp.Data.Tasks) != 0 {
		t.Fatalf("expected empty initial snapshot, got %+v", resp.Data)
	}
}
