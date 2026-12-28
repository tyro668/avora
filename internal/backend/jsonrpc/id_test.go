package jsonrpc

import "testing"

func TestNullNotZero(t *testing.T) {
	for _, s := range []string{"null", " null ", "0"} {
		if _, ok := (Message{ID: []byte(s)}).IntID(); ok != (s == "0") {
			t.Fatal(s)
		}
	}
}
