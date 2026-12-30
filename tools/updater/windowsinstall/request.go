package windowsinstall

import (
	"errors"
	"strconv"
	"strings"
)

// Request is populated by the updater *after* refreshing trusted targets.
// Never deserialize this structure directly from an untrusted handoff file.
type Request struct {
	Root, WorkDir, Scope                  string
	Transaction                           string // 32 lower-case hex characters for Apply, not proof of consent
	Current, Version                      string
	Asset, SHA256                         string
	Length                                int64
	CurrentManifestSHA256, ManifestSHA256 string
	PublisherSHA256                       string // SHA-256 of the DER Authenticode signer certificate
	PID                                   uint32
	Created                               int64        // process creation time, Unix nanoseconds
	Ready                                 func() error // acknowledge a pinned desktop process and prepared payload
	Committed                             func() error // check short-lived successful stop receipt after exit
}

var (
	ErrRestart   = errors.New("restart_required")
	ErrRecovered = errors.New("recovered")
	ErrRepair    = errors.New("repair_required")
	ErrCanceled  = errors.New("canceled")
)

func (r Request) distribution() string {
	if r.Scope == "portable" {
		return "portable"
	}
	return "inno"
}

func versionNumber(v string) (uint64, bool) {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return 0, false
	}
	var result uint64
	for _, p := range parts {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || strconv.FormatUint(n, 10) != p {
			return 0, false
		}
		result = result<<16 | n
	}
	return result, true
}

func (r Request) validate() error {
	if r.Transaction != "" && !validTransaction(r.Transaction) {
		return errLayout
	}
	if r.Scope != "portable" && r.Scope != "inno-user" && r.Scope != "inno-machine" {
		return errLayout
	}
	before, ok := versionNumber(r.Current)
	after, valid := versionNumber(r.Version)
	if !ok || !valid || after <= before || !validHash(r.CurrentManifestSHA256) || !validHash(r.ManifestSHA256) ||
		!validHash(r.SHA256) || r.Length <= 0 || r.Length > maxFile || r.Scope != "portable" && !validHash(r.PublisherSHA256) {
		return errPackage
	}
	return nil
}

func (r Request) installerArgs() ([]string, error) {
	var scope string
	switch r.Scope {
	case "inno-machine":
		scope = "/ALLUSERS"
	case "inno-user":
		scope = "/CURRENTUSER"
	default:
		return nil, errLayout
	}
	return []string{scope, "/AVORAUPDATE=" + r.Scope, "/SILENT", "/SP-", "/NORESTART", "/RESTARTEXITCODE=3010", "/NOCLOSEAPPLICATIONS", "/NORESTARTAPPLICATIONS"}, nil
}

func setupOutcome(exit int, old, next bool) error {
	switch {
	case exit == 3010:
		return ErrRestart
	case exit == 0 && next && !old:
		return nil
	case old && !next && (exit == 1223 || exit == 2 || exit == 5):
		return ErrCanceled
	case old && !next:
		return ErrRecovered
	default:
		return ErrRepair
	}
}

type registrationRecord struct {
	scope, root, version   string
	app, location, display string
}

func checkRegistration(root, version, scope string, records map[string]registrationRecord) error {
	if scope == "portable" && len(records) == 0 {
		return nil
	}
	if scope != "inno-user" && scope != "inno-machine" {
		return errLayout
	}
	rec, ok := records[scope]
	if len(records) != 1 || !ok || rec.scope != scope || rec.version != version || rec.display != version ||
		!strings.EqualFold(rec.root, root) || !strings.EqualFold(rec.app, root) || !strings.EqualFold(strings.TrimSuffix(rec.location, `\`), root) {
		return errLayout
	}
	return nil
}
