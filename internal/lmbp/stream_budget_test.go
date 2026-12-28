package lmbp

import (
	"io"
	"strings"
	"testing"
)

func TestStreamBudget(t *testing.T) {
	for _, s := range []string{"ab", "abc", "abcd"} {
		v, e := io.ReadAll(&boundedStream{strings.NewReader(s), 3})
		if (e != nil) != (len(s) > 3) || len(v) > 3 {
			t.Fatal(s, e)
		}
	}
}
