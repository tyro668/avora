package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/tyro668/avora/internal/audit"
	"github.com/tyro668/avora/internal/backend/codex"
	"github.com/tyro668/avora/internal/connector"
	"github.com/tyro668/avora/internal/i18n"
	"github.com/tyro668/avora/internal/lmbp/client"
	"github.com/tyro668/avora/internal/lmbp/gateway"
	"github.com/tyro668/avora/internal/native"
	"github.com/tyro668/avora/mock/web"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "update":
		os.Exit(runUpdate(os.Args[2:]))
	case "--update-self-test":
		if cliVersion == "" {
			os.Exit(12)
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"state": "identity", "current": cliVersion, "build": cliBuild, "commit": cliCommit, "product": "cli"})
		return
	case "connector", "server", "serve":
		release, e := holdRuntime()
		if e != nil {
			fmt.Fprintln(os.Stderr, updateBusy.Text())
			os.Exit(11)
		}
		defer release()
	}
	switch os.Args[1] {
	case "codex-models":
		f := i18n.CommandFlags("codex-models", flag.ExitOnError)
		bin := f.String("codex-bin", "codex", codexHelp.Text())
		_ = f.Parse(os.Args[2:])
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var models []string
		models, err = codex.CodexModels(ctx, *bin)
		if err == nil {
			for _, model := range models {
				fmt.Println(model)
			}
		}
	case "server":
		f := i18n.CommandFlags("server", flag.ExitOnError)
		listen := f.String("listen", "127.0.0.1:8080", listenHelp.Text())
		db := f.String("db", "./data/gateway.db", dbHelp.Text())
		tenants := f.String("tenants", "default:LMBP_TENANT_KEY_DEFAULT", tenantsHelp.Text())
		retention := f.Duration("retention", 7*24*time.Hour, retentionHelp.Text())
		issuer := f.String("issuer", "", issuerHelp.Text())
		profiles := f.String("tenant-profiles", "", profilesHelp.Text())
		coreOnly := f.Bool("core-only", false, coreHelp.Text())
		chatUI := f.Bool("chat-ui", false, chatHelp.Text())
		_ = f.Parse(os.Args[2:])
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		o := gateway.ServeOptions{Listen: *listen, DB: *db, Tenants: *tenants, Retention: *retention, Issuer: *issuer, Profiles: *profiles, CoreOnly: *coreOnly}
		if *chatUI {
			o.Wrap = web.Wrap
		}
		err = gateway.Serve(ctx, o)
	case "connector":
		f := i18n.CommandFlags("connector", flag.ExitOnError)
		localDir, _ := native.DefaultDataDir()
		remoteURL := f.String("remote-url", "", remoteHelp.Text())
		pairLink := f.String("pair-link", "", pairLinkHelp.Text())
		yes := f.Bool("yes", false, approveHelp.Text())
		identity := f.String("identity", filepath.Join(localDir, "lmbp-identity.json"), identityHelp.Text())
		adapter := f.String("adapter-id", "", adapterHelp.Text())
		adapterType := f.String("adapter-type", "ollama_http", adapterTypeHelp.Text()+typeNames())
		ollama := f.String("ollama-url", "http://127.0.0.1:11434", ollamaHelp.Text())
		codexBin := f.String("codex-bin", "codex", codexHelp.Text())
		models := f.String("models", "", modelsHelp.Text())
		caps := f.String("capabilities", "", capsHelp.Text())
		conc := f.Int("max-concurrency", 4, parallelHelp.Text())
		adapterFile := f.String("adapter-file", filepath.Join(localDir, "adapters.enc"), fileHelp.Text())
		auditDB := f.String("audit-db", filepath.Join(localDir, "audit.db"), auditHelp.Text())
		auditKeep := f.Duration("audit-retention", audit.DefaultRetention, auditRetentionHelp.Text())
		_ = f.Parse(os.Args[2:])
		release, lockErr := native.LockConnectorFiles(*identity, *adapterFile, *auditDB)
		if lockErr != nil {
			err = lockErr
			break
		}
		defer release()
		cfg := connector.Config{DataKey: os.Getenv("AVORA_DATA_KEY"), AdapterFile: *adapterFile, MaxConcurrency: *conc}
		if *adapter != "" {
			a := connector.AdapterConfig{ID: *adapter, Type: *adapterType, CodexBin: *codexBin, Models: split(*models), Capabilities: split(*caps), Enabled: true}
			d, err := schemeType(a.Type)
			if err != nil {
				log.Fatal(err)
			}
			a.Type = d.Type
			if d.DefaultBaseURL != "" {
				a.BaseURL = *ollama
			}
			cfg.Adapters = []connector.AdapterConfig{a}
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		var auditWG sync.WaitGroup
		if *auditDB != "" {
			_ = os.MkdirAll(filepath.Dir(*auditDB), 0o700)
			al, aerr := audit.Open(*auditDB)
			if aerr != nil {
				stop()
				err = aerr
				break
			}
			defer al.Close()
			auditWG.Add(1)
			go func() {
				defer auditWG.Done()
				al.RunRetention(ctx, *auditKeep, time.Hour)
			}()
			defer auditWG.Wait()
			cfg.Audit = al
		}
		defer stop()
		err = runConnector(ctx, *remoteURL, *pairLink, *yes, *identity, cfg)
		if errors.Is(err, context.Canceled) {
			err = nil
		}
	case "usage", "audit":
		err = auditCmd(os.Args[1], os.Args[2:])
	case "-h", "-help", "--help", "help":
		usage()
		return
	default:
		cmd, ok := headlessCommands[os.Args[1]]
		if !ok {
			fmt.Fprintf(os.Stderr, unknownCommand.Text(), os.Args[1])
			usage()
			os.Exit(2)
		}
		err = cmd(os.Args[2:])
		if errors.Is(err, flag.ErrHelp) {
			return
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, errPrefix.Text(), diagnostic(err.Error()))
		os.Exit(1)
	}
}

func split(s string) []string {
	var xs []string
	for _, m := range strings.Split(s, ",") {
		if m = strings.TrimSpace(m); m != "" {
			xs = append(xs, m)
		}
	}
	return xs
}

func usage() {
	fmt.Fprint(os.Stderr, commandUsage.Text())
}

// runConnector pairs (first run) and then serves tasks over lmbp using the same core as the desktop app.
func runConnector(ctx context.Context, remoteURL, pairLink string, yes bool, identityFile string, cfg connector.Config) error {
	id, ok, err := client.LoadIdentityFile(identityFile)
	if err != nil {
		return err
	}
	if !ok {
		var req *client.PairRequest
		switch {
		case pairLink != "":
			req, err = client.PrepareLink(ctx, nil, pairLink)
		case remoteURL != "":
			req, err = client.Prepare(ctx, nil, remoteURL)
		default:
			return errors.New(firstRun.Text())
		}
		if err != nil {
			return err
		}
		printConsent(req.Consent)
		if !yes && !confirm(consentPrompt.Text()) {
			return req.Deny()
		}
		p, err := req.Approve(ctx, connector.DeviceName())
		if err != nil {
			return err
		}
		fmt.Printf(pairingCode.Text(), p.UserCode, p.LinkURL)
		if id, err = p.Wait(ctx); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(identityFile), 0o700); err != nil {
			return err
		}
		if err := client.SaveIdentityFile(identityFile, id); err != nil {
			return err
		}
		log.Printf(pairedAs.Text(), id.DeviceID)
	}
	cfg.Identity, cfg.RemoteURL = &id, id.RemoteURL
	c, err := connector.New(cfg)
	if err != nil {
		return err
	}
	defer c.Shutdown()
	return c.Run(ctx)
}

func printConsent(c client.Consent) {
	fmt.Printf(consentTitle.Text(), c.SaaS.Name)
	fmt.Printf(consentGateway.Text(), c.Gateway, c.GatewayKeyID, c.Tenant)
	for _, kv := range [][2]string{
		{consentHomepage.Text(), c.SaaS.HomepageURI},
		{consentPrivacy.Text(), c.SaaS.PolicyURI},
		{consentTerms.Text(), c.SaaS.TosURI},
		{consentLogo.Text(), c.SaaS.LogoURI},
	} {
		if kv[1] != "" {
			fmt.Printf("    %-12s %s\n", kv[0]+":", kv[1])
		}
	}
	fmt.Printf(consentModels.Text(), strings.Join(c.RequestedModels, ", "), strings.Join(c.RequestedScopes, ", "))
}

func confirm(prompt string) bool {
	fmt.Print(prompt)
	var ans string
	_, _ = fmt.Scanln(&ans)
	ans = strings.ToLower(strings.TrimSpace(ans))
	return ans == "y" || ans == "yes"
}

// auditCmd prints the local audit log ("audit") or aggregated token usage ("usage").
func auditCmd(name string, args []string) error {
	defaultDir, dirErr := native.DefaultDataDir()
	f := i18n.CommandFlags(name, flag.ExitOnError)
	dataDir := f.String("data-dir", defaultDir, auditDirHelp.Text())
	db := f.String("audit-db", "", auditFileHelp.Text())
	since := f.Duration("since", 7*24*time.Hour, sinceHelp.Text())
	saas := f.String("saas", "", saasHelp.Text())
	model := f.String("model", "", modelHelp.Text())
	group := f.String("group", "saas,model,day", groupHelp.Text())
	local := f.Bool("local-time", false, localHelp.Text())
	limit := f.Int("limit", 50, limitHelp.Text())
	asJSON := f.Bool("json", false, jsonHelp.Text())
	purge := f.Duration("purge-older-than", 0, purgeHelp.Text())
	confirmAll := f.Bool("confirm-all", false, confirmHelp.Text())
	_ = f.Parse(args)
	if f.NArg() != 0 {
		return fmt.Errorf(unexpectedArg.Text(), f.Arg(0))
	}
	var dirSet, dbSet bool
	set := make(map[string]bool)
	f.Visit(func(fl *flag.Flag) {
		set[fl.Name] = true
		if fl.Name == "data-dir" {
			dirSet = true
		}
		if fl.Name == "audit-db" {
			dbSet = true
		}
	})
	if set["purge-older-than"] {
		if name != "audit" || *purge < time.Second || set["limit"] || set["local-time"] || set["group"] || (set["since"] && *since <= 0) {
			return errors.New(purgeOptions.Text())
		}
		if (set["saas"] && *saas == "") || (set["model"] && *model == "") || (*saas == "" && *model == "" && !*confirmAll) {
			return errors.New(requireFilter.Text())
		}
	} else if set["confirm-all"] {
		return errors.New(requirePurge.Text())
	}
	if dirSet && dbSet {
		return errors.New(exclusiveAudit.Text())
	}
	if !dbSet {
		if !dirSet && dirErr != nil {
			return dirErr
		}
		if *dataDir == "" {
			return errors.New(emptyDir.Text())
		}
		*db = filepath.Join(*dataDir, "audit.db")
	} else if *db == "" {
		return errors.New(emptyDB.Text())
	}
	if filepath.Base(*db) == "audit.db" {
		if err := native.MigrateDefaultDataDir(filepath.Dir(*db)); err != nil {
			return err
		}
	}
	l, err := audit.Open(*db)
	if err != nil {
		return err
	}
	defer l.Close()
	ctx := context.Background()
	now := time.Now()
	flt := audit.Filter{Tenant: *saas, Model: *model}
	enc := json.NewEncoder(stdout)
	if set["purge-older-than"] {
		if set["since"] {
			flt.Since = now.Add(-*since)
		}
		n, err := l.PurgeFiltered(ctx, now.Add(-*purge), flt, *confirmAll)
		if err != nil {
			return err
		}
		if *asJSON {
			return enc.Encode(map[string]int64{"removed": n})
		}
		_, err = fmt.Fprintf(stdout, removedRows.Text(), n)
		return err
	}
	flt.Since, flt.Limit = now.Add(-*since), *limit
	enc.SetIndent("", "  ")
	if name == "audit" {
		rows, err := l.List(ctx, flt)
		if err != nil {
			return err
		}
		if *asJSON {
			return enc.Encode(rows)
		}
		w := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(w, auditColumns.Text())
		for _, r := range rows {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%dms\n", r.At.Local().Format("2006-01-02 15:04:05"), r.Tenant, r.Model,
				r.Status, r.ErrorCode, r.PromptTokens, r.CompletionTokens, r.LatencyMS)
		}
		return w.Flush()
	}
	dims := split(*group)
	b, err := l.Stats(ctx, flt, dims, *local)
	if err != nil {
		return err
	}
	if *asJSON {
		return enc.Encode(b)
	}
	return printUsage(dims, b)
}

// Preserve the selected dimensions and order. A SaaS or connection ID is
// only unambiguous together with its gateway and tenant.
func printUsage(dims []string, buckets []audit.Bucket) error {
	w := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	var cols []string
	seen := map[string]bool{}
	add := func(col string) {
		if !seen[col] {
			cols = append(cols, col)
			seen[col] = true
			fmt.Fprintf(w, "%s\t", columnLabel(col))
		}
	}
	for _, d := range dims {
		add(d)
	}
	if seen[audit.ByConn] || seen[audit.BySaaS] {
		add("gateway")
		add(audit.BySaaS)
	}
	fmt.Fprintln(w, usageColumns.Text())
	for _, x := range buckets {
		fields := map[string]string{
			audit.BySaaS: x.SaaS, "gateway": x.Gateway, audit.ByConn: x.Connection,
			audit.ByDay: x.Day, audit.ByHour: x.Hour, audit.ByModel: x.Model,
			audit.ByAdapter: x.Adapter, audit.ByStatus: x.Status,
		}
		if seen[audit.ByConn] {
			fields["gateway"], fields[audit.BySaaS] = x.ConnectionGateway, x.ConnectionTenant
		}
		for _, col := range cols {
			fmt.Fprintf(w, "%s\t", fields[col])
		}
		fmt.Fprintf(w, "%d\t%d\t%d\t%d\t%d\t%.0fms\n", x.Requests, x.Errors, x.PromptTokens, x.CompletionTokens, x.TotalTokens, x.AvgLatencyMS)
	}
	return w.Flush()
}
