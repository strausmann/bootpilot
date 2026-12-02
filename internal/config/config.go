// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config reads the Bootpilot settings from environment variables.
//
// Load validates everything it reads and names the offending variable in every error. It never
// puts a value into an error message, because a rejected value may be a secret (a token, a key).
package config

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/strausmann/bootpilot/internal/core"
)

// minKeyBytes is the shortest accepted callback key.
const minKeyBytes = 32

// Names of the selectable inventories, installers and reporters.
const (
	InventoryNetBox = "netbox"
	InventoryStatic = "static"

	InstallerUbuntuAutoinstall = "ubuntu-autoinstall"

	ReporterLog       = "log"
	ReporterSemaphore = "semaphore"
)

// LocalBootRules overrides the local boot variant per manufacturer. Keys are lower case and
// trimmed; look values up with For.
//
// In BOOTPILOT_LOCAL_BOOT_RULES entries are separated by commas, so a manufacturer name cannot
// contain a comma. The last "=" of an entry separates the name from the value.
type LocalBootRules map[string]core.LocalBoot

// For returns the rule for manufacturer, matched without regard to case and surrounding
// spaces, or def when no rule applies.
func (r LocalBootRules) For(manufacturer string, def core.LocalBoot) core.LocalBoot {
	if v, ok := r[normalizeManufacturer(manufacturer)]; ok {
		return v
	}
	return def
}

func normalizeManufacturer(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// SemaphoreSettings is the access to the Semaphore API, used by the semaphore reporter.
type SemaphoreSettings struct {
	URL       *url.URL
	Token     string `json:"-"`
	ProjectID int64
}

// GoString makes %#v print the masked form, not the Go-syntax dump with the token.
func (s SemaphoreSettings) GoString() string { return s.String() }

// String describes the settings without the token.
func (s SemaphoreSettings) String() string {
	return fmt.Sprintf("{URL:%s Token:%s ProjectID:%d}", urlString(s.URL), mask(s.Token), s.ProjectID)
}

// Settings is the complete configuration of one Bootpilot process.
type Settings struct {
	Listen    string
	PublicURL *url.URL
	AssetsURL *url.URL

	Inventory     string
	NetBoxURL     *url.URL
	NetBoxToken   string `json:"-"`
	NetBoxTimeout time.Duration
	StaticFile    string

	CallbackKey []byte `json:"-"`

	MenuTimeout       time.Duration
	ReinstallDeadline time.Duration
	SweepInterval     time.Duration

	LocalBoot      core.LocalBoot
	LocalBootRules LocalBootRules

	Installers []string
	Reporters  []string
	SeedKeys   []string
	Semaphore  SemaphoreSettings
}

// String describes the settings for a log line. Tokens, the callback key and the install keys
// are masked; fmt uses this method for %v and %+v as well.
func (s Settings) String() string {
	return fmt.Sprintf(
		"listen=%s public=%s assets=%s inventory=%s netbox=%s netbox_token=%s netbox_timeout=%s static_file=%s "+
			"callback_key=%s menu_timeout=%s reinstall_deadline=%s sweep_interval=%s local_boot=%s local_boot_rules=%d "+
			"installers=%s reporters=%s seed_keys=%d semaphore=%s",
		s.Listen, urlString(s.PublicURL), urlString(s.AssetsURL), s.Inventory, urlString(s.NetBoxURL),
		mask(s.NetBoxToken), s.NetBoxTimeout, s.StaticFile,
		maskBytes(s.CallbackKey), s.MenuTimeout, s.ReinstallDeadline, s.SweepInterval, s.LocalBoot, len(s.LocalBootRules),
		strings.Join(s.Installers, ","), strings.Join(s.Reporters, ","), len(s.SeedKeys), s.Semaphore,
	)
}

// GoString makes %#v print the masked form, not the Go-syntax dump with the secrets.
func (s Settings) GoString() string { return s.String() }

func mask(v string) string {
	if v == "" {
		return "unset"
	}
	return "***"
}

func maskBytes(v []byte) string {
	if len(v) == 0 {
		return "unset"
	}
	return "***"
}

func urlString(u *url.URL) string {
	if u == nil {
		return "unset"
	}
	return u.String()
}

// loader collects the first error while reading variables, so Load stays linear.
type loader struct {
	getenv func(string) string
	err    error
}

func (l *loader) fail(name, format string, args ...any) {
	if l.err == nil {
		l.err = fmt.Errorf("%s: %s", name, fmt.Sprintf(format, args...))
	}
}

func (l *loader) str(name, def string) string {
	if v := l.getenv(name); v != "" {
		return v
	}
	return def
}

// httpURL parses a required (or, with required false, optional) http or https URL without a
// user part.
func (l *loader) httpURL(name string, required, noQuery bool) *url.URL {
	raw := l.getenv(name)
	if raw == "" {
		if required {
			l.fail(name, "required")
		}
		return nil
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		l.fail(name, "not a valid URL")
	case u.Scheme != "http" && u.Scheme != "https":
		l.fail(name, "scheme must be http or https")
	case u.Host == "":
		l.fail(name, "host missing")
	case u.User != nil:
		l.fail(name, "must not contain a user part")
	case u.Fragment != "":
		l.fail(name, "must not contain a fragment")
	case noQuery && u.RawQuery != "":
		l.fail(name, "must not contain a query string")
	default:
		return u
	}
	return nil
}

// listen reads the listen address: host:port with a numeric port (the host may be empty).
func (l *loader) listen() string {
	const name = "BOOTPILOT_LISTEN"
	addr := l.str(name, ":8080")
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		l.fail(name, "want host:port, for example :8080")
		return addr
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		l.fail(name, "port must be a number from 0 to 65535")
	}
	return addr
}

func (l *loader) duration(name string, def time.Duration) time.Duration {
	raw := l.getenv(name)
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		l.fail(name, "want a positive duration such as 30s")
		return def
	}
	return d
}

// list splits a variable on sep. An empty variable yields def; an empty entry is an error.
func (l *loader) list(name, sep string, def []string) []string {
	raw := l.getenv(name)
	if raw == "" {
		return def
	}
	parts := strings.Split(raw, sep)
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
		if parts[i] == "" {
			l.fail(name, "empty entry in list")
			return def
		}
	}
	return parts
}

func (l *loader) oneOf(name string, parts []string, allowed ...string) {
	for _, p := range parts {
		ok := false
		for _, a := range allowed {
			if p == a {
				ok = true
			}
		}
		if !ok {
			l.fail(name, "unknown entry (allowed: %s)", strings.Join(allowed, ", "))
			return
		}
	}
}

func (l *loader) callbackKey() []byte {
	const name = "BOOTPILOT_CALLBACK_KEY"
	raw := l.getenv(name)
	if raw == "" {
		l.fail(name, "required")
		return nil
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		l.fail(name, "not valid base64")
		return nil
	}
	if len(key) < minKeyBytes {
		l.fail(name, "key must have at least %d bytes", minKeyBytes)
		return nil
	}
	return key
}

func parseLocalBoot(s string) (core.LocalBoot, bool) {
	switch lb := core.LocalBoot(s); lb {
	case core.LocalExit0, core.LocalExit1:
		return lb, true
	}
	return "", false
}

func (l *loader) localBootRules() LocalBootRules {
	const name = "BOOTPILOT_LOCAL_BOOT_RULES"
	raw := l.getenv(name)
	if raw == "" {
		return LocalBootRules{}
	}
	rules := LocalBootRules{}
	for _, entry := range strings.Split(raw, ",") {
		i := strings.LastIndex(entry, "=")
		if i < 0 {
			l.fail(name, "entry without '=' (want <manufacturer>=exit0|exit1)")
			return LocalBootRules{}
		}
		maker := normalizeManufacturer(entry[:i])
		lb, ok := parseLocalBoot(strings.TrimSpace(entry[i+1:]))
		switch {
		case maker == "":
			l.fail(name, "empty manufacturer")
		case !ok:
			l.fail(name, "value must be exit0 or exit1")
		case rules[maker] != "":
			l.fail(name, "manufacturer listed twice")
		}
		if l.err != nil {
			return LocalBootRules{}
		}
		rules[maker] = lb
	}
	return rules
}

func (l *loader) seedKeys() []string {
	const name = "BOOTPILOT_INSTALL_SSH_KEYS"
	keys := l.list(name, "|", nil)
	for _, k := range keys {
		if !core.ValidSSHKey(k) {
			l.fail(name, "entry is not a single-line ssh-ed25519 or ssh-rsa public key")
			return nil
		}
	}
	return keys
}

func (l *loader) semaphore(active bool) SemaphoreSettings {
	if !active {
		return SemaphoreSettings{}
	}
	s := SemaphoreSettings{URL: l.httpURL("BOOTPILOT_SEMAPHORE_URL", true, true)}
	if s.Token = l.getenv("BOOTPILOT_SEMAPHORE_TOKEN"); s.Token == "" {
		l.fail("BOOTPILOT_SEMAPHORE_TOKEN", "required while the semaphore reporter is active")
	}
	const idName = "BOOTPILOT_SEMAPHORE_PROJECT_ID"
	raw := l.getenv(idName)
	if raw == "" {
		l.fail(idName, "required while the semaphore reporter is active")
		return s
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		l.fail(idName, "want a positive number")
		return s
	}
	s.ProjectID = id
	return s
}

// Load reads and validates the settings. getenv is os.Getenv in production.
func Load(getenv func(string) string) (Settings, error) {
	l := &loader{getenv: getenv}
	var s Settings

	s.Listen = l.listen()
	s.PublicURL = l.httpURL("BOOTPILOT_PUBLIC_URL", true, false)
	s.AssetsURL = l.httpURL("BOOTPILOT_ASSETS_URL", true, false)
	s.CallbackKey = l.callbackKey()

	s.Inventory = l.getenv("BOOTPILOT_INVENTORY")
	switch s.Inventory {
	case InventoryNetBox:
		s.NetBoxURL = l.httpURL("BOOTPILOT_NETBOX_URL", true, true)
		if s.NetBoxToken = l.getenv("BOOTPILOT_NETBOX_TOKEN"); s.NetBoxToken == "" {
			l.fail("BOOTPILOT_NETBOX_TOKEN", "required with inventory netbox")
		}
	case InventoryStatic:
		if s.StaticFile = l.getenv("BOOTPILOT_STATIC_FILE"); s.StaticFile == "" {
			l.fail("BOOTPILOT_STATIC_FILE", "required with inventory static")
		}
	case "":
		l.fail("BOOTPILOT_INVENTORY", "required (netbox or static)")
	default:
		l.fail("BOOTPILOT_INVENTORY", "must be netbox or static")
	}
	s.NetBoxTimeout = l.duration("BOOTPILOT_NETBOX_TIMEOUT", 3*time.Second)

	s.MenuTimeout = l.duration("BOOTPILOT_MENU_TIMEOUT", 30*time.Second)
	s.ReinstallDeadline = l.duration("BOOTPILOT_REINSTALL_DEADLINE", 2*time.Hour)
	s.SweepInterval = l.duration("BOOTPILOT_SWEEP_INTERVAL", time.Minute)

	lb, ok := parseLocalBoot(l.str("BOOTPILOT_LOCAL_BOOT", string(core.LocalExit1)))
	if !ok {
		l.fail("BOOTPILOT_LOCAL_BOOT", "must be exit0 or exit1")
	}
	s.LocalBoot = lb
	s.LocalBootRules = l.localBootRules()

	s.Installers = l.list("BOOTPILOT_INSTALLERS", ",", []string{InstallerUbuntuAutoinstall})
	l.oneOf("BOOTPILOT_INSTALLERS", s.Installers, InstallerUbuntuAutoinstall)
	s.Reporters = l.list("BOOTPILOT_REPORTERS", ",", []string{ReporterLog})
	l.oneOf("BOOTPILOT_REPORTERS", s.Reporters, ReporterLog, ReporterSemaphore)
	s.SeedKeys = l.seedKeys()

	semaphoreOn := false
	for _, r := range s.Reporters {
		semaphoreOn = semaphoreOn || r == ReporterSemaphore
	}
	s.Semaphore = l.semaphore(semaphoreOn)

	if l.err != nil {
		return Settings{}, l.err
	}
	return s, nil
}
