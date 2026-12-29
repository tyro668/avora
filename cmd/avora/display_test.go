package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestHumanOutputLanguages(t *testing.T) {
	for _, tc := range []struct{ lang, usage, description, state, problem string }{
		{"zh_CN.UTF-8", "用法：", "输出内核返回的 JSON", "在线", "不支持该推理强度"},
		{"en-US", "usage:", "JSON", "online", "not available"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			t.Setenv("AVORA_LANG", tc.lang)
			f, _ := newFlags("status")
			var out bytes.Buffer
			f.SetOutput(&out)
			f.Usage()
			if !strings.Contains(out.String(), tc.description) || !strings.Contains(commandUsage.Text(), tc.usage) {
				t.Fatal(out.String())
			}
			if stateLabel("online") != tc.state || stateLabel("unrecognized_id") != "unrecognized_id" {
				t.Fatal("incorrect state translation")
			}
			if !strings.Contains(diagnostic(`reasoning effort "off" is not available for Grok`), tc.problem) {
				t.Fatal("untranslated effort error")
			}
		})
	}
}
