// SPDX-License-Identifier: AGPL-3.0-or-later

package broker

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/strausmann/bootpilot/internal/callback"
	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

// token returns the callback token for the fixture's test MAC and the given install start.
func token(t *testing.T, mac net.HardwareAddr, since time.Time) string {
	t.Helper()
	tok, err := callback.Sign(testKey, mac, since)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// inProgress puts the fixture machine into in_progress since the given time and returns a valid token.
func (f *fixture) inProgress(since time.Time) string {
	f.t.Helper()
	f.inv.with(testMAC, func(m *core.Machine) { m.State, m.StateSince = core.StateInProgress, since })
	return token(f.t, testMAC, since)
}

// noTokenIn fails when any journal note contains tok.
func (f *fixture) noTokenIn(tok string) {
	f.t.Helper()
	for _, j := range f.inv.notes() {
		if strings.Contains(j.Note, tok) {
			f.t.Errorf("journal note contains the token: %q", j.Note)
		}
	}
}

func parallel(n int, fn func(i int)) {
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		ready.Add(1)
		done.Add(1)
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			fn(i)
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()
}

func TestNewValidates(t *testing.T) {
	cases := map[string]func(o *Options){
		"no inventory":      func(o *Options) { o.Inventory = nil },
		"no public url":     func(o *Options) { o.PublicURL = nil },
		"public url scheme": func(o *Options) { o.PublicURL = mustURL("ftp://192.0.2.10") },
		"no assets url":     func(o *Options) { o.AssetsURL = nil },
		"empty key":         func(o *Options) { o.CallbackKey = nil },
		"no deadline":       func(o *Options) { o.Deadline = 0 },
		"no timeout":        func(o *Options) { o.Timeout = 0 },
		"no lookup timeout": func(o *Options) { o.LookupTimeout = 0 },
		"bad local boot":    func(o *Options) { o.LocalBoot = "exit7" },
		"duplicate installer": func(o *Options) {
			o.Installers = append(o.Installers, &fakeInstaller{name: "ubuntu-autoinstall"})
		},
		"nil installer": func(o *Options) { o.Installers = append(o.Installers, nil) },
		"nil reporter":  func(o *Options) { o.Reporters = append(o.Reporters, nil) },
	}
	for name, mod := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, nil, nil)
			o := f.opts
			mod(&o)
			if _, err := New(o); err == nil {
				t.Error("want an error")
			}
		})
	}
	t.Run("defaults", func(t *testing.T) {
		f := newFixture(t, nil, nil)
		o := f.opts
		o.Now, o.Log = nil, nil
		if _, err := New(o); err != nil {
			t.Errorf("nil Now and Log must default: %v", err)
		}
	})
}

// ---- Boot ----

func TestBootLookupErrorFallsBack(t *testing.T) {
	cases := map[string]func(f *fixture){
		"inventory error": func(f *fixture) { f.inv.lookupErr = errors.New("netbox down") },
		"over the limit":  func(f *fixture) { f.inv.lookupDelay = 300 * time.Millisecond },
		"unknown mac":     func(f *fixture) {},
		"ambiguous":       func(f *fixture) { f.inv.lookupErr = core.ErrAmbiguous },
	}
	for name, mod := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, machine(nil), func(o *Options) { o.LookupTimeout = 30 * time.Millisecond })
			mod(f)
			mac := testMAC
			if name == "unknown mac" {
				mac = unknownHW
			}
			s := f.svc.Boot(context.Background(), identity(mac))
			if s.Menu != core.MenuRestricted || s.Default != core.DefaultLocal || s.OfferInstall {
				t.Errorf("script = %+v, want restricted, local, no offer", s)
			}
			if got := f.inv.notes(); len(got) != 0 {
				t.Errorf("journal written for an unknown machine: %+v", got)
			}
			if len(f.inv.writes()) != 0 {
				t.Error("state written on a failed lookup")
			}
		})
	}
}

func TestBootOffersInstallForMarkedMachine(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	s := f.svc.Boot(context.Background(), identity(testMAC))
	if s.Menu != core.MenuKnown || !s.OfferInstall || s.Default != core.DefaultInstall || s.ConfirmInstall {
		t.Fatalf("script = %+v", s)
	}
	if s.Title != "node-test-01" || s.Timeout != 30*time.Second || s.MAC.String() != testMAC.String() {
		t.Errorf("title/timeout/mac = %q %v %v", s.Title, s.Timeout, s.MAC)
	}
	if want := "http://192.0.2.10:8081/v1/install?mac=02%3A00%3A00%3A00%3A00%3A01"; s.InstallURL != want {
		t.Errorf("InstallURL = %q, want %q", s.InstallURL, want)
	}
	if len(f.inv.writes()) != 0 {
		t.Error("a plain boot wrote state")
	}
}

func TestBootUnmarkedAsksForConfirmation(t *testing.T) {
	f := newFixture(t, machine(func(m *core.Machine) { m.Reinstall = false }), nil)
	s := f.svc.Boot(context.Background(), identity(testMAC))
	if !s.OfferInstall || !s.ConfirmInstall || s.Default != core.DefaultLocal {
		t.Errorf("script = %+v, want offer with confirmation and local default", s)
	}
}

func TestBootMarkedWithoutPlatformWarns(t *testing.T) {
	f := newFixture(t, machine(func(m *core.Machine) { m.Platform = nil }), nil)
	s := f.svc.Boot(context.Background(), identity(testMAC))
	if s.OfferInstall || s.Default != core.DefaultLocal {
		t.Errorf("script = %+v, want no offer and local default", s)
	}
	j := f.inv.notes()
	if len(j) != 1 || j[0].Level != provider.LevelWarning {
		t.Fatalf("journal = %+v, want one warning", j)
	}
	if !f.inv.get(testMAC).Reinstall {
		t.Error("the mark was changed")
	}
	if len(f.inv.writes()) != 0 {
		t.Error("state written")
	}
}

func TestBootUnknownInstallerWarns(t *testing.T) {
	t.Run("unregistered installer name", func(t *testing.T) {
		f := newFixture(t, machine(func(m *core.Machine) { m.Platform.Installer = "foo" }), nil)
		s := f.svc.Boot(context.Background(), identity(testMAC))
		if s.OfferInstall || s.ConfirmInstall || s.Default != core.DefaultLocal {
			t.Errorf("script = %+v, want no offer", s)
		}
		j := f.inv.notes()
		if len(j) != 1 || j[0].Level != provider.LevelWarning {
			t.Fatalf("journal = %+v, want one warning", j)
		}
	})
	t.Run("empty installer is intended and silent", func(t *testing.T) {
		f := newFixture(t, machine(func(m *core.Machine) { m.Platform.Installer = "" }), nil)
		s := f.svc.Boot(context.Background(), identity(testMAC))
		if s.OfferInstall {
			t.Errorf("script = %+v, want no offer", s)
		}
		if j := f.inv.notes(); len(j) != 0 {
			t.Errorf("journal = %+v, want none", j)
		}
	})
}

func TestBootWarningIsThrottled(t *testing.T) {
	f := newFixture(t, machine(func(m *core.Machine) { m.Platform.Installer = "foo" }), nil)
	boot := func() { f.svc.Boot(context.Background(), identity(testMAC)) }
	boot()
	boot()
	if n := len(f.inv.notes()); n != 1 {
		t.Fatalf("%d warnings within the window, want 1", n)
	}
	f.clk.advance(9 * time.Minute)
	boot()
	if n := len(f.inv.notes()); n != 1 {
		t.Fatalf("%d warnings after 9 min, want 1", n)
	}
	f.clk.advance(2 * time.Minute)
	boot()
	if n := len(f.inv.notes()); n != 2 {
		t.Fatalf("%d warnings after 11 min, want 2", n)
	}
	// another reason on the same machine is not throttled by the first
	f.inv.with(testMAC, func(m *core.Machine) { m.Platform = nil })
	boot()
	if n := len(f.inv.notes()); n != 3 {
		t.Fatalf("%d warnings after a different reason, want 3", n)
	}
}

func TestBootWarningStoreIsPruned(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	for i := 0; i < maxWarnEntries+10; i++ {
		f.svc.warn.allow("k"+string(rune('a'+i%26))+strings.Repeat("x", i), f.clk.now())
	}
	f.clk.advance(time.Hour)
	f.svc.warn.allow("fresh", f.clk.now())
	if n := f.svc.warn.size(); n > 2 {
		t.Errorf("%d entries left after the window passed, want the fresh one only", n)
	}
}

func TestBootLocalBootByManufacturer(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	cases := []struct {
		manufacturer string
		want         core.LocalBoot
	}{
		{"Dell Inc.", core.LocalExit0},
		{" dell inc. ", core.LocalExit0},
		{"QEMU", core.LocalExit1},
		{"", core.LocalExit1},
	}
	for _, c := range cases {
		id := core.Identity{MAC: testMAC, Manufacturer: c.manufacturer}
		if got := f.svc.Boot(context.Background(), id).LocalBoot; got != c.want {
			t.Errorf("manufacturer %q: LocalBoot = %q, want %q", c.manufacturer, got, c.want)
		}
	}
	// the rule also applies to an unknown machine
	id := core.Identity{MAC: unknownHW, Manufacturer: "Dell Inc."}
	if got := f.svc.Boot(context.Background(), id).LocalBoot; got != core.LocalExit0 {
		t.Errorf("unknown machine: LocalBoot = %q, want exit0", got)
	}
}

func TestBootBothMACForms(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	for _, in := range []string{"02:00:00:00:00:01", "02-00-00-00-00-01", "020000000001"} {
		mac, err := core.NormalizeMAC(in)
		if err != nil {
			t.Fatal(err)
		}
		if s := f.svc.Boot(context.Background(), identity(mac)); s.Menu != core.MenuKnown || !s.OfferInstall {
			t.Errorf("%s: script = %+v", in, s)
		}
	}
}

func TestBootExpires(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	f.inProgress(t0.Add(-3 * time.Hour))
	s := f.svc.Boot(context.Background(), identity(testMAC))
	w := f.inv.writes()
	if len(w) != 1 || w[0].Change.State != core.StateFailed || !w[0].Change.ClearReinstall || !w[0].Change.Since.IsZero() {
		t.Fatalf("writes = %+v, want one failed+ClearReinstall without Since", w)
	}
	if !s.OfferInstall || !s.ConfirmInstall || s.Default != core.DefaultLocal {
		t.Errorf("script after expiry = %+v, want offer with confirmation", s)
	}
}

func TestBootExpiresWithoutPlatform(t *testing.T) {
	// Decide never sets Expire for an in-progress machine without a platform; the deadline must
	// still end the state.
	for name, mod := range map[string]func(m *core.Machine){
		"no platform":      func(m *core.Machine) { m.Platform = nil },
		"empty installer":  func(m *core.Machine) { m.Platform.Installer = "" },
		"unknown platform": func(m *core.Machine) { m.Platform.Installer = "foo" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, machine(mod), nil)
			f.inProgress(t0.Add(-3 * time.Hour))
			f.svc.Boot(context.Background(), identity(testMAC))
			w := f.inv.writes()
			if len(w) != 1 || w[0].Change.State != core.StateFailed || !w[0].Change.ClearReinstall {
				t.Fatalf("writes = %+v, want failed+ClearReinstall", w)
			}
		})
	}
}

func TestBootInProgressWithinDeadlineIsLeftAlone(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	f.inProgress(t0.Add(-time.Hour))
	s := f.svc.Boot(context.Background(), identity(testMAC))
	if s.OfferInstall || len(f.inv.writes()) != 0 {
		t.Errorf("script = %+v, writes = %+v; want no offer and no write", s, f.inv.writes())
	}
}

func TestBootExpiryReReadsUnderTheLock(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	f.inProgress(t0.Add(-3 * time.Hour))
	// the installation finishes between the first read and the locked re-read
	f.inv.onLookup = func(n int, m *core.Machine) {
		if n == 2 {
			m.State = core.StateIdle
		}
	}
	f.svc.Boot(context.Background(), identity(testMAC))
	if w := f.inv.writes(); len(w) != 0 {
		t.Errorf("writes = %+v, want none: the re-read showed the state was already left", w)
	}
}

func TestBootExpirySetStateFailsStillAnswers(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	f.inProgress(t0.Add(-3 * time.Hour))
	f.inv.setStateErr = errors.New("netbox down")
	s := f.svc.Boot(context.Background(), identity(testMAC))
	if s.Menu != core.MenuKnown {
		t.Errorf("script = %+v", s)
	}
}

func TestBootConcurrentExpiryWritesOnce(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	f.inProgress(t0.Add(-3 * time.Hour))
	f.inv.setStateDelay = 5 * time.Millisecond
	parallel(10, func(int) { f.svc.Boot(context.Background(), identity(testMAC)) })
	if n := len(f.inv.writes()); n != 1 {
		t.Errorf("%d expiry writes, want 1", n)
	}
}

// ---- Install ----

func TestInstallHappyErrorNetwork(t *testing.T) {
	t.Run("marked machine", func(t *testing.T) {
		f := newFixture(t, machine(nil), nil)
		spec, _, err := f.svc.Install(context.Background(), identity(testMAC), false)
		if err != nil {
			t.Fatal(err)
		}
		if len(spec.Notice) == 0 {
			t.Errorf("spec = %+v", spec)
		}
		w := f.inv.writes()
		if len(w) != 1 || w[0].Change.State != core.StateInProgress || w[0].Change.Since.IsZero() {
			t.Fatalf("writes = %+v, want one in_progress with Since", w)
		}
		if w[0].Change.ClearReinstall {
			t.Error("the mark must stay until the installation succeeds")
		}
		since := w[0].Change.Since
		if !since.Equal(core.Now(t0)) {
			t.Errorf("since = %v, want %v", since, core.Now(t0))
		}
		if got, want := f.installer.lastPrepTok, token(t, testMAC, since); got != want {
			t.Errorf("Prepare token = %q, want Sign(key, mac, since) %q", got, want)
		}
		if f.inv.get(testMAC).State != core.StateInProgress {
			t.Error("state not in_progress")
		}
	})
	t.Run("unknown", func(t *testing.T) {
		f := newFixture(t, machine(nil), nil)
		_, fb, err := f.svc.Install(context.Background(), identity(unknownHW), true)
		if !errors.Is(err, core.ErrForbidden) {
			t.Errorf("err = %v, want ErrForbidden", err)
		}
		if fb.Menu != core.MenuRestricted {
			t.Errorf("fallback = %+v, want restricted", fb)
		}
		if f.installer.prepareCount() != 0 || len(f.inv.writes()) != 0 {
			t.Error("prepared or wrote for an unknown machine")
		}
	})
	t.Run("lookup network error", func(t *testing.T) {
		f := newFixture(t, machine(nil), nil)
		f.inv.lookupErr = errors.New("netbox down")
		_, _, err := f.svc.Install(context.Background(), identity(testMAC), true)
		if !errors.Is(err, core.ErrForbidden) {
			t.Errorf("err = %v, want ErrForbidden", err)
		}
	})
	t.Run("SetState network error", func(t *testing.T) {
		f := newFixture(t, machine(nil), nil)
		f.inv.setStateErr = errors.New("netbox down")
		spec, fb, err := f.svc.Install(context.Background(), identity(testMAC), false)
		if err == nil || errors.Is(err, core.ErrForbidden) {
			t.Fatalf("err = %v, want a non-forbidden error", err)
		}
		if len(spec.Notice) != 0 || fb.Menu != core.MenuKnown {
			t.Errorf("spec = %+v fallback = %+v", spec, fb)
		}
		if n := f.installer.prepareCount(); n != 0 {
			t.Errorf("Prepare called %d times before the state was written, want 0", n)
		}
	})
}

func TestInstallFillsEnvironment(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	mac, _ := core.NormalizeMAC("02-00-00-00-00-01")
	if _, _, err := f.svc.Install(context.Background(), identity(mac), false); err != nil {
		t.Fatal(err)
	}
	env := f.installer.lastPrepEnv
	if env.MAC.String() != testMAC.String() {
		t.Errorf("env.MAC = %v, want the request MAC", env.MAC)
	}
	if env.AssetsURL.String() != "http://192.0.2.20:8082" ||
		env.SeedBase.String() != "http://192.0.2.10:8081/v1/seed" ||
		env.ReportURL.String() != "http://192.0.2.10:8081/v1/report" {
		t.Errorf("env = %v %v %v", env.AssetsURL, env.SeedBase, env.ReportURL)
	}
}

func TestInstallWhileInProgress(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	f.inProgress(t0.Add(-time.Hour))
	_, _, err := f.svc.Install(context.Background(), identity(testMAC), true)
	if !errors.Is(err, core.ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
	if len(f.inv.writes()) != 0 || f.installer.prepareCount() != 0 {
		t.Error("state or installer touched")
	}
	if got := f.inv.get(testMAC); got.State != core.StateInProgress || !got.StateSince.Equal(t0.Add(-time.Hour)) {
		t.Errorf("state changed: %+v", got)
	}
}

func TestInstallAfterExpiryStartsANewInstallation(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	oldTok := f.inProgress(t0.Add(-3 * time.Hour))
	if _, _, err := f.svc.Install(context.Background(), identity(testMAC), true); err != nil {
		t.Fatal(err)
	}
	if f.installer.lastPrepTok == oldTok {
		t.Error("the new installation reuses the old token")
	}
}

func TestInstallInTheSameSecondGetsAFreshToken(t *testing.T) {
	// failure, then a retry within the same whole second: the signed time has one-second
	// precision, so the new start must still differ from the old one
	f := newFixture(t, machine(nil), nil)
	ctx := context.Background()
	if _, _, err := f.svc.Install(ctx, identity(testMAC), true); err != nil {
		t.Fatal(err)
	}
	oldTok := f.installer.lastPrepTok
	if err := f.svc.Report(ctx, testMAC, oldTok, provider.Result{Event: provider.EventFailure}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Install(ctx, identity(testMAC), true); err != nil {
		t.Fatal(err)
	}
	if f.installer.lastPrepTok == oldTok {
		t.Fatal("the retry got the token of the failed installation")
	}
	before := f.reporter.count()
	if err := f.svc.Report(ctx, testMAC, oldTok, provider.Result{Event: provider.EventSuccess}); !errors.Is(err, core.ErrBadToken) {
		t.Errorf("old token on the new installation: err = %v, want ErrBadToken", err)
	}
	if f.reporter.count() != before {
		t.Error("a reporter ran for the old token")
	}
	if _, err := f.svc.Seed(ctx, testMAC, oldTok, "user-data"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Seed with the old token: err = %v", err)
	}
}

func TestInstallConcurrentOnce(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	f.inv.setStateDelay = 10 * time.Millisecond
	var mu sync.Mutex
	var ok, forbidden int
	parallel(10, func(int) {
		_, _, err := f.svc.Install(context.Background(), identity(testMAC), false)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case err == nil:
			ok++
		case errors.Is(err, core.ErrForbidden):
			forbidden++
		}
	})
	if ok != 1 || forbidden != 9 {
		t.Errorf("ok=%d forbidden=%d, want 1 and 9", ok, forbidden)
	}
	if n := len(f.inv.writes()); n != 1 {
		t.Errorf("%d SetState calls, want 1", n)
	}
	if n := f.installer.prepareCount(); n != 1 {
		t.Errorf("%d Prepare calls, want 1", n)
	}
}

func TestInstallAutoNeedsMark(t *testing.T) {
	f := newFixture(t, machine(func(m *core.Machine) { m.Reinstall = false }), nil)
	_, fb, err := f.svc.Install(context.Background(), identity(testMAC), false)
	if !errors.Is(err, core.ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
	if !fb.OfferInstall || !fb.ConfirmInstall {
		t.Errorf("fallback = %+v, want the known menu with its offer", fb)
	}
	if len(f.inv.writes()) != 0 || f.inv.get(testMAC).State != core.StateIdle {
		t.Error("state changed")
	}
	// the same machine installs when the operator asks for it
	if _, _, err := f.svc.Install(context.Background(), identity(testMAC), true); err != nil {
		t.Errorf("manual install: %v", err)
	}
}

func TestInstallManualNeedsPlatform(t *testing.T) {
	for name, mod := range map[string]func(m *core.Machine){
		"no platform":     func(m *core.Machine) { m.Platform = nil },
		"empty installer": func(m *core.Machine) { m.Platform.Installer = "" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, machine(mod), nil)
			_, _, err := f.svc.Install(context.Background(), identity(testMAC), true)
			if !errors.Is(err, core.ErrForbidden) {
				t.Errorf("err = %v, want ErrForbidden", err)
			}
			if len(f.inv.writes()) != 0 {
				t.Error("state written")
			}
		})
	}
}

func TestInstallInvalidHostnameForbidden(t *testing.T) {
	for _, name := range []string{"Node_01", "all", "-x", "a b", ""} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, machine(func(m *core.Machine) { m.Name = name }), nil)
			_, _, err := f.svc.Install(context.Background(), identity(testMAC), true)
			if !errors.Is(err, core.ErrForbidden) {
				t.Fatalf("err = %v, want ErrForbidden", err)
			}
			if len(f.inv.writes()) != 0 || f.installer.prepareCount() != 0 {
				t.Error("state written or installer called")
			}
			j := f.inv.notes()
			if len(j) != 1 || j[0].Level != provider.LevelWarning {
				t.Errorf("journal = %+v, want one warning", j)
			}
		})
	}
}

func TestInstallUnknownInstallerForbidden(t *testing.T) {
	f := newFixture(t, machine(func(m *core.Machine) { m.Platform.Installer = "foo" }), nil)
	_, _, err := f.svc.Install(context.Background(), identity(testMAC), true)
	if !errors.Is(err, core.ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
	if len(f.inv.writes()) != 0 {
		t.Error("state written before the installer was checked")
	}
}

func TestInstallPrepareFailureEndsTheInstallation(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	f.installer.prepareErr = errors.New("bad input")
	_, _, err := f.svc.Install(context.Background(), identity(testMAC), false)
	if err == nil || errors.Is(err, core.ErrForbidden) {
		t.Fatalf("err = %v, want a non-forbidden error", err)
	}
	w := f.inv.writes()
	if len(w) != 2 || w[1].Change.State != core.StateFailed || !w[1].Change.ClearReinstall {
		t.Errorf("writes = %+v, want in_progress then failed+ClearReinstall", w)
	}
	if f.inv.get(testMAC).State != core.StateFailed {
		t.Error("the machine is left in_progress with a token nobody received")
	}
}

// ---- Seed ----

func TestSeedOnlyInProgress(t *testing.T) {
	since := t0.Add(-10 * time.Minute)
	cases := []struct {
		name  string
		setup func(f *fixture) string // returns the token to present
		want  bool                    // true: bytes expected
	}{
		{"1 valid token, state idle", func(f *fixture) string {
			f.inv.with(testMAC, func(m *core.Machine) { m.State, m.StateSince = core.StateIdle, since })
			return token(t, testMAC, since)
		}, false},
		{"2 valid token, state failed", func(f *fixture) string {
			f.inv.with(testMAC, func(m *core.Machine) { m.State, m.StateSince = core.StateFailed, since })
			return token(t, testMAC, since)
		}, false},
		{"3 valid token, deadline passed", func(f *fixture) string {
			return f.inProgress(t0.Add(-2*time.Hour - time.Second))
		}, false},
		{"4 token of the earlier installation", func(f *fixture) string {
			old := token(t, testMAC, since)
			f.inProgress(since.Add(5 * time.Minute))
			return old
		}, false},
		{"5 foreign token", func(f *fixture) string {
			f.inProgress(since)
			return token(t, otherMAC, since)
		}, false},
		{"5b empty token", func(f *fixture) string { f.inProgress(since); return "" }, false},
		{"6 matching", func(f *fixture) string { return f.inProgress(since) }, true},
		{"6b exactly at the deadline", func(f *fixture) string { return f.inProgress(t0.Add(-2 * time.Hour)) }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, machine(nil), nil)
			tok := c.setup(f)
			got, err := f.svc.Seed(context.Background(), testMAC, tok, "user-data")
			if c.want {
				if err != nil || string(got) != "seed:user-data" {
					t.Fatalf("Seed = %q, %v; want the bytes", got, err)
				}
				return
			}
			if !errors.Is(err, core.ErrNotFound) || got != nil {
				t.Errorf("Seed = %q, %v; want ErrNotFound", got, err)
			}
			if f.installer.seeds != 0 {
				t.Error("the installer was asked for a seed")
			}
		})
	}
}

func TestSeedHandsTheInstallerWhatItNeeds(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	tok := f.inProgress(t0.Add(-time.Minute))
	mac, _ := core.NormalizeMAC("02-00-00-00-00-01")
	if _, err := f.svc.Seed(context.Background(), mac, tok, "meta-data"); err != nil {
		t.Fatal(err)
	}
	if f.installer.lastSeedTok != tok || f.installer.lastSeedFile != "meta-data" ||
		f.installer.lastSeedEnv.MAC.String() != testMAC.String() ||
		!f.installer.lastMachine.StateSince.Equal(t0.Add(-time.Minute)) {
		t.Errorf("installer saw token=%q file=%q env=%+v machine=%+v", f.installer.lastSeedTok,
			f.installer.lastSeedFile, f.installer.lastSeedEnv, f.installer.lastMachine)
	}
}

func TestSeedFailuresLookTheSame(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	tok := f.inProgress(t0.Add(-time.Minute))
	ctx := context.Background()
	check := func(name string, err error) {
		t.Helper()
		if err != core.ErrNotFound { // identical value, not merely wrapped
			t.Errorf("%s: err = %v, want exactly ErrNotFound", name, err)
		}
	}
	_, err := f.svc.Seed(ctx, unknownHW, tok, "user-data")
	check("unknown mac", err)
	f.installer.seedErr = provider.ErrUnknownSeedFile
	_, err = f.svc.Seed(ctx, testMAC, tok, "nope")
	check("unknown file", err)
	f.installer.seedErr = errors.New("template failed")
	_, err = f.svc.Seed(ctx, testMAC, tok, "user-data")
	check("installer failure", err)
	f.installer.seedErr = nil
	f.inv.lookupErr = errors.New("netbox down")
	_, err = f.svc.Seed(ctx, testMAC, tok, "user-data")
	check("inventory failure", err)
	f.inv.lookupErr = nil
	_, err = f.svc.Seed(ctx, net.HardwareAddr{1, 2, 3}, tok, "user-data")
	check("short mac", err)
	f.inv.with(testMAC, func(m *core.Machine) { m.Platform.Installer = "foo" })
	_, err = f.svc.Seed(ctx, testMAC, tok, "user-data")
	check("unregistered installer", err)
}

// ---- Report ----

func TestReport(t *testing.T) {
	since := t0.Add(-10 * time.Minute)
	type want struct {
		err      error
		state    core.State
		clear    bool
		writes   int
		reporter int
	}
	cases := []struct {
		name  string
		setup func(f *fixture) string
		res   provider.Result
		want  want
	}{
		{"started", func(f *fixture) string { return f.inProgress(since) },
			provider.Result{Event: provider.EventStarted}, want{nil, core.StateInProgress, false, 0, 0}},
		{"success", func(f *fixture) string { return f.inProgress(since) },
			provider.Result{Event: provider.EventSuccess}, want{nil, core.StateIdle, true, 1, 1}},
		{"failure", func(f *fixture) string { return f.inProgress(since) },
			provider.Result{Event: provider.EventFailure}, want{nil, core.StateFailed, true, 1, 1}},
		{"foreign token", func(f *fixture) string { f.inProgress(since); return token(t, otherMAC, since) },
			provider.Result{Event: provider.EventSuccess}, want{core.ErrBadToken, core.StateInProgress, false, 0, 0}},
		{"empty token", func(f *fixture) string { f.inProgress(since); return "" },
			provider.Result{Event: provider.EventSuccess}, want{core.ErrBadToken, core.StateInProgress, false, 0, 0}},
		{"valid token but state idle", func(f *fixture) string {
			f.inv.with(testMAC, func(m *core.Machine) { m.State, m.StateSince = core.StateIdle, since })
			return token(t, testMAC, since)
		}, provider.Result{Event: provider.EventSuccess}, want{core.ErrBadToken, core.StateIdle, false, 0, 0}},
		{"valid token but state failed", func(f *fixture) string {
			f.inv.with(testMAC, func(m *core.Machine) { m.State, m.StateSince = core.StateFailed, since })
			return token(t, testMAC, since)
		}, provider.Result{Event: provider.EventFailure}, want{core.ErrBadToken, core.StateFailed, false, 0, 0}},
		{"old since, state in progress", func(f *fixture) string {
			old := token(t, testMAC, since)
			f.inProgress(since.Add(time.Minute))
			return old
		}, provider.Result{Event: provider.EventSuccess}, want{core.ErrBadToken, core.StateInProgress, false, 0, 0}},
		{"unknown event", func(f *fixture) string { return f.inProgress(since) },
			provider.Result{Event: "done"}, want{ErrInvalidEvent, core.StateInProgress, false, 0, 0}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, machine(nil), nil)
			tok := c.setup(f)
			err := f.svc.Report(context.Background(), testMAC, tok, c.res)
			if !errors.Is(err, c.want.err) || (c.want.err == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, c.want.err)
			}
			w := f.inv.writes()
			if len(w) != c.want.writes {
				t.Fatalf("writes = %+v, want %d", w, c.want.writes)
			}
			if got := f.inv.get(testMAC).State; got != c.want.state {
				t.Errorf("state = %q, want %q", got, c.want.state)
			}
			if len(w) == 1 {
				if w[0].Change.ClearReinstall != c.want.clear || !w[0].Change.Since.IsZero() || w[0].Change.State != c.want.state {
					t.Errorf("change = %+v", w[0].Change)
				}
			}
			if n := f.reporter.count(); n != c.want.reporter {
				t.Errorf("reporter calls = %d, want %d", n, c.want.reporter)
			}
			f.noTokenIn(tok)
		})
	}
}

func TestReportUnknownMachineAndInventoryError(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	if err := f.svc.Report(context.Background(), unknownHW, "x", provider.Result{Event: provider.EventSuccess}); !errors.Is(err, core.ErrBadToken) {
		t.Errorf("unknown machine: err = %v, want ErrBadToken", err)
	}
	f.inv.lookupErr = errors.New("netbox down")
	err := f.svc.Report(context.Background(), testMAC, "x", provider.Result{Event: provider.EventSuccess})
	if err == nil || errors.Is(err, core.ErrBadToken) {
		t.Errorf("inventory error: err = %v, want a non-token error", err)
	}
	if err := f.svc.Report(context.Background(), net.HardwareAddr{1}, "x", provider.Result{Event: provider.EventSuccess}); !errors.Is(err, core.ErrBadToken) {
		t.Errorf("short mac: err = %v, want ErrBadToken", err)
	}
}

func TestReportPassesMACAndTimeToReporters(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	tok := f.inProgress(t0.Add(-time.Minute))
	mac, _ := core.NormalizeMAC("02-00-00-00-00-01")
	if err := f.svc.Report(context.Background(), mac, tok, provider.Result{Event: provider.EventSuccess, Message: "ok"}); err != nil {
		t.Fatal(err)
	}
	r := f.reporter.results[0]
	if r.MAC.String() != testMAC.String() || !r.At.Equal(t0) || r.Message != "ok" {
		t.Errorf("result = %+v", r)
	}
	if f.reporter.machines[0].Name != "node-test-01" {
		t.Errorf("machine = %+v", f.reporter.machines[0])
	}
}

func TestReportReplayStartsOnboardingOnce(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	tok := f.inProgress(t0.Add(-time.Minute))
	ok := provider.Result{Event: provider.EventSuccess}
	if err := f.svc.Report(context.Background(), testMAC, tok, ok); err != nil {
		t.Fatal(err)
	}
	// since is unchanged on success, so the token still verifies: only the state refuses it
	if err := f.svc.Report(context.Background(), testMAC, tok, ok); !errors.Is(err, core.ErrBadToken) {
		t.Fatalf("replay: err = %v, want ErrBadToken", err)
	}
	if n := f.reporter.count(); n != 1 {
		t.Errorf("reporter called %d times, want 1", n)
	}
}

func TestReportConcurrentOnce(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	tok := f.inProgress(t0.Add(-time.Minute))
	f.inv.setStateDelay = 10 * time.Millisecond
	var mu sync.Mutex
	var ok, bad int
	parallel(10, func(int) {
		err := f.svc.Report(context.Background(), testMAC, tok, provider.Result{Event: provider.EventSuccess})
		mu.Lock()
		defer mu.Unlock()
		switch {
		case err == nil:
			ok++
		case errors.Is(err, core.ErrBadToken):
			bad++
		}
	})
	if ok != 1 || bad != 9 {
		t.Errorf("ok=%d bad=%d, want 1 and 9", ok, bad)
	}
	if n := len(f.inv.writes()); n != 1 {
		t.Errorf("%d SetState calls, want 1", n)
	}
	if n := f.reporter.count(); n != 1 {
		t.Errorf("%d reporter calls, want 1", n)
	}
}

func TestReportSetStateFails(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	tok := f.inProgress(t0.Add(-time.Minute))
	f.inv.setStateErr = errors.New("netbox down")
	err := f.svc.Report(context.Background(), testMAC, tok, provider.Result{Event: provider.EventSuccess})
	if err == nil || errors.Is(err, core.ErrBadToken) {
		t.Fatalf("err = %v, want a non-token error", err)
	}
	if n := f.reporter.count(); n != 0 {
		t.Errorf("reporter called %d times although the state was not written", n)
	}
	if j := f.inv.notes(); len(j) != 0 {
		t.Errorf("journal = %+v, want nothing about a finished installation", j)
	}
	// the machine stays in_progress, so the machine's own retry can succeed
	f.inv.setStateErr = nil
	if err := f.svc.Report(context.Background(), testMAC, tok, provider.Result{Event: provider.EventSuccess}); err != nil {
		t.Errorf("retry: %v", err)
	}
}

func TestReportClientCancelStillReports(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	tok := f.inProgress(t0.Add(-time.Minute))
	ctx, cancel := context.WithCancel(context.Background())
	f.inv.afterSetState = cancel
	if err := f.svc.Report(ctx, testMAC, tok, provider.Result{Event: provider.EventSuccess}); err != nil {
		t.Fatal(err)
	}
	if n := f.reporter.count(); n != 1 {
		t.Fatalf("reporter calls = %d, want 1", n)
	}
	if f.reporter.ctxErrs[0] != nil {
		t.Errorf("reporter ran under a cancelled context: %v", f.reporter.ctxErrs[0])
	}
	var finished int
	for _, j := range f.inv.notes() {
		if j.CtxError != nil {
			t.Errorf("journal write ran under a cancelled context: %v", j.CtxError)
		}
		finished++
	}
	if finished == 0 {
		t.Error("no journal entry written after the cancel")
	}
}

func TestReportReporterErrorJournals(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	tok := f.inProgress(t0.Add(-time.Minute))
	f.reporter.err = errors.New("POST http://192.0.2.30/start?token=" + tok + " failed:\nstatus 500")
	if err := f.svc.Report(context.Background(), testMAC, tok, provider.Result{Event: provider.EventSuccess}); err != nil {
		t.Fatalf("a reporter error changed the result: %v", err)
	}
	if got := f.inv.get(testMAC).State; got != core.StateIdle {
		t.Errorf("state = %q, want idle: a reporter error must not undo the installation", got)
	}
	var warned bool
	for _, j := range f.inv.notes() {
		if j.Level == provider.LevelWarning && strings.Contains(j.Note, "fake") {
			warned = true
			if strings.ContainsAny(j.Note, "\r\n") {
				t.Errorf("note spans lines: %q", j.Note)
			}
		}
	}
	if !warned {
		t.Errorf("no warning for the reporter error: %+v", f.inv.notes())
	}
	f.noTokenIn(tok)
}

func TestReportReporterNoteJournals(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	tok := f.inProgress(t0.Add(-time.Minute))
	f.reporter.note = "onboarding job 42 started"
	if err := f.svc.Report(context.Background(), testMAC, tok, provider.Result{Event: provider.EventSuccess}); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, j := range f.inv.notes() {
		if j.Level == provider.LevelInfo && strings.Contains(j.Note, "onboarding job 42 started") {
			found = true
		}
	}
	if !found {
		t.Errorf("journal = %+v, want an info entry with the note", f.inv.notes())
	}
}

func TestReportLongReporterErrorIsShortened(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	tok := f.inProgress(t0.Add(-time.Minute))
	f.reporter.err = errors.New(strings.Repeat("e", 5000))
	if err := f.svc.Report(context.Background(), testMAC, tok, provider.Result{Event: provider.EventSuccess}); err != nil {
		t.Fatal(err)
	}
	for _, j := range f.inv.notes() {
		if len(j.Note) > 400 {
			t.Errorf("note of %d bytes, want it shortened", len(j.Note))
		}
	}
}

// A terminal event or an expiry ends the token: since is unchanged on idle and failed, so the
// state check is the only thing that refuses it afterwards.
func TestTokenDiesWithTheInstallation(t *testing.T) {
	ends := map[string]func(f *fixture, tok string){
		"success": func(f *fixture, tok string) {
			if err := f.svc.Report(context.Background(), testMAC, tok, provider.Result{Event: provider.EventSuccess}); err != nil {
				t.Fatal(err)
			}
		},
		"failure": func(f *fixture, tok string) {
			if err := f.svc.Report(context.Background(), testMAC, tok, provider.Result{Event: provider.EventFailure}); err != nil {
				t.Fatal(err)
			}
		},
		"boot expiry": func(f *fixture, _ string) {
			f.clk.advance(3 * time.Hour)
			f.svc.Boot(context.Background(), identity(testMAC))
		},
		"sweep expiry": func(f *fixture, _ string) {
			f.clk.advance(3 * time.Hour)
			if n, err := f.svc.Sweep(context.Background()); err != nil || n != 1 {
				t.Fatalf("Sweep = %d, %v", n, err)
			}
		},
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, machine(nil), nil)
			since := t0.Add(-time.Minute)
			tok := f.inProgress(since)
			end(f, tok)
			if got := f.inv.get(testMAC); got.State == core.StateInProgress || !got.StateSince.Equal(since) {
				t.Fatalf("precondition: state %q since %v", got.State, got.StateSince)
			}
			if _, err := f.svc.Seed(context.Background(), testMAC, tok, "user-data"); !errors.Is(err, core.ErrNotFound) {
				t.Errorf("Seed with the old token: err = %v, want ErrNotFound", err)
			}
			before := f.reporter.count()
			if err := f.svc.Report(context.Background(), testMAC, tok, provider.Result{Event: provider.EventSuccess}); !errors.Is(err, core.ErrBadToken) {
				t.Errorf("Report with the old token: err = %v, want ErrBadToken", err)
			}
			if f.reporter.count() != before {
				t.Error("a reporter ran for a dead token")
			}
		})
	}
}

// ---- Sweep ----

func TestSweep(t *testing.T) {
	a := machine(func(m *core.Machine) {
		m.Ref.ID = 1
		m.State = core.StateInProgress
		m.StateSince = t0.Add(-3 * time.Hour)
	})
	b := machine(func(m *core.Machine) {
		m.Ref.ID = 2
		m.Name = "node-test-02"
		m.State = core.StateInProgress
		m.StateSince = t0.Add(-5 * time.Hour)
	})
	c := machine(func(m *core.Machine) {
		m.Ref.ID = 3
		m.Name = "node-test-03"
		m.State = core.StateInProgress
		m.StateSince = t0.Add(-time.Minute)
	})
	d := machine(func(m *core.Machine) { m.Ref.ID = 4; m.Name = "node-test-04" })
	f := newFixture(t, nil, nil)
	f.inv = newInventory(a, b, c, d)
	f.opts.Inventory = f.inv
	f.svc, _ = New(f.opts)

	n, err := f.svc.Sweep(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("Sweep = %d, %v; want 2, nil", n, err)
	}
	for _, w := range f.inv.writes() {
		if w.Change.State != core.StateFailed || !w.Change.ClearReinstall {
			t.Errorf("write = %+v, want failed+ClearReinstall", w)
		}
	}
	if c.State != core.StateInProgress || d.State != core.StateIdle {
		t.Error("a fresh or idle machine was touched")
	}
	if n, _ := f.svc.Sweep(context.Background()); n != 0 {
		t.Errorf("second Sweep = %d, want 0", n)
	}
}

func TestSweepExpiresWithoutPlatform(t *testing.T) {
	f := newFixture(t, machine(func(m *core.Machine) { m.Platform = nil }), nil)
	f.inProgress(t0.Add(-3 * time.Hour))
	if n, err := f.svc.Sweep(context.Background()); err != nil || n != 1 {
		t.Fatalf("Sweep = %d, %v; want 1, nil", n, err)
	}
}

func TestSweepRechecksUnderTheLock(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	f.inProgress(t0.Add(-3 * time.Hour))
	// the installation finishes between the listing and the locked re-check
	f.inv.onList = func(n int, all []core.Machine) []core.Machine {
		if n == 2 {
			return nil
		}
		return all
	}
	n, err := f.svc.Sweep(context.Background())
	if err != nil || n != 0 {
		t.Errorf("Sweep = %d, %v; want 0, nil", n, err)
	}
	if len(f.inv.writes()) != 0 {
		t.Error("expired a machine that had already left in_progress")
	}
}

func TestSweepSkipsAReinstalledMachine(t *testing.T) {
	f := newFixture(t, machine(nil), nil)
	f.inProgress(t0.Add(-3 * time.Hour))
	// between listing and the locked re-check the machine was reinstalled: same object, new start (the new one is also overdue, so only the start time tells them apart)
	f.inv.onList = func(n int, all []core.Machine) []core.Machine {
		if n == 2 {
			for i := range all {
				all[i].StateSince = t0.Add(-150 * time.Minute) // newer, but itself past the deadline
			}
		}
		return all
	}
	if n, err := f.svc.Sweep(context.Background()); err != nil || n != 0 {
		t.Errorf("Sweep = %d, %v; want 0, nil", n, err)
	}
	if len(f.inv.writes()) != 0 {
		t.Error("expired an installation other than the one that was listed")
	}
}

func TestSweepErrors(t *testing.T) {
	t.Run("list fails", func(t *testing.T) {
		f := newFixture(t, machine(nil), nil)
		f.inv.listErr = errors.New("netbox down")
		if n, err := f.svc.Sweep(context.Background()); err == nil || n != 0 {
			t.Errorf("Sweep = %d, %v", n, err)
		}
	})
	t.Run("one write fails, the others go on", func(t *testing.T) {
		a := machine(func(m *core.Machine) {
			m.Ref.ID = 1
			m.State = core.StateInProgress
			m.StateSince = t0.Add(-3 * time.Hour)
		})
		b := machine(func(m *core.Machine) {
			m.Ref.ID = 2
			m.Name = "node-test-02"
			m.State = core.StateInProgress
			m.StateSince = t0.Add(-3 * time.Hour)
		})
		f := newFixture(t, nil, nil)
		f.inv = newInventory(a, b)
		f.opts.Inventory = f.inv
		f.svc, _ = New(f.opts)
		var calls int
		var mu sync.Mutex
		f.inv.afterSetState = func() { mu.Lock(); calls++; mu.Unlock() }
		f.inv.setStateErr = errors.New("netbox down")
		n, err := f.svc.Sweep(context.Background())
		if err == nil || n != 0 {
			t.Errorf("Sweep = %d, %v; want 0 and an error", n, err)
		}
		f.inv.setStateErr = nil
		if n, err := f.svc.Sweep(context.Background()); err != nil || n != 2 {
			t.Errorf("retry Sweep = %d, %v; want 2, nil", n, err)
		}
	})
}

func TestHelpers(t *testing.T) {
	if got := short("abcdef", 4); got != "abc…" {
		t.Errorf("short = %q", got)
	}
	if got := short("äöü", 10); got != "äöü" {
		t.Errorf("short = %q", got)
	}
	if got := short("äöüäöü", 4); got != "äöü…" {
		t.Errorf("short cut inside a rune: %q", got)
	}
	if got := scrub("a TOKEN b\nc", "TOKEN"); got != "a *** b c" {
		t.Errorf("scrub = %q", got)
	}
	if got := scrub("plain", ""); got != "plain" {
		t.Errorf("scrub with empty token = %q", got)
	}
}
