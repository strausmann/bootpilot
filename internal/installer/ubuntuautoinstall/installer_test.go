// SPDX-License-Identifier: AGPL-3.0-or-later

package ubuntuautoinstall

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/strausmann/bootpilot/internal/boottarget/ipxe"
	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

var update = flag.Bool("update", false, "rewrite the golden files")

const (
	testKey   = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEXAMPLEEXAMPLEEXAMPLEEXAMPLEEXAMPLE0001 test-key-one"
	testKey2  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEXAMPLEEXAMPLEEXAMPLEEXAMPLEEXAMPLE0002 test-key-two"
	testToken = "EXAMPLETOKENEXAMPLETOKEN"
)

func mustURL(t testing.TB, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return u
}

func testEnv(t testing.TB) provider.InstallEnv {
	return provider.InstallEnv{
		AssetsURL: mustURL(t, "http://192.0.2.20:8082"),
		SeedBase:  mustURL(t, "http://192.0.2.10:8081/v1/seed"),
		ReportURL: mustURL(t, "http://192.0.2.10:8081/v1/report"),
		MAC:       net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01},
	}
}

func testMachine(dir, iso string) core.Machine {
	return core.Machine{
		Ref:  core.MachineRef{Kind: core.KindDevice, ID: 7},
		Name: "node-test-01",
		Platform: &core.PlatformInfo{
			Slug: "ubuntu", Name: "Ubuntu", Installer: Name, AssetsDir: dir, ISOName: iso,
		},
		State:      core.StateInProgress,
		StateSince: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC),
	}
}

func machine2604() core.Machine {
	return testMachine("ubuntu/2604", "ubuntu-26.04.1-live-server-amd64.iso")
}

func newTest(t testing.TB) *Installer {
	t.Helper()
	in, err := New([]string{testKey, testKey2})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return in
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from golden\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func TestName(t *testing.T) {
	if got := newTest(t).Name(); got != "ubuntu-autoinstall" {
		t.Errorf("Name() = %q", got)
	}
}

func TestNewRejectsBadKey(t *testing.T) {
	for _, tt := range []struct {
		name string
		keys []string
	}{
		{"no keys", nil},
		{"empty key", []string{testKey, ""}},
		{"newline injection", []string{"ssh-ed25519 AAAA\n  - evil"}},
		{"option prefix", []string{`command="id" ` + testKey}},
		{"unsupported type", []string{"ssh-dss AAAA"}},
		{"second key bad", []string{testKey, "not a key"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in, err := New(tt.keys)
			if err == nil || in != nil {
				t.Fatalf("New(%q) = %v, %v; want error", tt.keys, in, err)
			}
			if strings.Contains(err.Error(), "evil") {
				t.Errorf("error leaks key text: %v", err)
			}
		})
	}
}

func TestNewCopiesKeys(t *testing.T) {
	keys := []string{testKey}
	in, err := New(keys)
	if err != nil {
		t.Fatal(err)
	}
	keys[0] = "tampered"
	if in.keys[0] != testKey {
		t.Errorf("installer shares the caller's slice: %q", in.keys[0])
	}
}

func TestPrepareGolden(t *testing.T) {
	const seedPart = " cloud-config-url=/dev/null autoinstall ds=nocloud;s=http://192.0.2.10:8081/v1/seed/02:00:00:00:00:01/" + testToken + "/"
	for _, tt := range []struct {
		name         string
		m            core.Machine
		wantDir      string
		wantISO      string
		wantNoticeIn string
	}{
		{"ubuntu 26.04", machine2604(), "ubuntu/2604", "ubuntu-26.04.1-live-server-amd64.iso", "Ubuntu autoinstall for node-test-01 - Ubuntu."},
		{"ubuntu 24.04", testMachine("ubuntu/2404", "ubuntu-24.04.3-live-server-amd64.iso"), "ubuntu/2404", "ubuntu-24.04.3-live-server-amd64.iso", "Ubuntu autoinstall for node-test-01 - Ubuntu."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			spec, err := newTest(t).Prepare(context.Background(), tt.m, testToken, testEnv(t))
			if err != nil {
				t.Fatal(err)
			}
			base := "http://192.0.2.20:8082/" + tt.wantDir
			want := provider.InstallSpec{
				Notice:    []string{tt.wantNoticeIn},
				KernelURL: base + "/vmlinuz",
				InitrdURL: base + "/initrd",
				ShimURL:   base + "/bootx64.efi",
				Cmdline: "initrd=initrd root=/dev/ram0 ramdisk_size=4194304 ip=dhcp url=" + base + "/" + tt.wantISO +
					seedPart,
			}
			if spec.KernelURL != want.KernelURL || spec.InitrdURL != want.InitrdURL || spec.ShimURL != want.ShimURL {
				t.Errorf("URLs = %q %q %q", spec.KernelURL, spec.InitrdURL, spec.ShimURL)
			}
			if spec.Cmdline != want.Cmdline {
				t.Errorf("Cmdline =\n%q\nwant\n%q", spec.Cmdline, want.Cmdline)
			}
			if len(spec.Notice) != 1 || spec.Notice[0] != want.Notice[0] {
				t.Errorf("Notice = %q, want %q", spec.Notice, want.Notice)
			}
			for _, n := range spec.Notice {
				if strings.Contains(n, testToken) {
					t.Errorf("notice leaks the token: %q", n)
				}
			}
		})
	}
}

func TestPrepareTrailingSlashesInBases(t *testing.T) {
	env := testEnv(t)
	env.AssetsURL = mustURL(t, "http://192.0.2.20:8082/")
	env.SeedBase = mustURL(t, "http://192.0.2.10:8081/v1/seed/")
	spec, err := newTest(t).Prepare(context.Background(), machine2604(), testToken, env)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(spec.KernelURL, "//ubuntu") || strings.Contains(spec.Cmdline, "seed//") {
		t.Errorf("double slash: %q / %q", spec.KernelURL, spec.Cmdline)
	}
}

// The iPXE target refuses command lines with & | a leading or trailing space or a semicolon next
// to a space. The install spec must pass it unchanged; this ties the two packages together.
func TestPrepareCmdlineAcceptedByIPXE(t *testing.T) {
	spec, err := newTest(t).Prepare(context.Background(), machine2604(), testToken, testEnv(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"&", "|"} {
		if strings.Contains(spec.Cmdline, bad) {
			t.Errorf("cmdline contains %q", bad)
		}
	}
	if spec.Cmdline != strings.TrimSpace(spec.Cmdline) {
		t.Errorf("cmdline has leading or trailing space: %q", spec.Cmdline)
	}
	fallback := provider.BootScript{
		Title: "node-test-01", MAC: testEnv(t).MAC, Menu: core.MenuKnown, Default: core.DefaultLocal,
		Timeout: 30 * time.Second, LocalBoot: core.LocalExit0,
	}
	var b bytes.Buffer
	if err := ipxe.New().RenderInstall(&b, spec, fallback); err != nil {
		t.Fatalf("iPXE target rejects the spec: %v", err)
	}
	if !strings.Contains(b.String(), "ds=nocloud;s=http://192.0.2.10:8081/v1/seed/02:00:00:00:00:01/") {
		t.Errorf("rendered script lost the seed parameter:\n%s", b.String())
	}
}

func TestPrepareRejects(t *testing.T) {
	good := machine2604()
	withPlatform := func(f func(p *core.PlatformInfo)) core.Machine {
		m := good
		p := *good.Platform
		f(&p)
		m.Platform = &p
		return m
	}
	withKind := func(k core.Kind) core.Machine { m := good; m.Ref.Kind = k; return m }
	withName := func(n string) core.Machine { m := good; m.Name = n; return m }
	noPlatform := good
	noPlatform.Platform = nil

	for _, tt := range []struct {
		name string
		m    core.Machine
		mut  func(*provider.InstallEnv)
		tok  string
	}{
		{name: "platform missing", m: noPlatform},
		{name: "kind empty", m: withKind("")},
		{name: "kind unknown", m: withKind("container")},
		{name: "iso empty", m: withPlatform(func(p *core.PlatformInfo) { p.ISOName = "" })},
		{name: "iso with space", m: withPlatform(func(p *core.PlatformInfo) { p.ISOName = "a b.iso" })},
		{name: "iso with dotdot", m: withPlatform(func(p *core.PlatformInfo) { p.ISOName = "a..iso" })},
		{name: "iso with newline", m: withPlatform(func(p *core.PlatformInfo) { p.ISOName = "a.iso\nx" })},
		{name: "assets dir with space", m: withPlatform(func(p *core.PlatformInfo) { p.AssetsDir = "ubuntu 2604" })},
		{name: "assets dir with dotdot", m: withPlatform(func(p *core.PlatformInfo) { p.AssetsDir = "ubuntu/../x" })},
		{name: "assets dir with newline", m: withPlatform(func(p *core.PlatformInfo) { p.AssetsDir = "ubuntu\n2604" })},
		{name: "assets dir with double slash", m: withPlatform(func(p *core.PlatformInfo) { p.AssetsDir = "ubuntu//2604" })},
		{name: "name with newline", m: withName("node\nchain x")},
		{name: "name with capitals", m: withName("Node-Test-01")},
		{name: "name all", m: withName("all")},
		{name: "name empty", m: withName("")},
		{name: "token empty", m: good, tok: "-"},
		{name: "token with slash", m: good, tok: "ab/cd"},
		{name: "token with space", m: good, tok: "ab cd"},
		{name: "mac missing", m: good, mut: func(e *provider.InstallEnv) { e.MAC = nil }},
		{name: "mac 8 bytes", m: good, mut: func(e *provider.InstallEnv) { e.MAC = make(net.HardwareAddr, 8) }},
		{name: "assets url nil", m: good, mut: func(e *provider.InstallEnv) { e.AssetsURL = nil }},
		{name: "seed url nil", m: good, mut: func(e *provider.InstallEnv) { e.SeedBase = nil }},
		{name: "report url nil", m: good, mut: func(e *provider.InstallEnv) { e.ReportURL = nil }},
		{name: "assets url userinfo", m: good, mut: func(e *provider.InstallEnv) { e.AssetsURL.User = url.UserPassword("u", "p") }},
		{name: "seed url fragment", m: good, mut: func(e *provider.InstallEnv) { e.SeedBase.Fragment = "x" }},
		{name: "seed url query with ampersand", m: good, mut: func(e *provider.InstallEnv) { e.SeedBase.RawQuery = "a=1&b=2" }},
		{name: "seed url empty query marker", m: good, mut: func(e *provider.InstallEnv) { e.SeedBase.ForceQuery = true }},
		{name: "report url query", m: good, mut: func(e *provider.InstallEnv) { e.ReportURL.RawQuery = "x=1" }},
		{name: "assets url ftp", m: good, mut: func(e *provider.InstallEnv) { e.AssetsURL.Scheme = "ftp" }},
		{name: "assets url semicolon in path", m: good, mut: func(e *provider.InstallEnv) { e.AssetsURL.Path = "/a;b" }},
		{name: "assets url encoded space", m: good, mut: func(e *provider.InstallEnv) { e.AssetsURL.Path = "/a b" }},
		{name: "report url single quote", m: good, mut: func(e *provider.InstallEnv) { e.ReportURL.Path = "/a'b" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := testEnv(t)
			if tt.mut != nil {
				tt.mut(&env)
			}
			tok := testToken
			if tt.tok != "" {
				tok = strings.TrimPrefix(tt.tok, "-")
			}
			in := newTest(t)
			spec, err := in.Prepare(context.Background(), tt.m, tok, env)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("Prepare err = %v, want ErrInvalid", err)
			}
			if spec.Cmdline != "" || spec.KernelURL != "" || len(spec.Notice) != 0 {
				t.Errorf("rejected call returned a spec: %+v", spec)
			}
			// Seed shares the validation: the same input must not yield an answer file.
			if _, err := in.Seed(context.Background(), tt.m, tok, env, "user-data"); !errors.Is(err, ErrInvalid) {
				t.Errorf("Seed err = %v, want ErrInvalid", err)
			}
		})
	}
}
