package i18n

import "testing"

func TestEnvironmentLocalePrecedence(t *testing.T) {
	for _, key := range []string{"AVORA_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		t.Setenv(key, "")
	}
	for _, tc := range []struct {
		key, value, want string
		zh               bool
	}{
		{"LANG", "", "", true}, {"LANG", "zh_CN.UTF-8", "zh_CN.UTF-8", true},
		{"LC_MESSAGES", "fr_FR", "fr_FR", false}, {"LC_ALL", "zh-TW", "zh-TW", true},
		{"AVORA_LANG", " en ", "en", false}, {"AVORA_LANG", " ", "zh-TW", true},
	} {
		t.Setenv(tc.key, tc.value)
		if got := EnvironmentLocale(); got != tc.want || Chinese(got) != tc.zh {
			t.Errorf("%s: got %q, want %q", tc.key, got, tc.want)
		}
	}
}
