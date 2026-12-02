// SPDX-License-Identifier: AGPL-3.0-or-later

package ubuntuautoinstall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

func seed(t testing.TB, in *Installer, m core.Machine, file string) ([]byte, error) {
	t.Helper()
	return in.Seed(context.Background(), m, testToken, testEnv(t), file)
}

func TestSeedUserDataGolden(t *testing.T) {
	got, err := seed(t, newTest(t), machine2604(), "user-data")
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "user-data", got)
	s := string(got)
	if strings.Contains(s, "nameservers") {
		t.Error("user-data writes nameservers; subiquity must keep the installer's DNS")
	}
	for _, must := range []string{"curtin in-target", "error-commands:", "/root/pxe-first.sh"} {
		if !strings.Contains(s, must) {
			t.Errorf("user-data lacks %q", must)
		}
	}
	// The only secret in the file is the one-time token of the report.
	if strings.Count(s, testToken) == 0 {
		t.Error("user-data carries no token for the report")
	}
}

func TestSeedFinishReportsTruth(t *testing.T) {
	got, err := seed(t, newTest(t), machine2604(), "user-data")
	if err != nil {
		t.Fatal(err)
	}
	var finish string
	for _, l := range strings.Split(string(got), "\n") {
		if strings.Contains(l, "curtin in-target -- sh /root/pxe-first.sh") {
			finish = l
		}
	}
	if finish == "" {
		t.Fatal("no finishing command")
	}
	// success only in the "then" branch, failure in the "else" branch
	then := strings.Index(finish, "; then ")
	els := strings.Index(finish, "; else ")
	succ := strings.Index(finish, "result=success")
	fail := strings.Index(finish, "result=failure")
	if then < 0 || els < 0 || !(then < succ && succ < els && els < fail) {
		t.Errorf("success/failure reporting is not conditional on the script:\n%s", finish)
	}
}

func TestSeedVirtualMachineSkipsBootOrderFix(t *testing.T) {
	for _, kind := range []core.Kind{core.KindVM, ""} {
		t.Run("kind "+string(kind), func(t *testing.T) {
			m := machine2604()
			m.Ref.Kind = kind
			got, err := seed(t, newTest(t), m, "user-data")
			if err != nil {
				t.Fatal(err)
			}
			s := string(got)
			if kind == core.KindVM {
				golden(t, "user-data-vm", got)
			}
			for _, bad := range []string{"pxe-first", "curtin in-target", "efibootmgr"} {
				if strings.Contains(s, bad) {
					t.Errorf("user-data for a non-device contains %q", bad)
				}
			}
			if !strings.Contains(s, "result=success") {
				t.Error("no success report for a machine without the BootOrder fix")
			}
			if !strings.Contains(s, "late-commands:\n    - \"") {
				t.Error("late-commands is not a single plain command")
			}
		})
	}
}

func TestRetryInReportCommands(t *testing.T) {
	got, err := seed(t, newTest(t), machine2604(), "user-data")
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	for _, must := range []string{"--retry 5 --retry-all-errors", "while [ \\\"$n\\\" -lt 5 ]", "wget -q -O /dev/null -T 10 --post-data", "|| true"} {
		if !strings.Contains(s, must) {
			t.Errorf("user-data lacks %q", must)
		}
	}
	// started, finish (success+failure) and error-commands (failure)
	if n := strings.Count(s, "--retry 5 --retry-all-errors"); n != 4 {
		t.Errorf("curl retry appears %d times, want 4", n)
	}
	for _, ev := range []string{"result=started", "result=success", "result=failure"} {
		if !strings.Contains(s, ev) {
			t.Errorf("no report of %s", ev)
		}
	}
}

func TestSeedRejectsInjection(t *testing.T) {
	// A rejected hostname.
	m := machine2604()
	m.Name = "a: b"
	if _, err := seed(t, newTest(t), m, "user-data"); !errors.Is(err, ErrInvalid) {
		t.Errorf("hostname %q: err = %v, want ErrInvalid", m.Name, err)
	}
	// A key that bypassed New (struct literal): Seed checks again.
	evil := &Installer{keys: []string{"ssh-ed25519 AAAA\n  - evil"}}
	b, err := seed(t, evil, machine2604(), "user-data")
	if !errors.Is(err, ErrInvalid) || len(b) != 0 {
		t.Errorf("evil key: %q, %v; want ErrInvalid and no output", b, err)
	}
}

func TestSeedFiles(t *testing.T) {
	in := newTest(t)
	meta, err := seed(t, in, machine2604(), "meta-data")
	if err != nil {
		t.Fatal(err)
	}
	wantMeta := fmt.Sprintf("instance-id: 02:00:00:00:00:01-%d\nlocal-hostname: node-test-01\n", machine2604().StateSince.Unix())
	if string(meta) != wantMeta {
		t.Errorf("meta-data = %q, want %q", meta, wantMeta)
	}
	vendor, err := seed(t, in, machine2604(), "vendor-data")
	if err != nil || vendor == nil || len(vendor) != 0 {
		t.Errorf("vendor-data = %q, %v; want empty and no error", vendor, err)
	}
	for _, f := range []string{"network-config", "", "user-data/", "../user-data", "USER-DATA"} {
		if _, err := seed(t, in, machine2604(), f); !errors.Is(err, provider.ErrUnknownSeedFile) {
			t.Errorf("file %q: err = %v, want ErrUnknownSeedFile", f, err)
		}
	}
}

func TestSeedUserDataKeysAndHostname(t *testing.T) {
	got, err := seed(t, newTest(t), machine2604(), "user-data")
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	for _, must := range []string{`- "` + testKey + `"`, `- "` + testKey2 + `"`, `hostname: "node-test-01"`, "disable_root: false", "ssh_pwauth: false"} {
		if !strings.Contains(s, must) {
			t.Errorf("user-data lacks %q", must)
		}
	}
}

// TestSeedIsValidYAMLShape guards the shape of the answer file by text, not by parsing.
//
// What it cannot detect: it is no YAML parser. It sees neither indentation mistakes nor key
// collisions, nor whether cloud-init accepts the document; it checks only that every template
// action is a pre-encoded value and that the rendered values are JSON strings. Comments, strings
// and look-alikes are indistinguishable for it.
//
// Where it reports: every complaint names the file and the line of the offence.
//
// Why there is no behaviour test: the module is standard-library only (no YAML library) and
// cloud-init does not run inside the test process. What the installer really does with the file
// is proven by the lab run in task 17.
func TestSeedIsValidYAMLShape(t *testing.T) {
	const file = "templates/user-data.tmpl"
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	action := regexp.MustCompile(`\{\{.*?\}\}`)
	allowed := regexp.MustCompile(`^\{\{\.[A-Za-z]+(JSON|Block)\}\}$`)
	for i, line := range strings.Split(string(src), "\n") {
		for _, a := range action.FindAllString(line, -1) {
			if !allowed.MatchString(a) {
				t.Errorf("%s:%d: template action %q is not a pre-encoded field (*JSON or *Block)", file, i+1, a)
			}
		}
		if m := regexp.MustCompile(`^(\s*(- |[a-z_-]+: ))?\{\{\.\w+JSON\}\}$`); strings.Contains(line, "JSON}}") && !m.MatchString(line) {
			t.Errorf("%s:%d: a JSON value must stand alone as a list item or mapping value: %q", file, i+1, line)
		}
	}

	got, err := seed(t, newTest(t), machine2604(), "user-data")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(got), "#cloud-config\n") {
		t.Error("user-data does not start with #cloud-config")
	}
	quoted := regexp.MustCompile(`^\s*(- |[a-z_]+: )(".*")$`)
	n := 0
	for i, line := range strings.Split(string(got), "\n") {
		m := quoted.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		n++
		var s string
		if err := json.Unmarshal([]byte(m[2]), &s); err != nil {
			t.Errorf("user-data:%d: value is not a JSON string: %v", i+1, err)
		}
	}
	// started, finish, failure, hostname x2, two keys, plus the static netplan match "e*"
	if n != 8 {
		t.Errorf("found %d JSON-string values, want 8", n)
	}
}

func TestScriptBlockCannotEndEarly(t *testing.T) {
	for i, l := range strings.Split(pxeFirstScript, "\n") {
		if strings.TrimSpace(l) == "SH" {
			t.Errorf("templates/pxe-first.sh:%d: line SH would end the heredoc early", i+1)
		}
	}
}

// fakeEFI writes an efibootmgr stand-in into dir. State lives in dir/order (the BootOrder).
func fakeEFI(t *testing.T, dir string) {
	t.Helper()
	script := `#!/bin/sh
D="$FAKE_EFI_DIR"
[ -f "$D/broken" ] && exit 2
if [ "$1" = "-o" ]; then
  [ -f "$D/failset" ] && exit 1
  [ -f "$D/noeffect" ] || printf '%s\n' "$2" > "$D/order"
  exit 0
fi
echo "BootCurrent: 0001"
echo "BootOrder: $(cat "$D/order")"
echo "Boot0001* ubuntu"
echo "Boot0002* UEFI: Disk"
[ -f "$D/nonic" ] || echo "Boot0003* Onboard NIC(IPV4)"
`
	if err := os.WriteFile(filepath.Join(dir, "efibootmgr"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestPXEFirstScript(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	for _, tt := range []struct {
		name      string
		flag      string
		order     string
		wantExit  int
		wantOrder string
	}{
		{"nic moved to front", "", "0001,0002,0003", 0, "0003,0001,0002"},
		{"nic already first", "", "0003,0001", 0, "0003,0001"},
		{"no ipv4 entry", "nonic", "0001,0002", 1, "0001,0002"},
		{"efibootmgr unusable", "broken", "0001,0002,0003", 3, "0001,0002,0003"},
		{"reorder refused", "failset", "0001,0002,0003", 2, "0001,0002,0003"},
		{"reorder without effect", "noeffect", "0001,0002,0003", 4, "0001,0002,0003"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			fakeEFI(t, dir)
			if err := os.WriteFile(filepath.Join(dir, "order"), []byte(tt.order+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if tt.flag != "" {
				if err := os.WriteFile(filepath.Join(dir, tt.flag), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			sh := filepath.Join(dir, "pxe-first.sh")
			if err := os.WriteFile(sh, []byte(pxeFirstScript), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", sh)
			cmd.Env = []string{
				"PATH=" + dir + ":/usr/bin:/bin",
				"FAKE_EFI_DIR=" + dir,
				"PXE_FIRST_LOG=" + filepath.Join(dir, "log.txt"),
			}
			err := cmd.Run()
			exit := 0
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				exit = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if exit != tt.wantExit {
				t.Errorf("exit = %d, want %d", exit, tt.wantExit)
			}
			got, _ := os.ReadFile(filepath.Join(dir, "order"))
			if strings.TrimSpace(string(got)) != tt.wantOrder {
				t.Errorf("BootOrder = %q, want %q", strings.TrimSpace(string(got)), tt.wantOrder)
			}
		})
	}
}
