// Command lmbp-conformance runs the lmbp black-box conformance suite against
// any gateway implementation (Java, Node.js, Python, Go, Rust, ...).
//
//	LMBP_TENANT_KEY=... lmbp-conformance -gateway https://gw.example -tenant acme -schemas spec/schemas
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/tyro668/avora/internal/i18n"
	"github.com/tyro668/avora/internal/lmbp"
	"github.com/tyro668/avora/internal/lmbp/conformance"
)

func main() {
	gw := flag.String("gateway", "http://127.0.0.1:8787", gatewayHelp.Text())
	tenant := flag.String("tenant", "default", tenantHelp.Text())
	user := flag.String("end-user", "conformance-user", endUserHelp.Text())
	schemas := flag.String("schemas", "spec/schemas", schemaHelp.Text())
	timeout := flag.Duration("timeout", 10*time.Second, timeoutHelp.Text())
	issuer := flag.String("issuer", "", issuerHelp.Text())
	asJSON := flag.Bool("json", false, jsonHelp.Text())
	lang := flag.String("list-lang", "zh", listLangHelp.Text())
	list := flag.Bool("list", false, listHelp.Text())
	retention := flag.Duration("retention", 0, retentionHelp.Text())
	i18n.LocalizeHelp(flag.CommandLine)
	flag.Parse()
	if *list {
		if *lang != "zh" && *lang != "en" {
			fmt.Fprintln(os.Stderr, invalidListLang.Text())
			os.Exit(2)
		}
		fmt.Print(conformance.CatalogMarkdownFor(*lang))
		return
	}
	key := os.Getenv("LMBP_TENANT_KEY")
	if key == "" {
		fmt.Fprintln(os.Stderr, missingTenantKey.Text())
		os.Exit(2)
	}
	cfg := conformance.Config{GatewayURL: *gw, Issuer: *issuer, Tenant: *tenant, TenantKey: key, EndUser: *user, SchemaDir: *schemas, Timeout: *timeout, Retention: *retention}
	if !*asJSON {
		cfg.Log = os.Stdout
	}
	res := conformance.Run(context.Background(), cfg)
	fail, skipped := 0, 0
	type tally struct{ pass, fail, skip int }
	byProfile := map[string]*tally{}
	for _, r := range res {
		t := byProfile[r.Profile]
		if t == nil {
			t = &tally{}
			byProfile[r.Profile] = t
		}
		switch {
		case !r.Pass:
			fail++
			t.fail++
		case r.Skip:
			skipped++
			t.skip++
		default:
			t.pass++
		}
	}
	if !*asJSON {
		fmt.Println()
		for _, p := range append(lmbp.Profiles, "") {
			if t := byProfile[p]; t != nil {
				if p == "" {
					p = unmapped.Text()
				}
				fmt.Printf(profileSummary.Text(), p, t.pass, t.fail, t.skip)
			}
		}
	}
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"results": res, "failed": fail, "skipped": skipped})
	} else if skipped > 0 {
		fmt.Printf(summarySkipped.Text(), len(res), fail, skipped)
	} else {
		fmt.Printf(summary.Text(), len(res), fail)
	}
	if fail > 0 {
		os.Exit(1)
	}
}
