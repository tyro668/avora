// Package i18n selects local display text, never identifiers or wire values.
package i18n

import "strings"

// Chinese reports whether a language tag requests Simplified Chinese.
// Keep the historical Chinese response for callers that omit the locale.
func Chinese(tag string) bool {
	tag = strings.ToLower(strings.TrimSpace(tag))
	if i := strings.IndexAny(tag, "-_."); i >= 0 {
		tag = tag[:i]
	}
	return tag == "" || tag == "zh"
}
