package i18n

import (
	"flag"
	"fmt"
)

// Message pairs the two resources under one key. Look up the locale at
// presentation time: JSON payloads and stored values are never translated.
type Message struct{ ZH, EN string }

func (m Message) Text() string {
	if Chinese(EnvironmentLocale()) {
		return m.ZH
	}
	return m.EN
}

// CommandFlags retains flag's argument parsing and exit policy. Override the
// generated heading and default-value suffix for Chinese command help.
func CommandFlags(name string, policy flag.ErrorHandling) *flag.FlagSet {
	flags := flag.NewFlagSet(name, policy)
	LocalizeHelp(flags)
	return flags
}

var (
	valueLabel   = Message{ZH: " <值>", EN: " <value>"}
	usageHeading = Message{ZH: "用法：%s [选项]\n", EN: "Usage of %s:\n"}
	defaultValue = Message{ZH: "（默认：%s）", EN: " (default %s)"}
)

func LocalizeHelp(flags *flag.FlagSet) {
	if !Chinese(EnvironmentLocale()) {
		return
	}
	flags.Usage = func() {
		out := flags.Output()
		fmt.Fprintf(out, usageHeading.Text(), flags.Name())
		flags.VisitAll(func(f *flag.Flag) {
			fmt.Fprintf(out, "  -%s", f.Name)
			if v, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !v.IsBoolFlag() {
				fmt.Fprint(out, valueLabel.Text())
			}
			fmt.Fprintf(out, "\n    \t%s", f.Usage)
			if f.DefValue != "" {
				fmt.Fprintf(out, defaultValue.Text(), f.DefValue)
			}
			fmt.Fprintln(out)
		})
	}
}
