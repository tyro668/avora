package main

import (
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// The root is public, built into a trusted seed. No runtime overrides, not
// even via environment or command line. A source checkout has no trust root.
//
//go:embed trust/README.txt trust/root*.json*
var trust embed.FS
var version, product, build, official string

const base = "https://raw.githubusercontent.com/tyro668/avora/update-metadata/"
const assets = "https://github.com/tyro668/avora/releases/download/"
const stable = "channels/stable.json"
const maxPackage = 512 << 20
const maxChannel = 96 << 10

// A rule authorizes one installation type, never an executable instruction.
type rule struct {
	Schema        int               `json:"schema"`
	Channel       string            `json:"channel"`
	Version       string            `json:"version"`
	Tag           string            `json:"tag"`
	Product       string            `json:"product"`
	Platform      string            `json:"platform"`
	Distribution  string            `json:"distribution"`
	MinFrom       string            `json:"minFrom"`
	MinUpdater    int               `json:"minUpdater"`
	Migration     string            `json:"migration"`
	InstallMode   string            `json:"installMode"`
	Target        string            `json:"target"`
	Notes         map[string]string `json:"notes"`
	Build         string            `json:"build,omitempty"`
	Manifest      string            `json:"manifestSHA256,omitempty"`
	FromManifests map[string]string `json:"fromManifests,omitempty"`
	Publisher     string            `json:"publisherSHA256,omitempty"`
	Signature     string            `json:"edSignature,omitempty"`
}

type candidate struct {
	rule
	Length int64  `json:"length"`
	SHA256 string `json:"sha256"`
	URL    string `json:"url"`
	Feed   string `json:"feedURL,omitempty"`
	ID     string `json:"id"`
}

type identity struct{ current, product, platform, distribution, build string }

func local(dist string) identity {
	platform := runtime.GOOS + "-" + runtime.GOARCH
	if product == "desktop" {
		if runtime.GOOS == "darwin" {
			switch runtime.GOARCH {
			case "arm64":
				platform = "macos-arm64"
			case "amd64":
				platform = "macos-x64"
			}
		} else if runtime.GOOS == "windows" && runtime.GOARCH == "amd64" {
			platform = "windows-x64"
		}
	}
	return identity{version, product, platform, dist, build}
}

var numeric = regexp.MustCompile(`^(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})$`)

func semver(v string) int64 {
	if !numeric.MatchString(v) {
		return -1
	}
	var key int64
	for _, p := range strings.Split(v, ".") {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil {
			return -1
		}
		key = key<<16 | int64(n)
	}
	return key
}
func (r rule) matches(i identity) bool {
	return r.Product == i.product && r.Platform == i.platform && r.Distribution == i.distribution
}
func validNote(s string) bool {
	return s != "" && len(s) <= 2048 && strings.IndexFunc(s, func(r rune) bool {
		return r < 32 && r != '\n' || r == 127 || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069)
	}) < 0
}

var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (r rule) allowed(i identity) bool {
	if !r.matches(i) || r.Schema != 2 || r.Channel != "stable" || r.MinUpdater != 1 || r.Migration != "compatible" {
		return false
	}
	if semver(r.Version) < 0 || semver(i.current) < 0 || semver(r.MinFrom) < 0 || semver(r.MinFrom) > semver(i.current) {
		return false
	}
	if r.Tag != "v"+r.Version && r.Tag != r.Version {
		return false
	}
	if len(r.Notes) != 2 || !validNote(r.Notes["en"]) || !validNote(r.Notes["zh"]) {
		return false
	}
	var name, mode string
	switch r.Distribution {
	case "user-cli":
		if r.Product != "cli" {
			return false
		}
		ext := "tar.gz"
		if strings.HasPrefix(r.Platform, "windows-") {
			ext = "zip"
		}
		name = fmt.Sprintf("avora-cli-%s-%s.%s", r.Version, r.Platform, ext)
		mode = "user-cli"
	case "sparkle", "adhoc":
		if r.Product != "desktop" || (r.Platform != "macos-arm64" && r.Platform != "macos-x64") {
			return false
		}
		n, e := strconv.ParseUint(r.Build, 10, 32)
		before, e2 := strconv.ParseUint(i.build, 10, 32)
		sig, e3 := base64.StdEncoding.DecodeString(r.Signature)
		if e != nil || e2 != nil || e3 != nil || len(sig) != 64 || n <= before || before == 0 ||
			strconv.FormatUint(n, 10) != r.Build || base64.StdEncoding.EncodeToString(sig) != r.Signature {
			return false
		}
		name = "Avora-" + r.Version + "-" + r.Platform + ".zip"
		mode = r.Distribution
	case "portable", "inno-user", "inno-machine":
		if r.Product != "desktop" || r.Platform != "windows-x64" {
			return false
		}
		// Neither a local marker nor a downloaded package gets to assert
		// which files the previous build owned or who may replace them.
		if !digestPattern.MatchString(r.FromManifests[i.current]) || !digestPattern.MatchString(r.Manifest) {
			return false
		}
		if r.Distribution != "portable" && !digestPattern.MatchString(r.Publisher) {
			return false
		}
		name = "Avora-" + r.Version + "-windows-x64"
		if r.Distribution == "portable" {
			mode = "portable"
			name += ".zip"
		} else {
			mode = "inno-managed"
			name += "-setup.exe"
		}
	default:
		return false
	}
	return mode == r.InstallMode && r.Target == r.Tag+"/"+name
}
func bind(r rule, length int64, sum []byte) (*candidate, error) {
	if length <= 0 || length > maxPackage || len(sum) != sha256.Size {
		return nil, untrusted
	}
	c := candidate{rule: r, Length: length, SHA256: hex.EncodeToString(sum), URL: assets + r.Target}
	if r.Distribution == "sparkle" {
		c.Feed = base + "sparkle/" + c.SHA256 + "/appcast.xml"
	}
	data, err := json.Marshal(c)
	if err != nil {
		return nil, untrusted
	}
	c.ID = fmt.Sprintf("%x", sha256.Sum256(data))
	return &c, nil
}
