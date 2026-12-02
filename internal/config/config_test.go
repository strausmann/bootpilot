// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/strausmann/bootpilot/internal/core"
)

const (
	testKeyA = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEXAMPLEEXAMPLEEXAMPLEEXAMPLEEXAMPLE0001 node-test"
	testKeyB = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQEXAMPLEEXAMPLE0002"
)

func goodKey() string { return base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))) }

// minimalEnv is the smallest valid configuration: the static inventory and the log reporter.
func minimalEnv() map[string]string {
	return map[string]string{
		"BOOTPILOT_PUBLIC_URL":   "http://192.0.2.10:8081",
		"BOOTPILOT_ASSETS_URL":   "http://192.0.2.10:8082",
		"BOOTPILOT_INVENTORY":    "static",
		"BOOTPILOT_STATIC_FILE":  "/data/inventory.json",
		"BOOTPILOT_CALLBACK_KEY": goodKey(),
	}
}

func getenvOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func with(base map[string]string, kv ...string) map[string]string {
	out := make(map[string]string, len(base)+len(kv)/2)
	for k, v := range base {
		out[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}

func without(base map[string]string, keys ...string) map[string]string {
	out := with(base)
	for _, k := range keys {
		delete(out, k)
	}
	return out
}

func TestLoadDefaults(t *testing.T) {
	s, err := Load(getenvOf(minimalEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.Listen != ":8080" {
		t.Errorf("Listen = %q", s.Listen)
	}
	if s.PublicURL.String() != "http://192.0.2.10:8081" || s.AssetsURL.String() != "http://192.0.2.10:8082" {
		t.Errorf("URLs = %v, %v", s.PublicURL, s.AssetsURL)
	}
	if s.Inventory != "static" || s.StaticFile != "/data/inventory.json" {
		t.Errorf("inventory = %q, %q", s.Inventory, s.StaticFile)
	}
	if len(s.CallbackKey) != 32 {
		t.Errorf("CallbackKey len = %d", len(s.CallbackKey))
	}
	if s.MenuTimeout != 30*time.Second || s.ReinstallDeadline != 2*time.Hour || s.SweepInterval != time.Minute {
		t.Errorf("durations = %v %v %v", s.MenuTimeout, s.ReinstallDeadline, s.SweepInterval)
	}
	if s.NetBoxTimeout != 3*time.Second {
		t.Errorf("NetBoxTimeout = %v", s.NetBoxTimeout)
	}
	if s.LocalBoot != core.LocalExit1 {
		t.Errorf("LocalBoot = %q", s.LocalBoot)
	}
	if len(s.LocalBootRules) != 0 {
		t.Errorf("LocalBootRules = %v", s.LocalBootRules)
	}
	if got := strings.Join(s.Installers, ","); got != "ubuntu-autoinstall" {
		t.Errorf("Installers = %q", got)
	}
	if got := strings.Join(s.Reporters, ","); got != "log" {
		t.Errorf("Reporters = %q", got)
	}
	if len(s.SeedKeys) != 0 {
		t.Errorf("SeedKeys = %v", s.SeedKeys)
	}
}

func TestLoadFull(t *testing.T) {
	env := with(minimalEnv(),
		"BOOTPILOT_LISTEN", ":9000",
		"BOOTPILOT_PUBLIC_URL", "https://boot.example.com",
		"BOOTPILOT_INVENTORY", "netbox",
		"BOOTPILOT_NETBOX_URL", "http://netbox:8080",
		"BOOTPILOT_NETBOX_TOKEN", "nb-token-value",
		"BOOTPILOT_NETBOX_TIMEOUT", "5s",
		"BOOTPILOT_MENU_TIMEOUT", "45s",
		"BOOTPILOT_REINSTALL_DEADLINE", "90m",
		"BOOTPILOT_SWEEP_INTERVAL", "30s",
		"BOOTPILOT_LOCAL_BOOT", "exit0",
		"BOOTPILOT_LOCAL_BOOT_RULES", "Dell Inc.=exit0,QEMU=exit1",
		"BOOTPILOT_REPORTERS", "log,semaphore",
		"BOOTPILOT_INSTALL_SSH_KEYS", testKeyA+"|"+testKeyB,
		"BOOTPILOT_SEMAPHORE_URL", "http://192.0.2.20:3000",
		"BOOTPILOT_SEMAPHORE_TOKEN", "sem-token-value",
		"BOOTPILOT_SEMAPHORE_PROJECT_ID", "7",
	)
	s, err := Load(getenvOf(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.Listen != ":9000" || s.PublicURL.Scheme != "https" {
		t.Errorf("Listen/PublicURL = %q %v", s.Listen, s.PublicURL)
	}
	if s.NetBoxURL.String() != "http://netbox:8080" || s.NetBoxToken != "nb-token-value" || s.NetBoxTimeout != 5*time.Second {
		t.Errorf("netbox = %v %q %v", s.NetBoxURL, s.NetBoxToken, s.NetBoxTimeout)
	}
	if s.MenuTimeout != 45*time.Second || s.ReinstallDeadline != 90*time.Minute || s.SweepInterval != 30*time.Second {
		t.Errorf("durations = %v %v %v", s.MenuTimeout, s.ReinstallDeadline, s.SweepInterval)
	}
	if s.LocalBoot != core.LocalExit0 {
		t.Errorf("LocalBoot = %q", s.LocalBoot)
	}
	if got := s.LocalBootRules.For("Dell Inc.", core.LocalExit1); got != core.LocalExit0 {
		t.Errorf("rule Dell = %q", got)
	}
	if len(s.SeedKeys) != 2 || s.SeedKeys[0] != testKeyA || s.SeedKeys[1] != testKeyB {
		t.Errorf("SeedKeys = %v", s.SeedKeys)
	}
	if s.Semaphore.URL.String() != "http://192.0.2.20:3000" || s.Semaphore.Token != "sem-token-value" || s.Semaphore.ProjectID != 7 {
		t.Errorf("Semaphore = %+v", s.Semaphore)
	}
	if got := strings.Join(s.Reporters, ","); got != "log,semaphore" {
		t.Errorf("Reporters = %q", got)
	}
}

func TestLoad(t *testing.T) {
	semOK := []string{
		"BOOTPILOT_REPORTERS", "log,semaphore",
		"BOOTPILOT_SEMAPHORE_URL", "http://192.0.2.20:3000",
		"BOOTPILOT_SEMAPHORE_TOKEN", "sem-token-value",
		"BOOTPILOT_SEMAPHORE_PROJECT_ID", "7",
	}
	netboxOK := []string{
		"BOOTPILOT_INVENTORY", "netbox",
		"BOOTPILOT_NETBOX_URL", "http://netbox:8080",
		"BOOTPILOT_NETBOX_TOKEN", "nb-token-value",
	}
	short := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 16)))
	almost := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 31)))

	tests := []struct {
		name string
		env  map[string]string
		want string // substring of the error, which must name the variable
	}{
		{"missing public url", without(minimalEnv(), "BOOTPILOT_PUBLIC_URL"), "BOOTPILOT_PUBLIC_URL"},
		{"missing assets url", without(minimalEnv(), "BOOTPILOT_ASSETS_URL"), "BOOTPILOT_ASSETS_URL"},
		{"missing callback key", without(minimalEnv(), "BOOTPILOT_CALLBACK_KEY"), "BOOTPILOT_CALLBACK_KEY"},
		{"missing inventory", without(minimalEnv(), "BOOTPILOT_INVENTORY"), "BOOTPILOT_INVENTORY"},
		{"unknown inventory", with(minimalEnv(), "BOOTPILOT_INVENTORY", "csv"), "BOOTPILOT_INVENTORY"},
		{"key of 16 bytes", with(minimalEnv(), "BOOTPILOT_CALLBACK_KEY", short), "BOOTPILOT_CALLBACK_KEY"},
		{"key of 31 bytes", with(minimalEnv(), "BOOTPILOT_CALLBACK_KEY", almost), "BOOTPILOT_CALLBACK_KEY"},
		{"key not base64", with(minimalEnv(), "BOOTPILOT_CALLBACK_KEY", "%%%not-base64%%%"), "BOOTPILOT_CALLBACK_KEY"},
		{"ftp url", with(minimalEnv(), "BOOTPILOT_PUBLIC_URL", "ftp://192.0.2.10/x"), "BOOTPILOT_PUBLIC_URL"},
		{"tftp assets url", with(minimalEnv(), "BOOTPILOT_ASSETS_URL", "tftp://192.0.2.10/"), "BOOTPILOT_ASSETS_URL"},
		{"url with user part", with(minimalEnv(), "BOOTPILOT_PUBLIC_URL", "http://user@192.0.2.10:8081"), "BOOTPILOT_PUBLIC_URL"},
		{"url with password", with(minimalEnv(), "BOOTPILOT_ASSETS_URL", "http://user:pw@192.0.2.10"), "BOOTPILOT_ASSETS_URL"},
		{"url without host", with(minimalEnv(), "BOOTPILOT_PUBLIC_URL", "http:///x"), "BOOTPILOT_PUBLIC_URL"},
		{"relative url", with(minimalEnv(), "BOOTPILOT_PUBLIC_URL", "192.0.2.10:8081"), "BOOTPILOT_PUBLIC_URL"},
		{"local boot sanboot", with(minimalEnv(), "BOOTPILOT_LOCAL_BOOT", "sanboot"), "BOOTPILOT_LOCAL_BOOT"},
		{"local boot rule value reboot", with(minimalEnv(), "BOOTPILOT_LOCAL_BOOT_RULES", "Dell Inc.=reboot"), "BOOTPILOT_LOCAL_BOOT_RULES"},
		{"local boot rule without equals", with(minimalEnv(), "BOOTPILOT_LOCAL_BOOT_RULES", "Dell Inc."), "BOOTPILOT_LOCAL_BOOT_RULES"},
		{"local boot rule empty name", with(minimalEnv(), "BOOTPILOT_LOCAL_BOOT_RULES", "=exit0"), "BOOTPILOT_LOCAL_BOOT_RULES"},
		{"local boot rule duplicate", with(minimalEnv(), "BOOTPILOT_LOCAL_BOOT_RULES", "Dell Inc.=exit0,dell inc.=exit1"), "BOOTPILOT_LOCAL_BOOT_RULES"},
		{"ssh key with newline", with(minimalEnv(), "BOOTPILOT_INSTALL_SSH_KEYS", testKeyA+"\nssh-ed25519 AAAA"), "BOOTPILOT_INSTALL_SSH_KEYS"},
		{"ssh key without ssh prefix", with(minimalEnv(), "BOOTPILOT_INSTALL_SSH_KEYS", "AAAAC3NzaC1lZDI1NTE5AAAAIEXAMPLE"), "BOOTPILOT_INSTALL_SSH_KEYS"},
		{"ssh key list with empty entry", with(minimalEnv(), "BOOTPILOT_INSTALL_SSH_KEYS", testKeyA+"||"+testKeyB), "BOOTPILOT_INSTALL_SSH_KEYS"},
		{"semaphore without token", with(minimalEnv(), append(semOK, "BOOTPILOT_SEMAPHORE_TOKEN", "")...), "BOOTPILOT_SEMAPHORE_TOKEN"},
		{"semaphore without url", with(minimalEnv(), append(semOK, "BOOTPILOT_SEMAPHORE_URL", "")...), "BOOTPILOT_SEMAPHORE_URL"},
		{"semaphore without project", with(minimalEnv(), append(semOK, "BOOTPILOT_SEMAPHORE_PROJECT_ID", "")...), "BOOTPILOT_SEMAPHORE_PROJECT_ID"},
		{"semaphore project zero", with(minimalEnv(), append(semOK, "BOOTPILOT_SEMAPHORE_PROJECT_ID", "0")...), "BOOTPILOT_SEMAPHORE_PROJECT_ID"},
		{"semaphore project not a number", with(minimalEnv(), append(semOK, "BOOTPILOT_SEMAPHORE_PROJECT_ID", "x")...), "BOOTPILOT_SEMAPHORE_PROJECT_ID"},
		{"semaphore url with user part", with(minimalEnv(), append(semOK, "BOOTPILOT_SEMAPHORE_URL", "http://u@192.0.2.20")...), "BOOTPILOT_SEMAPHORE_URL"},
		{"netbox url with query", with(minimalEnv(), append(netboxOK, "BOOTPILOT_NETBOX_URL", "http://netbox:8080/?x=1")...), "BOOTPILOT_NETBOX_URL: must not contain a query string"},
		{"semaphore url with query", with(minimalEnv(), append(semOK, "BOOTPILOT_SEMAPHORE_URL", "http://192.0.2.20:3000/?x=1")...), "BOOTPILOT_SEMAPHORE_URL: must not contain a query string"},
		{"listen without port", with(minimalEnv(), "BOOTPILOT_LISTEN", "localhost"), "BOOTPILOT_LISTEN"},
		{"listen port not a number", with(minimalEnv(), "BOOTPILOT_LISTEN", ":http"), "BOOTPILOT_LISTEN"},
		{"listen port too large", with(minimalEnv(), "BOOTPILOT_LISTEN", ":70000"), "BOOTPILOT_LISTEN"},
		{"listen bare number", with(minimalEnv(), "BOOTPILOT_LISTEN", "8080"), "BOOTPILOT_LISTEN"},
		{"netbox without url", with(minimalEnv(), "BOOTPILOT_INVENTORY", "netbox", "BOOTPILOT_NETBOX_TOKEN", "t"), "BOOTPILOT_NETBOX_URL"},
		{"netbox without token", with(minimalEnv(), "BOOTPILOT_INVENTORY", "netbox", "BOOTPILOT_NETBOX_URL", "http://netbox:8080"), "BOOTPILOT_NETBOX_TOKEN"},
		{"netbox url with user part", with(minimalEnv(), append(netboxOK, "BOOTPILOT_NETBOX_URL", "http://u@netbox:8080")...), "BOOTPILOT_NETBOX_URL"},
		{"static without file", without(minimalEnv(), "BOOTPILOT_STATIC_FILE"), "BOOTPILOT_STATIC_FILE"},
		{"unknown installer", with(minimalEnv(), "BOOTPILOT_INSTALLERS", "debian"), "BOOTPILOT_INSTALLERS"},
		{"unknown reporter", with(minimalEnv(), "BOOTPILOT_REPORTERS", "mail"), "BOOTPILOT_REPORTERS"},
		{"empty installer entry", with(minimalEnv(), "BOOTPILOT_INSTALLERS", "ubuntu-autoinstall,"), "BOOTPILOT_INSTALLERS"},
		{"bad menu timeout", with(minimalEnv(), "BOOTPILOT_MENU_TIMEOUT", "soon"), "BOOTPILOT_MENU_TIMEOUT"},
		{"zero deadline", with(minimalEnv(), "BOOTPILOT_REINSTALL_DEADLINE", "0s"), "BOOTPILOT_REINSTALL_DEADLINE"},
		{"negative sweep", with(minimalEnv(), "BOOTPILOT_SWEEP_INTERVAL", "-1m"), "BOOTPILOT_SWEEP_INTERVAL"},
		{"bad netbox timeout", with(minimalEnv(), "BOOTPILOT_NETBOX_TIMEOUT", "x"), "BOOTPILOT_NETBOX_TIMEOUT"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(getenvOf(tc.env))
			if err == nil {
				t.Fatal("Load succeeded, want error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not name %s", err, tc.want)
			}
		})
	}
}

func TestLoadErrorsDoNotLeakValues(t *testing.T) {
	env := with(minimalEnv(),
		"BOOTPILOT_INVENTORY", "netbox",
		"BOOTPILOT_NETBOX_URL", "http://netbox:8080",
		"BOOTPILOT_NETBOX_TOKEN", "nb-secret-token",
		"BOOTPILOT_CALLBACK_KEY", "not-valid-base64-secret!!",
	)
	_, err := Load(getenvOf(env))
	if err == nil {
		t.Fatal("want error")
	}
	for _, secret := range []string{"nb-secret-token", "not-valid-base64-secret"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error leaks %q: %v", secret, err)
		}
	}
}

// Every variable that is validated must keep its rejected value out of the error: a value that
// fails validation may be a secret that was put in the wrong variable.
func TestLoadRejectedValuesStayOutOfErrors(t *testing.T) {
	const secret = "marker-for-rejected-value"
	for _, name := range []string{
		"BOOTPILOT_PUBLIC_URL", "BOOTPILOT_ASSETS_URL", "BOOTPILOT_INVENTORY", "BOOTPILOT_NETBOX_TIMEOUT",
		"BOOTPILOT_MENU_TIMEOUT", "BOOTPILOT_LOCAL_BOOT", "BOOTPILOT_LOCAL_BOOT_RULES", "BOOTPILOT_INSTALLERS",
		"BOOTPILOT_REPORTERS", "BOOTPILOT_INSTALL_SSH_KEYS", "BOOTPILOT_CALLBACK_KEY", "BOOTPILOT_LISTEN",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(getenvOf(with(minimalEnv(), name, secret)))
			if err == nil {
				t.Fatal("want error")
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error leaks the rejected value: %v", err)
			}
		})
	}
	// A rejected query string may carry a token; the error must not repeat it.
	t.Run("netbox url query", func(t *testing.T) {
		env := with(minimalEnv(), "BOOTPILOT_INVENTORY", "netbox", "BOOTPILOT_NETBOX_TOKEN", "t",
			"BOOTPILOT_NETBOX_URL", "http://netbox:8080/?token="+secret)
		if _, err := Load(getenvOf(env)); err == nil || strings.Contains(err.Error(), secret) {
			t.Errorf("err = %v", err)
		}
	})
	semaphore := with(minimalEnv(), "BOOTPILOT_REPORTERS", "semaphore",
		"BOOTPILOT_SEMAPHORE_URL", "http://192.0.2.20:3000", "BOOTPILOT_SEMAPHORE_TOKEN", "t")
	t.Run("semaphore url query", func(t *testing.T) {
		env := with(semaphore, "BOOTPILOT_SEMAPHORE_URL", "http://192.0.2.20:3000/?token="+secret)
		if _, err := Load(getenvOf(env)); err == nil || strings.Contains(err.Error(), secret) {
			t.Errorf("err = %v", err)
		}
	})
	for _, name := range []string{"BOOTPILOT_SEMAPHORE_URL", "BOOTPILOT_SEMAPHORE_PROJECT_ID"} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(getenvOf(with(semaphore, name, secret)))
			if err == nil || strings.Contains(err.Error(), secret) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestLoadListenAccepted(t *testing.T) {
	for _, addr := range []string{"[::1]:8080", ":8080", "192.0.2.10:0", "localhost:65535"} {
		s, err := Load(getenvOf(with(minimalEnv(), "BOOTPILOT_LISTEN", addr)))
		if err != nil || s.Listen != addr {
			t.Errorf("%q: Listen = %q, err = %v", addr, s.Listen, err)
		}
	}
}

func TestLocalBootRulesFor(t *testing.T) {
	rules := LocalBootRules{"dell inc.": core.LocalExit0}
	tests := []struct {
		name  string
		rules LocalBootRules
		in    string
		want  core.LocalBoot
	}{
		{"exact", rules, "Dell Inc.", core.LocalExit0},
		{"lower case", rules, "dell inc.", core.LocalExit0},
		{"padded", rules, "  DELL INC.  ", core.LocalExit0},
		{"no rule for QEMU", rules, "QEMU", core.LocalExit1},
		{"empty manufacturer", rules, "", core.LocalExit1},
		{"empty rule set", LocalBootRules{}, "Dell Inc.", core.LocalExit1},
		{"nil rule set", nil, "Dell Inc.", core.LocalExit1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.rules.For(tc.in, core.LocalExit1); got != tc.want {
				t.Errorf("For(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSettingsStringMasks(t *testing.T) {
	keyRaw := strings.Repeat("Z", 32)
	keyB64 := base64.StdEncoding.EncodeToString([]byte(keyRaw))
	env := with(minimalEnv(),
		"BOOTPILOT_CALLBACK_KEY", keyB64,
		"BOOTPILOT_INVENTORY", "netbox",
		"BOOTPILOT_NETBOX_URL", "http://netbox:8080",
		"BOOTPILOT_NETBOX_TOKEN", "nb-secret-token",
		"BOOTPILOT_REPORTERS", "log,semaphore",
		"BOOTPILOT_SEMAPHORE_URL", "http://192.0.2.20:3000",
		"BOOTPILOT_SEMAPHORE_TOKEN", "sem-secret-token",
		"BOOTPILOT_SEMAPHORE_PROJECT_ID", "7",
		"BOOTPILOT_INSTALL_SSH_KEYS", testKeyA,
	)
	s, err := Load(getenvOf(env))
	if err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{
		"String":    s.String(),
		"%v":        fmt.Sprintf("%v", s),
		"%+v":       fmt.Sprintf("%+v", s),
		"%v of &":   fmt.Sprintf("%v", &s),
		"semaphore": fmt.Sprintf("%+v", s.Semaphore),
	} {
		for _, secret := range []string{"nb-secret-token", "sem-secret-token", keyB64, keyRaw, "EXAMPLEEXAMPLE"} {
			if strings.Contains(out, secret) {
				t.Errorf("%s leaks %q: %s", name, secret, out)
			}
		}
	}
	// %#v must not fall back to the Go-syntax dump, and JSON must not carry the secrets.
	if got := fmt.Sprintf("%#v", s); got != s.String() {
		t.Errorf("%%#v = %s, want the masked String()", got)
	}
	if got := fmt.Sprintf("%#v", s.Semaphore); got != s.Semaphore.String() {
		t.Errorf("%%#v of semaphore = %s", got)
	}
	for name, v := range map[string]any{"Settings": s, "&Settings": &s, "Semaphore": s.Semaphore} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s: Marshal: %v", name, err)
		}
		for _, secret := range []string{"nb-secret-token", "sem-secret-token", keyB64, keyRaw} {
			if strings.Contains(string(b), secret) {
				t.Errorf("JSON of %s leaks %q: %s", name, secret, b)
			}
		}
	}
	if !strings.Contains(s.String(), "http://netbox:8080") {
		t.Errorf("String() lacks the NetBox URL: %s", s.String())
	}
}
