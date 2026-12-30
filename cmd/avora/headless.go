package main

// Headless mode: `avora serve` runs the same kernel as the desktop
// app (internal/native, same data directory and files) in the foreground and
// exposes a local-only control channel (internal/control). The other
// subcommands here are clients of that channel.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/builtin"
	"github.com/tyro668/avora/internal/connector"
	"github.com/tyro668/avora/internal/control"
	"github.com/tyro668/avora/internal/i18n"
	"github.com/tyro668/avora/internal/native"
)

// stdout/stdin are swapped in tests.
var (
	stdout io.Writer = os.Stdout
	stdin  io.Reader = os.Stdin
)

var headlessCommands = map[string]func([]string) error{
	"serve":       serveCmd,
	"pair":        pairCmd,
	"scheme":      schemeCmd,
	"status":      statusCmd,
	"connections": connectionsCmd,
	"revoke":      revokeCmd,
	"models":      modelsCmd,
}

func defaultDataDir() string {
	d, err := native.DefaultDataDir()
	if err != nil {
		return native.DataDirName
	}
	return d
}

type common struct {
	dataDir *string
	json    *bool
}

func newFlags(name string) (*flag.FlagSet, common) {
	f := i18n.CommandFlags(name, flag.ContinueOnError)
	f.SetOutput(os.Stderr)
	return f, common{
		dataDir: f.String("data-dir", defaultDataDir(), dataDirHelp.Text()),
		json:    f.Bool("json", false, replyHelp.Text()),
	}
}

// parse accepts flags before and after positional arguments.
func parse(f *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := f.Parse(args); err != nil {
			return nil, err
		}
		args = f.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func call(c common, req any) (json.RawMessage, error) {
	cl, err := control.Connect(*c.dataDir)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	return do(cl, req)
}

// do sends one request and unwraps the {"ok","data"|"error"} reply.
func do(cl *control.Client, req any) (json.RawMessage, error) {
	raw, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	return envelope(string(raw))
}

func printJSON(v json.RawMessage) error {
	var x any
	if err := json.Unmarshal(v, &x); err != nil {
		_, err = fmt.Fprintln(stdout, string(v))
		return err
	}
	b, _ := json.MarshalIndent(x, "", "  ")
	_, err := fmt.Fprintln(stdout, string(b))
	return err
}

// ---- serve ----

func serveCmd(args []string) error {
	f, c := newFlags("serve")
	quiet := f.Bool("quiet", false, quietHelp.Text())
	if pos, err := parse(f, args); err != nil {
		return err
	} else if len(pos) > 0 {
		return fmt.Errorf(serveNoArgs.Text(), pos[0])
	}
	if *c.json {
		return errors.New(serveNoJSON.Text())
	}
	dir, err := filepath.Abs(*c.dataDir)
	if err != nil {
		return err
	}
	dir, err = control.PrepareDir(dir)
	if err != nil {
		return fmt.Errorf(controlError.Text(), err)
	}
	if _, err := envelope(native.Start(mustJSON(map[string]any{"data_dir": dir}))); err != nil {
		return fmt.Errorf(kernelError.Text(), err)
	}
	stop := func() { _, _ = envelope(native.Call(`{"action":"stop"}`)) }
	l, err := control.Listen(dir)
	if err != nil {
		stop()
		return fmt.Errorf(controlError.Text(), err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	log.Printf(serveStart.Text(), dir, control.Address(dir))
	done := make(chan error, 1)
	go func() { done <- control.Serve(ctx, l, native.Call) }()
	go serveUpdates(ctx, cancel, dir)
	if !*quiet {
		go watch(ctx)
	}
	select {
	case <-ctx.Done():
		err = <-done
	case err = <-done:
	}
	cancel()
	stop()
	log.Printf(serveStop.Text())
	return err
}

// watch logs each connection's state when it changes.
func watch(ctx context.Context) {
	last := map[string]string{}
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		st, err := envelope(native.Call(`{"action":"status"}`))
		if err == nil {
			var s statusView
			_ = json.Unmarshal(st, &s)
			seen := map[string]bool{}
			for _, cn := range s.Connections {
				seen[cn.ID] = true
				line := stateLabel(cn.label())
				if cn.LastError != "" && !cn.Connected {
					line += " (" + diagnostic(cn.LastError) + ")"
				}
				if last[cn.ID] != line {
					log.Printf(connChange.Text(), cn.ID, cn.SaaSName, line)
					last[cn.ID] = line
				}
			}
			for id := range last {
				if !seen[id] {
					log.Printf(connRemoved.Text(), id)
					delete(last, id)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func envelope(raw string) (json.RawMessage, error) {
	var e struct {
		OK    bool            `json:"ok"`
		Data  json.RawMessage `json:"data"`
		Error string          `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		return nil, err
	}
	if !e.OK {
		if e.Error == "" {
			e.Error = "request failed"
		}
		return nil, errors.New(e.Error)
	}
	return e.Data, nil
}

// ---- status / connections ----

type connView struct {
	ID           string   `json:"id"`
	SaaSName     string   `json:"saas_name"`
	DisplayURL   string   `json:"display_url"`
	Issuer       string   `json:"issuer"`
	Tenant       string   `json:"tenant"`
	DeviceID     string   `json:"device_id"`
	State        string   `json:"state"`
	Connected    bool     `json:"connected"`
	Paused       bool     `json:"paused"`
	RunningTasks int      `json:"running_tasks"`
	Allow        []string `json:"allow"`
	LastError    string   `json:"last_error"`
}

// label never says "online" unless the LMBP session is actually connected.
func (c connView) label() string {
	switch {
	case c.Paused:
		return "paused"
	case c.Connected:
		return "online"
	case c.State == "" || c.State == "connected" || c.State == "online":
		return "offline"
	default:
		return c.State
	}
}

type statusView struct {
	Connections  []connView `json:"connections"`
	PairingState string     `json:"pairing_state"`
	Warning      string     `json:"warning"`
	StorageWarn  string     `json:"adapter_storage_warning"`
}

func statusCmd(args []string) error {
	f, c := newFlags("status")
	if pos, err := parse(f, args); err != nil {
		return err
	} else if len(pos) > 0 {
		return fmt.Errorf(statusNoArgs.Text(), pos[0])
	}
	raw, err := call(c, map[string]any{"action": "status"})
	if err != nil {
		return err
	}
	if *c.json {
		return printJSON(raw)
	}
	var s statusView
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	online := 0
	for _, cn := range s.Connections {
		if cn.Connected && !cn.Paused {
			online++
		}
	}
	ad, err := call(c, map[string]any{"action": "list_adapters"})
	if err != nil {
		return err
	}
	var al struct {
		Adapters []connector.AdapterView `json:"adapters"`
	}
	_ = json.Unmarshal(ad, &al)
	healthy := 0
	for _, a := range al.Adapters {
		if a.Health == "ready" {
			healthy++
		}
	}
	fmt.Fprintf(stdout, kernelLine.Text(), *c.dataDir)
	fmt.Fprintf(stdout, connLine.Text(), len(s.Connections), online)
	fmt.Fprintf(stdout, schemeLine.Text(), len(al.Adapters), healthy)
	if s.PairingState == "consent" || s.PairingState == "approving" || s.PairingState == "pending" {
		fmt.Fprintf(stdout, pairStateLine.Text(), stateLabel(s.PairingState))
	}
	for _, w := range []string{s.Warning, s.StorageWarn} {
		if w != "" {
			fmt.Fprintf(stdout, warningLine.Text(), diagnostic(w))
		}
	}
	if len(s.Connections) > 0 {
		fmt.Fprintln(stdout)
		printConns(s.Connections)
	}
	return nil
}

func printConns(cs []connView) {
	w := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, connColumns.Text())
	for _, c := range cs {
		models := strings.Join(c.Allow, ",")
		if models == "" {
			models = noneLabel.Text()
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%s\n", c.ID, c.SaaSName, stateLabel(c.label()), c.RunningTasks, models, c.DisplayURL)
	}
	_ = w.Flush()
}

func connectionsCmd(args []string) error {
	f, c := newFlags("connections")
	if pos, err := parse(f, args); err != nil {
		return err
	} else if len(pos) > 0 {
		return fmt.Errorf(connNoArgs.Text(), pos[0])
	}
	raw, err := call(c, map[string]any{"action": "connections_list"})
	if err != nil {
		return err
	}
	if *c.json {
		return printJSON(raw)
	}
	var s statusView
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	if len(s.Connections) == 0 {
		fmt.Fprintln(stdout, noConnections.Text())
		return nil
	}
	printConns(s.Connections)
	return nil
}

// ---- revoke / models ----

func revokeCmd(args []string) error {
	f, c := newFlags("revoke")
	pos, err := parse(f, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New(revokeUsage.Text())
	}
	raw, err := call(c, map[string]any{"action": "connection_revoke", "connection_id": pos[0]})
	if err != nil {
		return err
	}
	if *c.json {
		return printJSON(raw)
	}
	fmt.Fprintf(stdout, revokedLine.Text(), pos[0])
	var w struct {
		Warning string `json:"warning"`
	}
	if json.Unmarshal(raw, &w) == nil && w.Warning != "" {
		fmt.Fprintf(stdout, warningText.Text(), diagnostic(w.Warning))
	}
	return nil
}

func modelsCmd(args []string) error {
	if len(args) == 0 || args[0] != "set" {
		return errors.New(modelsUsage.Text())
	}
	f, c := newFlags("models set")
	pos, err := parse(f, args[1:])
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return errors.New(modelsUsage.Text())
	}
	allow := []string{}
	if pos[1] != "none" {
		allow = split(pos[1])
	}
	raw, err := call(c, map[string]any{"action": "connection_policy_set", "connection_id": pos[0], "policy": map[string]any{"allow": allow}})
	if err != nil {
		return err
	}
	if *c.json {
		return printJSON(raw)
	}
	if len(allow) == 0 {
		fmt.Fprintf(stdout, deniedModels.Text(), pos[0])
	} else {
		fmt.Fprintf(stdout, allowedModels.Text(), pos[0], strings.Join(allow, ","))
	}
	return nil
}

// ---- pair ----

func pairCmd(args []string) error {
	f, c := newFlags("pair")
	allowFlag := f.String("allow", "", allowHelp.Text())
	yes := f.Bool("yes", false, yesHelp.Text())
	conc := f.Int("max-concurrency", 0, concurrencyHelp.Text())
	timeout := f.Duration("timeout", 15*time.Minute, waitHelp.Text())
	pos, err := parse(f, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New(pairUsage.Text())
	}
	target := pos[0]
	req := map[string]any{"action": "pair_prepare"}
	switch {
	case strings.HasPrefix(target, "lmbp://"):
		req["link"] = target
	case strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "http://"):
		req["remote_url"] = target
	default:
		return fmt.Errorf(invalidTarget.Text(), target)
	}
	// Never keep a socket across a human prompt. The pair ID, not the
	// connection, identifies the pending consent. Do not retry mutations.
	raw, err := call(c, req)
	if err != nil {
		return err
	}
	var prep struct {
		PairID    string        `json:"pair_id"`
		Consent   clientConsent `json:"consent"`
		Available []string      `json:"available_models"`
	}
	if err := json.Unmarshal(raw, &prep); err != nil {
		return err
	}
	if prep.PairID == "" {
		return errors.New(missingPairID.Text())
	}
	in := bufio.NewReader(stdin)
	if !*c.json {
		prep.Consent.print()
		fmt.Fprintf(stdout, localModels.Text(), orNone(prep.Available))
	}
	if !*yes && !confirmFrom(in, approvePrompt.Text()) {
		_, _ = call(c, map[string]any{"action": "pair_deny", "pair_id": prep.PairID})
		return errors.New(pairDenied.Text())
	}
	allowS := *allowFlag
	if allowS == "" && !*yes {
		fmt.Fprint(stdout, modelsPrompt.Text())
		line, _ := in.ReadString('\n')
		allowS = strings.TrimSpace(line)
	}
	allow := split(allowS)
	if allow == nil {
		allow = []string{}
	}
	ap, err := call(c, map[string]any{"action": "pair_approve", "pair_id": prep.PairID, "allow": allow, "max_concurrency": *conc})
	if err != nil {
		_, _ = call(c, map[string]any{"action": "pair_cancel", "pair_id": prep.PairID})
		return err
	}
	var code struct {
		UserCode string `json:"user_code"`
		LinkURL  string `json:"link_url"`
	}
	_ = json.Unmarshal(ap, &code)
	if *c.json {
		_ = printJSON(ap)
	} else {
		fmt.Fprintf(stdout, confirmCode.Text(), code.UserCode)
		if code.LinkURL != "" {
			fmt.Fprintf(stdout, confirmURL.Text(), code.LinkURL)
		}
		fmt.Fprintln(stdout, confirmWait.Text())
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx, cancel2 := context.WithTimeout(ctx, *timeout)
	defer cancel2()
	for {
		st, err := call(c, map[string]any{"action": "pair_status", "pair_id": prep.PairID})
		if err != nil {
			return err
		}
		var ps struct {
			State        string `json:"state"`
			Error        string `json:"error"`
			ConnectionID string `json:"connection_id"`
		}
		_ = json.Unmarshal(st, &ps)
		switch ps.State {
		case "paired":
			if *c.json {
				return printJSON(st)
			}
			fmt.Fprintf(stdout, pairedLine.Text(), ps.ConnectionID, prep.Consent.SaaS.Name)
			return nil
		case "failed", "denied", "cancelled", "idle":
			if ps.Error == "" {
				ps.Error = ps.State
			}
			return fmt.Errorf(pairFailure.Text(), stateLabel(ps.State), diagnostic(ps.Error))
		}
		select {
		case <-ctx.Done():
			_, _ = call(c, map[string]any{"action": "pair_cancel", "pair_id": prep.PairID})
			return errors.New(pairCancelled.Text())
		case <-time.After(time.Second):
		}
	}
}

type clientConsent struct {
	SaaS struct {
		Name        string `json:"name"`
		HomepageURI string `json:"homepage_uri"`
	} `json:"saas"`
	Gateway         string   `json:"gateway"`
	Tenant          string   `json:"tenant"`
	RequestedModels []string `json:"requested_models"`
	Verified        bool     `json:"verified"`
}

func cleanTerm(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (c clientConsent) print() {
	fmt.Fprintf(stdout, consentName.Text(), cleanTerm(c.SaaS.Name))
	if c.SaaS.HomepageURI != "" {
		fmt.Fprintf(stdout, homepageLine.Text(), cleanTerm(c.SaaS.HomepageURI))
	}
	fmt.Fprintf(stdout, gatewayLine.Text(), cleanTerm(c.Gateway), cleanTerm(c.Tenant))
	fmt.Fprintf(stdout, signedLine.Text(), c.Verified)
	cleaned := make([]string, len(c.RequestedModels))
	for i, m := range c.RequestedModels {
		cleaned[i] = cleanTerm(m)
	}
	fmt.Fprintf(stdout, requestedLine.Text(), orNone(cleaned))
}

func orNone(s []string) string {
	if len(s) == 0 {
		return noneLabel.Text()
	}
	return strings.Join(s, ", ")
}

func confirmFrom(in *bufio.Reader, prompt string) bool {
	fmt.Fprint(stdout, prompt)
	line, _ := in.ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// ---- scheme ----

// backends is the backend registry; scheme types, names and help come from it.
var backends = builtin.NewRegistry()

// typeNames lists the CLI names of every scheme type.
func typeNames() string {
	var names []string
	for _, d := range backends.Definitions() {
		n := strings.Join(d.Names(), "/")
		names = append(names, n)
	}
	return strings.Join(names, ", ")
}

// effortHelp lists the reasoning efforts each scheme type accepts.
func effortHelp() string {
	parts := []string{"default"}
	for _, d := range backends.Definitions() {
		parts = append(parts, d.Short+": "+strings.Join(d.Efforts, "|"))
	}
	return strings.Join(parts, "; ")
}

func schemeType(t string) (backend.Definition, error) {
	if d, ok := backends.Find(t); ok {
		return d, nil
	}
	return backend.Definition{}, fmt.Errorf(unknownType.Text(), t, typeNames())
}

// rejectKeyArgs refuses an API key on the command line (visible in ps and
// shell history).
func rejectKeyArgs(args []string) error {
	for _, a := range args {
		n := strings.TrimLeft(a, "-")
		if strings.HasPrefix(a, "-") && (n == "api-key" || strings.HasPrefix(n, "api-key=") || n == "key" || strings.HasPrefix(n, "key=")) {
			return errors.New(rejectKeys.Text())
		}
	}
	return nil
}

type schemeFlags struct {
	typ, id, name, baseURL, models, codexBin, executable, caps, keyEnv, provider, effort *string
	keyStdin, enable, disable, def                                                       *bool
	conc, ctxWin, maxOut                                                                 *int
}

func addSchemeFlags(f *flag.FlagSet, add bool) schemeFlags {
	s := schemeFlags{
		id:         f.String("id", "", idHelp.Text()),
		name:       f.String("name", "", fmt.Sprintf(nameHelp.Text(), connector.MaxSchemeNameBytes)),
		baseURL:    f.String("base-url", "", baseURLHelp.Text()),
		models:     f.String("models", "", modelIDsHelp.Text()),
		executable: f.String("executable", "", executableHelp.Text()),
		codexBin:   f.String("codex-bin", "", codexBinHelp.Text()),
		caps:       f.String("capabilities", "", capabilitiesHelp.Text()),
		keyEnv:     f.String("api-key-env", "", envHelp.Text()),
		keyStdin:   f.Bool("api-key-stdin", false, stdinHelp.Text()),
		provider:   f.String("provider", "", providerHelp.Text()),
		effort:     f.String("reasoning-effort", "", effortHint.Text()+effortHelp()),
		conc:       f.Int("concurrency", 0, schemeParallelHelp.Text()),
		ctxWin:     f.Int("context-window", 0, contextHelp.Text()),
		maxOut:     f.Int("max-output-tokens", 0, outputHelp.Text()),
		def:        f.Bool("default", false, defaultHelp.Text()),
	}
	if add {
		s.typ = f.String("type", "", typeNames()+requiredHelp.Text())
	} else {
		s.enable = f.Bool("enable", false, enableHelp.Text())
		s.disable = f.Bool("disable", false, disableHelp.Text())
	}
	return s
}

func (s schemeFlags) apiKey() (string, bool, error) {
	if *s.keyEnv != "" && *s.keyStdin {
		return "", false, errors.New(exclusiveKeys.Text())
	}
	if *s.keyEnv != "" {
		v, ok := os.LookupEnv(*s.keyEnv)
		if !ok || v == "" {
			return "", false, fmt.Errorf(missingEnv.Text(), *s.keyEnv)
		}
		return v, true, nil
	}
	if *s.keyStdin {
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", false, errors.New(emptyKey.Text())
		}
		return strings.TrimSpace(line), true, nil
	}
	return "", false, nil
}

func checkName(n string) error {
	if len(strings.TrimSpace(n)) > connector.MaxSchemeNameBytes {
		return fmt.Errorf(longName.Text(), len(strings.TrimSpace(n)), connector.MaxSchemeNameBytes)
	}
	if !utf8.ValidString(n) {
		return errors.New(invalidName.Text())
	}
	return nil
}

func schemeCmd(args []string) error {
	if len(args) == 0 {
		return errors.New(schemeUsage.Text())
	}
	sub, rest := args[0], args[1:]
	if err := rejectKeyArgs(rest); err != nil {
		return err
	}
	switch sub {
	case "add":
		return schemeAdd(rest)
	case "list", "ls":
		return schemeList(rest)
	case "update":
		return schemeUpdate(rest)
	case "rm", "remove":
		return schemeRm(rest)
	case "test":
		return schemeTest(rest)
	}
	return fmt.Errorf(badSubcommand.Text(), sub)
}

func listAdapters(c common) ([]connector.AdapterView, error) {
	raw, err := call(c, map[string]any{"action": "list_adapters"})
	if err != nil {
		return nil, err
	}
	var al struct {
		Adapters []connector.AdapterView `json:"adapters"`
	}
	err = json.Unmarshal(raw, &al)
	return al.Adapters, err
}

func schemeAdd(args []string) error {
	f, c := newFlags("scheme add")
	s := addSchemeFlags(f, true)
	if pos, err := parse(f, args); err != nil {
		return err
	} else if len(pos) > 0 {
		return fmt.Errorf(unexpectedArg.Text(), pos[0])
	}
	d, err := schemeType(*s.typ)
	if err != nil {
		return err
	}
	typ := d.Type
	if err := checkName(*s.name); err != nil {
		return err
	}
	a := connector.AdapterConfig{Type: typ, ID: *s.id, Name: strings.TrimSpace(*s.name), BaseURL: *s.baseURL, Models: split(*s.models),
		CodexBin: *s.codexBin, Executable: *s.executable, Capabilities: split(*s.caps), Provider: *s.provider, ReasoningEffort: *s.effort,
		Concurrency: *s.conc, ContextWindow: *s.ctxWin, MaxOutputTokens: *s.maxOut, IsDefault: *s.def, Enabled: true}
	key, hasKey, err := s.apiKey()
	if err != nil {
		return err
	}
	if d.NeedsAPIKey && !hasKey {
		return errors.New(needsKey.Text())
	}
	if !d.NeedsAPIKey && hasKey {
		return fmt.Errorf(noKeyType.Text(), *s.typ)
	}
	a.APIKey = key
	if a.BaseURL == "" {
		a.BaseURL = d.DefaultBaseURL
	}
	// The kernel allocates missing IDs alongside the durable audit history.
	raw, err := call(c, map[string]any{"action": "create_adapter", "adapter": a})
	if err != nil {
		return err
	}
	if *c.json {
		return printJSON(raw)
	}
	var v connector.AdapterView
	_ = json.Unmarshal(raw, &v)
	fmt.Fprintf(stdout, addedLine.Text(), v.ID, v.Name, v.Type, strings.Join(v.Models, ","))
	return nil
}

func schemeList(args []string) error {
	f, c := newFlags("scheme list")
	if pos, err := parse(f, args); err != nil {
		return err
	} else if len(pos) > 0 {
		return fmt.Errorf(unexpectedArg.Text(), pos[0])
	}
	if *c.json {
		raw, err := call(c, map[string]any{"action": "list_adapters"})
		if err != nil {
			return err
		}
		return printJSON(raw)
	}
	as, err := listAdapters(c)
	if err != nil {
		return err
	}
	if len(as) == 0 {
		fmt.Fprintln(stdout, noSchemes.Text())
		return nil
	}
	sort.Slice(as, func(i, j int) bool { return as[i].ID < as[j].ID })
	w := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, schemeColumns.Text())
	for _, a := range as {
		h := a.Health
		if h == "" {
			h = "unknown"
		}
		if a.HealthError != "" {
			h += ": " + a.HealthError
		}
		id := a.ID
		if a.IsDefault {
			id += "*"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%v\t%s\n", id, a.Name, a.Type, strings.Join(a.Models, ","), a.Enabled, stateLabel(h))
	}
	return w.Flush()
}

func schemeUpdate(args []string) error {
	f, c := newFlags("scheme update")
	s := addSchemeFlags(f, false)
	pos, err := parse(f, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New(updateUsage.Text())
	}
	set := map[string]bool{}
	f.Visit(func(fl *flag.Flag) { set[fl.Name] = true })
	patch := map[string]any{"id": pos[0]}
	if set["id"] {
		return errors.New(immutableID.Text())
	}
	if set["name"] {
		if err := checkName(*s.name); err != nil {
			return err
		}
		patch["name"] = strings.TrimSpace(*s.name)
	}
	str := map[string]*string{"base-url": s.baseURL, "codex-bin": s.codexBin, "executable": s.executable, "provider": s.provider, "reasoning-effort": s.effort}
	keys := map[string]string{"base-url": "base_url", "codex-bin": "codex_bin", "executable": "executable", "provider": "provider", "reasoning-effort": "reasoning_effort"}
	for fl, p := range str {
		if set[fl] {
			patch[keys[fl]] = *p
		}
	}
	if set["models"] {
		patch["models"] = split(*s.models)
	}
	if set["capabilities"] {
		patch["capabilities"] = split(*s.caps)
	}
	for fl, p := range map[string]*int{"concurrency": s.conc, "context-window": s.ctxWin, "max-output-tokens": s.maxOut} {
		if set[fl] {
			patch[strings.ReplaceAll(fl, "-", "_")] = *p
		}
	}
	if *s.enable && *s.disable {
		return errors.New(exclusiveEnable.Text())
	}
	if *s.enable || *s.disable {
		patch["enabled"] = *s.enable
	}
	if set["default"] {
		patch["is_default"] = *s.def
	}
	key, hasKey, err := s.apiKey()
	if err != nil {
		return err
	}
	if hasKey {
		patch["api_key"] = key
	}
	if len(patch) == 1 {
		return errors.New(noUpdates.Text())
	}
	raw, err := call(c, map[string]any{"action": "update_adapter", "adapter": patch})
	if err != nil {
		return err
	}
	if *c.json {
		return printJSON(raw)
	}
	var v connector.AdapterView
	_ = json.Unmarshal(raw, &v)
	fmt.Fprintf(stdout, updatedLine.Text(), v.ID, v.Name, strings.Join(v.Models, ","), v.Enabled)
	return nil
}

func schemeRm(args []string) error {
	f, c := newFlags("scheme rm")
	pos, err := parse(f, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New(removeUsage.Text())
	}
	raw, err := call(c, map[string]any{"action": "delete_adapter", "id": pos[0]})
	if err != nil {
		return err
	}
	if *c.json {
		return printJSON(raw)
	}
	fmt.Fprintf(stdout, removedLine.Text(), pos[0])
	return nil
}

func schemeTest(args []string) error {
	f, c := newFlags("scheme test")
	pos, err := parse(f, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New(testUsage.Text())
	}
	as, err := listAdapters(c)
	if err != nil {
		return err
	}
	var a *connector.AdapterView
	for i := range as {
		if as[i].ID == pos[0] {
			a = &as[i]
		}
	}
	if a == nil {
		return fmt.Errorf(missingScheme.Text(), pos[0])
	}
	if a.HealthError != "" && a.Health == "unavailable" && strings.HasPrefix(a.HealthError, "invalid configuration") {
		return fmt.Errorf(cannotTest.Text(), a.ID, a.HealthError)
	}
	cfg := connector.AdapterConfig{ID: a.ID, Type: a.Type, Name: a.Name, Provider: a.Provider, BaseURL: a.BaseURL, CodexBin: a.CodexBin, Executable: a.Executable,
		Models: a.Models, ContextWindow: a.ContextWindow, MaxOutputTokens: a.MaxOutputTokens, ReasoningEffort: a.ReasoningEffort,
		Capabilities: a.ConfiguredCapabilities, Concurrency: a.ConfiguredConcurrency, Enabled: true} // the stored key is reused
	raw, err := call(c, map[string]any{"action": "test_adapter", "adapter": cfg})
	if err != nil {
		return err
	}
	var h connector.AdapterHealth
	if err := json.Unmarshal(raw, &h); err != nil {
		return err
	}
	if *c.json {
		if err := printJSON(raw); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(stdout, healthLine.Text(), a.ID, stateLabel(h.Health), stateLabel(h.AuthState), orNone(h.Models))
		if h.Error != "" {
			fmt.Fprintf(stdout, healthError.Text(), diagnostic(h.Error))
		}
	}
	if h.Health != "ready" {
		return errors.New(testFailed.Text())
	}
	return nil
}
