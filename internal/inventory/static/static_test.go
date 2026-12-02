// SPDX-License-Identifier: AGPL-3.0-or-later

package static_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/inventory/static"
	"github.com/strausmann/bootpilot/internal/provider"
)

// The static inventory must satisfy the provider interface.
var _ provider.Inventory = (*static.Inventory)(nil)

const sampleJSON = `{"machines":[
 {"kind":"device","id":1,"name":"node-test-01","macs":["02:00:00:00:00:01","02:00:00:00:00:02"],
  "platform":{"slug":"ubuntu-2604","name":"Ubuntu 26.04","installer":"ubuntu-autoinstall","assets_dir":"ubuntu/2604","iso_name":"ubuntu-26.04.iso"},
  "role":{"slug":"docker-node","onboarding_template":12},
  "reinstall":true,"state":"idle","state_since":"2026-12-01T10:00:00Z"},
 {"kind":"vm","id":2,"name":"node-test-02","macs":["02:00:00:00:00:03"],"state":"in_progress","state_since":"2026-12-01T11:00:00+00:00"},
 {"kind":"device","id":3,"name":"node-test-03","macs":["02:00:00:00:00:03"]},
 {"kind":"device","id":4,"name":"node-test-04","macs":["02:00:00:00:00:04"],"state":"in_progress","state_since":"2026-12-01T09:00:00Z"}
]}`

func write(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "inventory.json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func load(t *testing.T) *static.Inventory {
	t.Helper()
	inv, err := static.Load(write(t, sampleJSON))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return inv
}

func mac(t *testing.T, s string) net.HardwareAddr {
	t.Helper()
	hw, err := core.NormalizeMAC(s)
	if err != nil {
		t.Fatal(err)
	}
	return hw
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name, json, want string
	}{
		{"bad json", `{`, "parse"},
		{"unknown field", `{"machines":[],"extra":1}`, "parse"},
		{"trailing data", `{"machines":[]} {}`, "trailing"},
		{"bad kind", `{"machines":[{"kind":"switch","id":1,"name":"a","macs":[]}]}`, "kind"},
		{"zero id", `{"machines":[{"kind":"device","id":0,"name":"a","macs":[]}]}`, "id"},
		{"empty name", `{"machines":[{"kind":"device","id":1,"name":"","macs":[]}]}`, "name"},
		{"bad mac", `{"machines":[{"kind":"device","id":1,"name":"a","macs":["zz"]}]}`, "mac"},
		{"duplicate ref", `{"machines":[{"kind":"device","id":1,"name":"a","macs":[]},{"kind":"device","id":1,"name":"b","macs":[]}]}`, "duplicate"},
		{"bad state", `{"machines":[{"kind":"device","id":1,"name":"a","macs":[],"state":"busy"}]}`, "state"},
		{"bad time", `{"machines":[{"kind":"device","id":1,"name":"a","macs":[],"state_since":"yesterday"}]}`, "state_since"},
		{"bad assets dir", `{"machines":[{"kind":"device","id":1,"name":"a","macs":[],"platform":{"slug":"x","assets_dir":"../etc"}}]}`, "assets_dir"},
		{"bad iso name", `{"machines":[{"kind":"device","id":1,"name":"a","macs":[],"platform":{"slug":"x","iso_name":"../x.iso"}}]}`, "iso_name"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := static.Load(write(t, tc.json))
			if err == nil {
				t.Fatal("Load succeeded, want error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q lacks %q", err, tc.want)
			}
		})
	}
	if _, err := static.Load(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Error("missing file: want error")
	}
}

func TestStaticLookup(t *testing.T) {
	inv := load(t)
	ctx := context.Background()

	m, err := inv.Lookup(ctx, core.Identity{MAC: mac(t, "02:00:00:00:00:02")})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if m.Ref != (core.MachineRef{Kind: core.KindDevice, ID: 1}) || m.Name != "node-test-01" || !m.Reinstall || m.State != core.StateIdle {
		t.Errorf("machine = %+v", m)
	}
	if m.Platform == nil || m.Platform.Installer != "ubuntu-autoinstall" || m.Platform.AssetsDir != "ubuntu/2604" || m.Platform.ISOName != "ubuntu-26.04.iso" {
		t.Errorf("platform = %+v", m.Platform)
	}
	if m.Role == nil || m.Role.Slug != "docker-node" || m.Role.OnboardingTemplate != 12 {
		t.Errorf("role = %+v", m.Role)
	}
	if !m.StateSince.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("StateSince = %v", m.StateSince)
	}

	// An entry without platform and role keeps both nil.
	m, err = inv.Lookup(ctx, core.Identity{MAC: mac(t, "02:00:00:00:00:04")})
	if err != nil || m.Platform != nil || m.Role != nil {
		t.Errorf("minimal entry = %+v, %v", m, err)
	}

	// The MAC of two entries is ambiguous.
	if _, err := inv.Lookup(ctx, core.Identity{MAC: mac(t, "02:00:00:00:00:03")}); !errors.Is(err, core.ErrAmbiguous) {
		t.Errorf("shared MAC: err = %v, want ErrAmbiguous", err)
	}
	// Unknown MAC.
	if _, err := inv.Lookup(ctx, core.Identity{MAC: mac(t, "02:00:00:00:00:99")}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("unknown MAC: err = %v, want ErrNotFound", err)
	}
	// No MAC at all must not match an entry without MACs.
	if _, err := inv.Lookup(ctx, core.Identity{}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("empty MAC: err = %v, want ErrNotFound", err)
	}
}

func TestStaticLookupReturnsCopy(t *testing.T) {
	inv := load(t)
	ctx := context.Background()
	id := core.Identity{MAC: mac(t, "02:00:00:00:00:01")}
	m, _ := inv.Lookup(ctx, id)
	m.Platform.Slug = "changed"
	m.Name = "changed"
	again, _ := inv.Lookup(ctx, id)
	if again.Platform.Slug != "ubuntu-2604" || again.Name != "node-test-01" {
		t.Errorf("caller change reached the inventory: %+v", again)
	}
}

func TestStaticSetState(t *testing.T) {
	inv := load(t)
	ctx := context.Background()
	ref := core.MachineRef{Kind: core.KindDevice, ID: 1}
	since := time.Date(2026, 12, 2, 8, 30, 15, 999, time.UTC)

	if err := inv.SetState(ctx, ref, core.StateChange{State: core.StateInProgress, Since: since, ClearReinstall: true}); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	m, _ := inv.Lookup(ctx, core.Identity{MAC: mac(t, "02:00:00:00:00:01")})
	if m.State != core.StateInProgress || m.Reinstall || !m.StateSince.Equal(since.Truncate(time.Second)) {
		t.Errorf("after change = %+v", m)
	}

	// A zero Since and ClearReinstall=false leave those values alone.
	if err := inv.SetState(ctx, ref, core.StateChange{State: core.StateFailed}); err != nil {
		t.Fatal(err)
	}
	m, _ = inv.Lookup(ctx, core.Identity{MAC: mac(t, "02:00:00:00:00:01")})
	if m.State != core.StateFailed || !m.StateSince.Equal(since.Truncate(time.Second)) {
		t.Errorf("after second change = %+v", m)
	}

	// ClearReinstall=false keeps the flag.
	if err := inv.SetState(ctx, core.MachineRef{Kind: core.KindDevice, ID: 4}, core.StateChange{State: core.StateIdle}); err != nil {
		t.Fatal(err)
	}

	if err := inv.SetState(ctx, core.MachineRef{Kind: core.KindVM, ID: 1}, core.StateChange{State: core.StateIdle}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("unknown ref: err = %v, want ErrNotFound", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := inv.SetState(cancelled, ref, core.StateChange{State: core.StateIdle}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled ctx: err = %v", err)
	}
}

func TestStaticListInProgress(t *testing.T) {
	inv := load(t)
	ctx := context.Background()
	list, err := inv.ListInProgress(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Ordered by kind then id: device 4, vm 2.
	if len(list) != 2 || list[0].Ref.ID != 4 || list[1].Ref.ID != 2 {
		t.Fatalf("list = %+v", list)
	}
	if err := inv.SetState(ctx, core.MachineRef{Kind: core.KindDevice, ID: 4}, core.StateChange{State: core.StateIdle}); err != nil {
		t.Fatal(err)
	}
	list, _ = inv.ListInProgress(ctx)
	if len(list) != 1 || list[0].Ref.ID != 2 {
		t.Errorf("after reset = %+v", list)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := inv.ListInProgress(cancelled); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled ctx: err = %v", err)
	}
}

func TestStaticJournal(t *testing.T) {
	var buf bytes.Buffer
	inv := load(t).WithLogger(slog.New(slog.NewTextHandler(&buf, nil)))
	ctx := context.Background()
	refs := []core.MachineRef{{Kind: core.KindDevice, ID: 1}, {Kind: core.KindVM, ID: 2}}

	if err := inv.Journal(ctx, refs, provider.LevelWarning, "install did not finish"); err != nil {
		t.Fatalf("Journal: %v", err)
	}
	out := buf.String()
	if strings.Count(out, "install did not finish") != 2 || !strings.Contains(out, "level=WARN") || !strings.Contains(out, "node-test-01") {
		t.Errorf("log = %s", out)
	}

	buf.Reset()
	if err := inv.Journal(ctx, refs[:1], provider.LevelInfo, "started"); err != nil || !strings.Contains(buf.String(), "level=INFO") {
		t.Errorf("info: %v, log = %s", err, buf.String())
	}

	// An unknown ref fails the whole call and logs nothing.
	buf.Reset()
	bad := append([]core.MachineRef{refs[0]}, core.MachineRef{Kind: core.KindVM, ID: 99})
	if err := inv.Journal(ctx, bad, provider.LevelInfo, "x"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("unknown ref: err = %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("logged despite error: %s", buf.String())
	}
	if err := inv.Journal(ctx, refs, "fatal", "x"); !errors.Is(err, provider.ErrInvalidLevel) {
		t.Errorf("bad level: err = %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := inv.Journal(cancelled, refs, provider.LevelInfo, "x"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled ctx: err = %v", err)
	}
}

func TestStaticJournalDefaultLogger(t *testing.T) {
	// Without WithLogger the inventory logs to the default logger and does not panic.
	if err := load(t).Journal(context.Background(), []core.MachineRef{{Kind: core.KindDevice, ID: 1}}, provider.LevelInfo, "note"); err != nil {
		t.Fatal(err)
	}
}

func TestExampleFileLoads(t *testing.T) {
	inv, err := static.Load(filepath.Join("..", "..", "..", "examples", "static-inventory.json"))
	if err != nil {
		t.Fatalf("example inventory: %v", err)
	}
	if _, err := inv.Lookup(context.Background(), core.Identity{MAC: mac(t, "02:00:00:00:00:01")}); err != nil {
		t.Errorf("example MAC: %v", err)
	}
}

func TestConcurrentAccess(t *testing.T) {
	inv := load(t)
	ctx := context.Background()
	done := make(chan struct{})
	for i := 0; i < 4; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 50; j++ {
				_ = inv.SetState(ctx, core.MachineRef{Kind: core.KindDevice, ID: 4}, core.StateChange{State: core.StateInProgress})
				_, _ = inv.ListInProgress(ctx)
				_, _ = inv.Lookup(ctx, core.Identity{MAC: mac(t, "02:00:00:00:00:04")})
			}
		}()
	}
	for i := 0; i < 4; i++ {
		<-done
	}
}
