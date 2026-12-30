package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tyro668/avora/internal/i18n"
)

type problem string

func (p problem) Error() string { return string(p) }

const (
	disabled  problem = "not_configured"
	untrusted problem = "untrusted"
	ioFailure problem = "io_error"
	offline   problem = "offline"
	busy      problem = "busy"
	external  problem = "managed_elsewhere"
	revoked   problem = "revoked"
	manual    problem = "repair_required"
)

var commit string

type result struct {
	Transaction string     `json:"transaction,omitempty"`
	CandidateID string     `json:"candidateID,omitempty"`
	Product     string     `json:"product,omitempty"`
	Build       string     `json:"build,omitempty"`
	Commit      string     `json:"commit,omitempty"`
	State       string     `json:"state"`
	Current     string     `json:"current"`
	Next        *candidate `json:"candidate,omitempty"`
	Last        string     `json:"last,omitempty"`
	Disk        string     `json:"disk,omitempty"`
	Running     string     `json:"running,omitempty"`
}

func code(state string) int {
	switch state {
	case "available", "up_to_date", "downloaded", "updated", "ready", "status", "armed", "installed", "identity":
		return 0
	case "confirmation_required", "cancelled", "usage":
		return 10
	case "busy", "delivery_pending":
		return 11
	case "not_configured", "managed_elsewhere", "permission_required":
		return 12
	case "untrusted", "revoked":
		return 13
	case "offline", "io_error":
		return 14
	default:
		return 15
	}
}
func reason(e error) string {
	var p problem
	if errors.As(e, &p) {
		return string(p)
	}
	return string(ioFailure)
}
func main() {
	args := os.Args[1:]
	jsonMode := product == "desktop" || len(args) == 1 && args[0] == "identity"
	for _, s := range args {
		if s == "--json" {
			jsonMode = true
		}
	}
	r := run(args)
	r.Current = version
	if code(r.State) != 0 {
		r.Next = nil
	}
	if jsonMode {
		_ = json.NewEncoder(os.Stdout).Encode(r)
	} else {
		fmt.Println(label(r.State))
		if r.Current != "" {
			fmt.Printf("Avora %s\n", r.Current)
		}
		if r.Next != nil {
			describe(r.Next)
		}
		if r.Last != "" {
			fmt.Println(label(r.Last))
		}
	}
	os.Exit(code(r.State))
}
func describe(c *candidate) {
	lang := "en"
	if i18n.Chinese(i18n.EnvironmentLocale()) {
		lang = "zh"
	}
	fmt.Printf("%s → %s · %s · %.1f MiB\n%s\n", version, c.Version, c.Platform, float64(c.Length)/(1<<20), c.Notes[lang])
}

func privateDir() (string, error) {
	base, e := os.UserConfigDir()
	if e != nil {
		return "", e
	}
	dir := filepath.Join(base, "avora-updates", product)
	if e = os.MkdirAll(dir, 0700); e != nil {
		return "", e
	}
	if !private(dir) {
		return "", external
	}
	return dir, nil
}
func run(args []string) result {
	if len(args) == 1 && args[0] == "identity" {
		return result{State: "identity", Product: product, Build: build, Commit: commit}
	}
	if product != "cli" && product != "desktop" {
		return result{State: string(disabled)}
	}
	dir, err := privateDir()
	if err != nil {
		return result{State: reason(err)}
	}
	if len(args) > 0 && args[0] == "status" && (len(args) == 1 || len(args) == 2 && args[1] == "--json") {
		return status(dir)
	}
	if product == "desktop" && len(args) > 0 && (args[0] == "mac-start" || args[0] == "mac-confirm") {
		return macReceipt(dir, args)
	}
	if len(args) > 0 && args[0] == "resume-install" && product == "desktop" {
		return result{State: resumeInstall(context.Background(), dir, args[1:])}
	}
	release, e := lock(filepath.Join(dir, "update.lock"))
	if e != nil {
		return result{State: string(busy)}
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	if product == "cli" && len(args) > 0 && args[0] == "install-user" && (len(args) == 1 || len(args) == 2 && args[1] == "--json") {
		return result{State: bootstrap()}
	}
	dist := "user-cli"
	if product == "desktop" {
		dist = desktopDistribution()
		if dist == "" {
			return result{State: string(external)}
		}
	}
	i := local(dist)
	find := func() (*candidate, error) { return lookup(ctx, dir, i) }
	opt, ok := parseArgs(args)
	if !ok {
		return result{State: "usage"}
	}
	c, e := find()
	if e != nil {
		return result{State: reason(e)}
	}
	if c == nil {
		if opt.id != "" {
			return result{State: string(revoked)}
		}
		return result{State: "up_to_date"}
	}
	if opt.id != "" && c.ID != opt.id {
		return result{State: string(revoked)}
	}
	r := result{State: "available", Next: c}
	if opt.op == "check" {
		return r
	}
	if product == "cli" && opt.op == "apply" {
		if !opt.machine && !opt.yes && !opt.service && canOfferService() {
			opt.service = true
		}
		if s := authorize(opt, c); s != "" {
			return result{State: s}
		}
	}
	if product == "desktop" && opt.id == "" {
		return result{State: "usage"}
	}
	var path string
	if dist != "sparkle" {
		path, e = download(ctx, c, dir)
		if e != nil {
			return result{State: reason(e)}
		}
	}
	// Fail before quiescing the kernel. TUF authenticates the route and hash;
	// the second approval covers the exact ZIP, not its extracted file list.
	if dist == "adhoc" && !signedArchive(path, c, macPublicKey) {
		return result{State: string(untrusted)}
	}
	if opt.op == "download" {
		r.State = "downloaded"
		return r
	}
	recheck := func() error {
		latest, e := find()
		if e != nil {
			return e
		}
		if latest == nil || latest.ID != c.ID {
			return revoked
		}
		if dist != "sparkle" && !verified(path, c) {
			return untrusted
		}
		return ctx.Err()
	}
	if product == "desktop" {
		if opt.op != "handoff" {
			return result{State: "usage"}
		}
		if e = recheck(); e != nil {
			return result{State: reason(e)}
		}
		r.State = handoff(dir, c, path, opt)
		return r
	}
	if opt.op != "apply" {
		return result{State: "usage"}
	}
	r.State = applyCLI(ctx, c, path, dir, opt, recheck)
	return r
}

type options struct {
	op, id, transaction, to     string
	pid                         int
	yes, service, idle, machine bool
}

func parseArgs(args []string) (options, bool) {
	o := options{op: "apply"}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		o.op = args[0]
		args = args[1:]
	}
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		switch a {
		case "--yes":
			o.yes = true
		case "--restart-service":
			o.service = true
		case "--when-idle":
			o.idle = true
		case "--json":
			o.machine = true
		case "--to", "--id", "--pid", "--transaction":
			if len(args) == 0 {
				return o, false
			}
			v := args[0]
			args = args[1:]
			switch a {
			case "--to":
				o.to = v
			case "--id":
				o.id = v
			case "--transaction":
				o.transaction = v
			case "--pid":
				if _, e := fmt.Sscan(v, &o.pid); e != nil {
					return o, false
				}
			}
		default:
			return o, false
		}
	}
	return o, o.op == "check" || o.op == "download" || o.op == "apply" || o.op == "handoff" && product == "desktop"
}
