// Package i18n selects local display text, never identifiers or wire values.
package i18n

import (
	"os"
	"strings"
)

// EnvironmentLocale selects the language for command-line narration. A process
// preference takes priority over the usual POSIX message locale variables.
func EnvironmentLocale() string {
	for _, key := range []string{"AVORA_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if tag := strings.TrimSpace(os.Getenv(key)); tag != "" {
			return tag
		}
	}
	return ""
}

// Chinese reports whether a language tag requests Simplified Chinese.
// Keep the historical Chinese response for callers that omit the locale.
func Chinese(tag string) bool {
	tag = strings.ToLower(strings.TrimSpace(tag))
	if i := strings.IndexAny(tag, "-_."); i >= 0 {
		tag = tag[:i]
	}
	return tag == "" || tag == "zh"
}
