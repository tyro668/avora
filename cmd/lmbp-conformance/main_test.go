package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Exercise the real flag handling, including its exit code and stderr.
func TestListLanguage(t *testing.T) {
	if mode := os.Getenv("AVORA_TEST_LIST_MODE"); mode != "" {
		os.Args = []string{"lmbp-conformance", "-list", "-list-lang=other"}
		if mode == "help" {
			os.Args = []string{"lmbp-conformance", "-h"}
		}
		main()
		return
	}
	for _, tc := range []struct{ lang, help, err string }{
		{"zh", "-list 表格的语言", "-list-lang 必须为 zh 或 en"},
		{"en", "language", "-list-lang must be zh or en"},
	} {
		t.Setenv("AVORA_LANG", tc.lang)
		for _, test := range []struct {
			mode, want string
			exit       int
		}{{"help", tc.help, 0}, {"bad", tc.err, 2}} {
			cmd := exec.Command(os.Args[0], "-test.run=^TestListLanguage$")
			cmd.Env = append(os.Environ(), "AVORA_TEST_LIST_MODE="+test.mode)
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != test.exit || !strings.Contains(string(out), test.want) {
				t.Errorf("%s/%s: %v: %s", tc.lang, test.mode, err, out)
			}
		}
	}
}
