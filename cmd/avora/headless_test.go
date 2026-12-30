package main

import (
	"strings"
	"testing"

	"github.com/tyro668/avora/internal/connector"
)

func TestConnectionLabelFollowsSession(t *testing.T) {
	cases := []struct {
		c    connView
		want string
	}{
		{connView{State: "connected", Connected: true}, "online"},
		{connView{State: "connected", Connected: false}, "offline"}, // never online without a live session
		{connView{State: "connecting"}, "connecting"},
		{connView{State: "error"}, "error"},
		{connView{State: "connected", Connected: true, Paused: true}, "paused"},
	}
	for _, c := range cases {
		if got := c.c.label(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.c, got, c.want)
		}
	}
}

func TestAPIKeyNeverOnArgv(t *testing.T) {
	for _, a := range [][]string{{"--api-key", "x"}, {"-api-key=x"}, {"--key=x"}} {
		if err := rejectKeyArgs(a); err == nil {
			t.Errorf("%v accepted", a)
		}
	}
	if err := rejectKeyArgs([]string{"--api-key-env", "K", "--api-key-stdin"}); err != nil {
		t.Error(err)
	}
	for _, tc := range []struct{ lang, want string }{{"en", "never accepted"}, {"zh", "禁止在命令行参数中传入"}} {
		t.Setenv("AVORA_LANG", tc.lang)
		err := schemeCmd([]string{"add", "--type", "openai", "--api-key", "sk"})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatal(err)
		}
	}
}

func TestSchemeTypesAndNames(t *testing.T) {
	for short, full := range map[string]string{"ollama": "ollama_http", "openai": "openai_compatible", "anthropic": "anthropic_compatible", "codex": "codex_app_server", "codex_app_server": "codex_app_server", "grok": "grok_build", "antigravity": "antigravity_acp", "agy": "antigravity_acp", "grok_build": "grok_build", "antigravity_acp": "antigravity_acp"} {
		if got, err := schemeType(short); err != nil || got.Type != full {
			t.Errorf("%s: %q %v", short, got.Type, err)
		}
	}
	if _, err := schemeType("gemini"); err == nil {
		t.Error("unsupported type accepted")
	}
	if err := checkName(strings.Repeat("é", connector.MaxSchemeNameBytes/2)); err != nil {
		t.Error(err)
	}
	if err := checkName(strings.Repeat("é", connector.MaxSchemeNameBytes/2+1)); err == nil {
		t.Error("over-long name (bytes) accepted")
	}
	if err := schemeCmd([]string{"rename", "x"}); err == nil {
		t.Error("unknown subcommand accepted")
	}
}

func TestFlagsAfterArguments(t *testing.T) {
	f, c := newFlags("x")
	pos, err := parse(f, []string{"conn1", "--json", "m1,m2", "--data-dir", "/d"})
	if err != nil || strings.Join(pos, " ") != "conn1 m1,m2" || !*c.json || *c.dataDir != "/d" {
		t.Fatalf("%v %v %v %v", pos, err, *c.json, *c.dataDir)
	}
}

func TestClientsNeedServe(t *testing.T) {
	err := statusCmd([]string{"--data-dir", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatal(err)
	}
}

// Scheme type help and names come from the backend registry.
func TestSchemeHelpFromRegistry(t *testing.T) {
	names, efforts := typeNames(), effortHelp()
	for _, d := range backends.Definitions() {
		if !strings.Contains(names, d.Short) || !strings.Contains(efforts, d.Short+": "+strings.Join(d.Efforts, "|")) {
			t.Errorf("%s missing from help: %s / %s", d.Type, names, efforts)
		}
		for _, n := range append(d.Names(), d.Type) {
			if got, err := schemeType(n); err != nil || got.Type != d.Type {
				t.Errorf("%s: %v %v", n, got.Type, err)
			}
		}
	}
}
