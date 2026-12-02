// SPDX-License-Identifier: AGPL-3.0-or-later

package broker

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/strausmann/bootpilot/internal/config"
	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

var (
	testKey   = bytes.Repeat([]byte("k"), 32)
	testMAC   = net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	otherMAC  = net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}
	unknownHW = net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x99}
	t0        = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
)

type stateCall struct {
	Ref    core.MachineRef
	Change core.StateChange
}

type journalCall struct {
	Refs     []core.MachineRef
	Level    string
	Note     string
	CtxError error
}

// fakeInventory keeps machines by MAC and records every write. Hooks and delays let a test
// widen race windows or break one call.
type fakeInventory struct {
	mu       sync.Mutex
	machines map[string]*core.Machine

	lookupErr     error
	lookupDelay   time.Duration
	setStateErr   error
	setStateDelay time.Duration
	listErr       error
	// onLookup runs under the lock before a lookup returns; n counts lookups from 1.
	onLookup func(n int, m *core.Machine)
	// onList replaces the result of ListInProgress; n counts calls from 1.
	onList func(n int, all []core.Machine) []core.Machine
	// afterSetState runs after a successful write, outside the lock.
	afterSetState func()

	lookups, listCalls int
	setStates          []stateCall
	journals           []journalCall
}

func newInventory(ms ...*core.Machine) *fakeInventory {
	f := &fakeInventory{machines: map[string]*core.Machine{}}
	for _, m := range ms {
		f.add(testMACFor(m), m)
	}
	return f
}

func testMACFor(m *core.Machine) net.HardwareAddr {
	b := []byte{0x02, 0x00, 0x00, 0x00, 0x01, byte(m.Ref.ID)}
	return net.HardwareAddr(b)
}

func (f *fakeInventory) add(mac net.HardwareAddr, m *core.Machine) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.machines[mac.String()] = m
}

// with changes the stored machine in place.
func (f *fakeInventory) with(mac net.HardwareAddr, fn func(m *core.Machine)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.machines[mac.String()])
}

func (f *fakeInventory) get(mac net.HardwareAddr) core.Machine {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.machines[mac.String()]
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *fakeInventory) Lookup(ctx context.Context, id core.Identity) (core.Machine, error) {
	if err := sleepCtx(ctx, f.lookupDelay); err != nil {
		return core.Machine{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups++
	if f.lookupErr != nil {
		return core.Machine{}, f.lookupErr
	}
	m, ok := f.machines[id.MAC.String()]
	if !ok {
		return core.Machine{}, core.ErrNotFound
	}
	if f.onLookup != nil {
		f.onLookup(f.lookups, m)
	}
	return *m, nil
}

func (f *fakeInventory) SetState(ctx context.Context, ref core.MachineRef, ch core.StateChange) error {
	if err := sleepCtx(ctx, f.setStateDelay); err != nil {
		return err
	}
	f.mu.Lock()
	if f.setStateErr != nil {
		err := f.setStateErr
		f.mu.Unlock()
		return err
	}
	f.setStates = append(f.setStates, stateCall{Ref: ref, Change: ch})
	for _, m := range f.machines {
		if m.Ref != ref {
			continue
		}
		m.State = ch.State
		if !ch.Since.IsZero() {
			m.StateSince = ch.Since
		}
		if ch.ClearReinstall {
			m.Reinstall = false
		}
	}
	hook := f.afterSetState
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return nil
}

func (f *fakeInventory) ListInProgress(_ context.Context) ([]core.Machine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listCalls++
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []core.Machine
	for _, m := range f.machines {
		if m.State == core.StateInProgress {
			out = append(out, *m)
		}
	}
	if f.onList != nil {
		out = f.onList(f.listCalls, out)
	}
	return out, nil
}

func (f *fakeInventory) Journal(ctx context.Context, refs []core.MachineRef, level, note string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.journals = append(f.journals, journalCall{Refs: refs, Level: level, Note: note, CtxError: ctx.Err()})
	return nil
}

func (f *fakeInventory) writes() []stateCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]stateCall(nil), f.setStates...)
}

func (f *fakeInventory) notes() []journalCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]journalCall(nil), f.journals...)
}

// fakeInstaller counts Prepare calls and records what it was handed.
type fakeInstaller struct {
	name string

	mu           sync.Mutex
	prepareErr   error
	seedErr      error
	prepares     int
	lastPrepTok  string
	lastPrepEnv  provider.InstallEnv
	seeds        int
	lastSeedTok  string
	lastSeedEnv  provider.InstallEnv
	lastSeedFile string
	lastMachine  core.Machine
}

func (f *fakeInstaller) Name() string { return f.name }

func (f *fakeInstaller) Prepare(_ context.Context, m core.Machine, token string, env provider.InstallEnv) (provider.InstallSpec, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prepares++
	f.lastPrepTok, f.lastPrepEnv, f.lastMachine = token, env, m
	if f.prepareErr != nil {
		return provider.InstallSpec{}, f.prepareErr
	}
	return provider.InstallSpec{Notice: []string{"install " + m.Name}, KernelURL: "http://192.0.2.20:8082/k", Cmdline: "x"}, nil
}

func (f *fakeInstaller) Seed(_ context.Context, m core.Machine, token string, env provider.InstallEnv, file string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seeds++
	f.lastSeedTok, f.lastSeedEnv, f.lastSeedFile, f.lastMachine = token, env, file, m
	if f.seedErr != nil {
		return nil, f.seedErr
	}
	return []byte("seed:" + file), nil
}

func (f *fakeInstaller) prepareCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.prepares
}

// fakeReporter records every result and the state of the context it ran under.
type fakeReporter struct {
	name string
	note string
	err  error

	mu       sync.Mutex
	results  []provider.Result
	machines []core.Machine
	ctxErrs  []error
}

func (f *fakeReporter) Name() string { return f.name }

func (f *fakeReporter) Report(ctx context.Context, m core.Machine, r provider.Result) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results = append(f.results, r)
	f.machines = append(f.machines, m)
	f.ctxErrs = append(f.ctxErrs, ctx.Err())
	return f.note, f.err
}

func (f *fakeReporter) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.results)
}

// clock is a settable clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// fixture is a service wired to the fakes.
type fixture struct {
	t         *testing.T
	svc       *Service
	inv       *fakeInventory
	installer *fakeInstaller
	reporter  *fakeReporter
	clk       *clock
	opts      Options
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

// machine returns a physical device with a platform and the reinstall mark, idle since a day ago.
func machine(mod func(m *core.Machine)) *core.Machine {
	m := &core.Machine{
		Ref:  core.MachineRef{Kind: core.KindDevice, ID: 1},
		Name: "node-test-01",
		Platform: &core.PlatformInfo{
			Slug: "ubuntu-2404", Name: "Ubuntu 24.04", Installer: "ubuntu-autoinstall",
			AssetsDir: "ubuntu/2404", ISOName: "live-server.iso",
		},
		Reinstall:  true,
		State:      core.StateIdle,
		StateSince: t0.Add(-24 * time.Hour),
	}
	if mod != nil {
		mod(m)
	}
	return m
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// newFixture builds a service around one machine registered under testMAC. optMod and the
// machine can be changed by the caller before use; the installer is named like the platform.
func newFixture(t *testing.T, m *core.Machine, optMod func(o *Options)) *fixture {
	t.Helper()
	f := &fixture{t: t, clk: &clock{t: t0}}
	f.inv = newInventory()
	if m != nil {
		f.inv.add(testMAC, m)
	}
	f.installer = &fakeInstaller{name: "ubuntu-autoinstall"}
	f.reporter = &fakeReporter{name: "fake"}
	f.opts = Options{
		Inventory:     f.inv,
		Installers:    []provider.Installer{f.installer},
		Reporters:     []provider.Reporter{f.reporter},
		PublicURL:     mustURL("http://192.0.2.10:8081"),
		AssetsURL:     mustURL("http://192.0.2.20:8082"),
		Timeout:       30 * time.Second,
		Deadline:      2 * time.Hour,
		LookupTimeout: 200 * time.Millisecond,
		LocalBoot:     core.LocalExit1,
		LocalBootRules: config.LocalBootRules{
			"dell inc.": core.LocalExit0,
		},
		CallbackKey: testKey,
		Now:         f.clk.now,
		Log:         discard(),
	}
	if optMod != nil {
		optMod(&f.opts)
	}
	svc, err := New(f.opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	f.svc = svc
	return f
}

func identity(mac net.HardwareAddr) core.Identity {
	return core.Identity{MAC: mac, Manufacturer: "QEMU", Product: "Standard PC"}
}
