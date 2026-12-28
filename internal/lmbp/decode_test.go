package lmbp

import "testing"

func TestWireJSON(t *testing.T) {
	for _, v := range []string{`{"v":2,"v":2}`, `{"v":2,"\u0076":2}`, `{"V":2}`, `{"data":{"id":1,"id":2}}`, `{} {}`} {
		var e Envelope
		if DecodeJSON([]byte(v), &e) == nil {
			t.Fatal(v)
		}
	}
	var named struct {
		Items  []Envelope        `json:"items"`
		Models map[string]string `json:"models"`
	}
	if DecodeJSON([]byte(`{"items":[{"Task_id":"abc"}]}`), &named) == nil {
		t.Fatal("nested case alias")
	}
	if err := DecodeJSON([]byte(`{"items":[{"v":2}],"models":{"a":"one","A":"two"}}`), &named); err != nil || len(named.Models) != 2 {
		t.Fatal(err, named)
	}
}
