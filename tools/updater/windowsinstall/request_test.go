package windowsinstall

import (
	"slices"
	"strings"
	"testing"
)

func TestInstallerScope(t *testing.T) {
	for scope, flag := range map[string]string{"inno-machine": "/ALLUSERS", "inno-user": "/CURRENTUSER", "portable": "", "": "", "inno-user /DIR=unsafe": ""} {
		r := Request{Scope: scope, Root: `C:\unsafe /LOADINF=x`}
		args, err := r.installerArgs()
		if flag == "" {
			if err == nil {
				t.Fatal("accepted invalid scope")
			}
			continue
		}
		if err != nil || args[0] != flag || len(args) != 8 {
			t.Fatal(args, err)
		}
		for _, required := range []string{"/SP-", "/SILENT", "/NORESTART", "/NOCLOSEAPPLICATIONS", "/NORESTARTAPPLICATIONS", "/RESTARTEXITCODE=3010", "/AVORAUPDATE=" + scope} {
			if !slices.Contains(args, required) {
				t.Fatal(args)
			}
		}
		if strings.Contains(strings.Join(args, " "), "unsafe") {
			t.Fatal(args)
		}
	}
}

func TestReconcileInno(t *testing.T) {
	for _, tc := range []struct {
		exit      int
		old, next bool
		want      error
	}{
		{0, false, true, nil}, {3010, false, true, ErrRestart}, {3010, false, false, ErrRestart}, {1223, true, false, ErrCanceled}, {2, true, false, ErrCanceled},
		{4, true, false, ErrRecovered}, {0, false, false, ErrRepair}, {5, false, false, ErrRepair}, {1, false, true, ErrRepair}, {0, true, true, ErrRepair},
	} {
		if got := setupOutcome(tc.exit, tc.old, tc.next); got != tc.want {
			t.Fatal(tc, got)
		}
	}
}

func TestRefuseBadRequest(t *testing.T) {
	pin := hashBytes(nil)
	r := Request{Current: "2.9.1", Version: "2.10.0", Scope: "inno-user", Length: 1, SHA256: pin, CurrentManifestSHA256: pin, ManifestSHA256: pin, PublisherSHA256: pin}
	if err := r.validate(); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Request){func(p *Request) { p.Version = "2.9.1" }, func(p *Request) { p.Version = "2.9.0" }, func(p *Request) { p.Version = "2.09.3" }, func(p *Request) { p.Version = "2.65536.0" }, func(p *Request) { p.PublisherSHA256 = "" }, func(p *Request) { p.CurrentManifestSHA256 = "" }, func(p *Request) { p.ManifestSHA256 = "" }, func(p *Request) { p.Length = 0 }, func(p *Request) { p.Scope = "inno" }} {
		q := r
		mutate(&q)
		if err := q.validate(); err == nil {
			t.Fatal(q.Scope, q.Version)
		}
	}
}

func TestRegistryAgreement(t *testing.T) {
	const root = `C:\Avora`
	const version = "2.1.2"
	rec := registrationRecord{"inno-user", root, version, root, `c:\avora\`, version}
	machine := rec
	machine.scope = "inno-machine"
	if checkRegistration(root, version, "portable", nil) != nil {
		t.Fatal("unexpected registration")
	}
	for _, r := range []registrationRecord{rec, machine} {
		other := "inno-machine"
		if r.scope == other {
			other = "inno-user"
		}
		records := map[string]registrationRecord{r.scope: r}
		if checkRegistration(root, version, r.scope, records) != nil {
			t.Fatal(r)
		}
		if checkRegistration(root, version, other, records) == nil || checkRegistration(root, version, r.scope, nil) == nil || checkRegistration(root, version, "portable", records) == nil {
			t.Fatal("wrong scope")
		}
		for _, mutate := range []func(*registrationRecord){func(p *registrationRecord) { p.scope = other }, func(p *registrationRecord) { p.root = "" }, func(p *registrationRecord) { p.location = `D:\Avora` }, func(p *registrationRecord) { p.app = `C:\..\Avora` }, func(p *registrationRecord) { p.display = "" }, func(p *registrationRecord) { p.version = "0.0.1" }} {
			wrong := r
			mutate(&wrong)
			records[r.scope] = wrong
			if checkRegistration(root, version, r.scope, records) == nil {
				t.Fatal(wrong)
			}
		}
		if checkRegistration(root, version, r.scope, map[string]registrationRecord{rec.scope: rec, machine.scope: machine}) == nil {
			t.Fatal("conflicting installs")
		}
	}
}
