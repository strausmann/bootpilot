// SPDX-License-Identifier: AGPL-3.0-or-later

// Package broker ties the pieces together: it looks a booting machine up in the inventory,
// decides what to offer it, starts an installation, hands out the answer files, accepts the
// machine's report and ends installations that never reported back.
//
// The broker depends on the interfaces in internal/provider only (ADR-0001); the
// implementations are wired in from outside.
package broker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/strausmann/bootpilot/internal/callback"
	"github.com/strausmann/bootpilot/internal/config"
	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/keyedmutex"
	"github.com/strausmann/bootpilot/internal/provider"
)

// ErrInvalidEvent is returned by Report for an event other than started, success or failure.
var ErrInvalidEvent = errors.New("invalid report event")

const (
	// warnWindow is how long the same warning for the same machine is not repeated.
	warnWindow = 10 * time.Minute
	// maxWarnEntries bounds the warning store; older entries are dropped first when it fills.
	maxWarnEntries = 1024
	// reportTimeout bounds the reporters and the journal after a terminal report.
	reportTimeout = 10 * time.Second
	// maxNote is the longest journal text written for a reporter outcome.
	maxNote = 300
)

// Options configures a Service.
type Options struct {
	Inventory  provider.Inventory
	Installers []provider.Installer
	Reporters  []provider.Reporter
	// PublicURL is the address machines use to reach Bootpilot; AssetsURL the one for the
	// installer images.
	PublicURL, AssetsURL *url.URL
	// Timeout is the menu timer, Deadline the longest an installation may take, LookupTimeout the
	// limit for every single inventory call.
	Timeout, Deadline, LookupTimeout time.Duration
	// LocalBoot is the default exit to the local disk; LocalBootRules overrides it by manufacturer.
	LocalBoot      core.LocalBoot
	LocalBootRules config.LocalBootRules
	CallbackKey    []byte
	// Now defaults to time.Now, Log to slog.Default().
	Now func() time.Time
	Log *slog.Logger
}

// Service is the broker. It is safe for concurrent use.
type Service struct {
	inv        provider.Inventory
	installers map[string]provider.Installer
	reporters  []provider.Reporter

	seedBase, reportURL, installURL, assetsURL *url.URL

	timeout, deadline, lookupTimeout time.Duration
	localBoot                        core.LocalBoot
	rules                            config.LocalBootRules
	key                              []byte
	now                              func() time.Time
	log                              *slog.Logger

	// locks serialises every read-decide-write sequence per machine (keyed by inventory object,
	// so a machine with several network ports is one key, and Sweep, which sees no MAC, uses the
	// same key). The lock is held while the inventory is called; the time it can be held is
	// bounded by LookupTimeout on each of those calls, and by nothing else: the reporters and
	// the journal run after it is released.
	locks keyedmutex.Mutex
	warn  warnings
}

// New checks the options and returns a Service.
func New(o Options) (*Service, error) {
	switch {
	case o.Inventory == nil:
		return nil, errors.New("broker: inventory is required")
	case o.PublicURL == nil || o.AssetsURL == nil:
		return nil, errors.New("broker: public and assets URL are required")
	case !httpURL(o.PublicURL) || !httpURL(o.AssetsURL):
		return nil, errors.New("broker: public and assets URL must be http(s) URLs with a host")
	case len(o.CallbackKey) == 0:
		return nil, errors.New("broker: callback key is required")
	case o.Deadline <= 0 || o.Timeout <= 0 || o.LookupTimeout <= 0:
		return nil, errors.New("broker: timeout, deadline and lookup timeout must be positive")
	case o.LocalBoot != core.LocalExit0 && o.LocalBoot != core.LocalExit1:
		return nil, errors.New("broker: local boot must be exit0 or exit1")
	}
	s := &Service{
		inv:           o.Inventory,
		installers:    map[string]provider.Installer{},
		assetsURL:     o.AssetsURL,
		timeout:       o.Timeout,
		deadline:      o.Deadline,
		lookupTimeout: o.LookupTimeout,
		localBoot:     o.LocalBoot,
		rules:         o.LocalBootRules,
		key:           o.CallbackKey,
		now:           o.Now,
		log:           o.Log,
	}
	for _, in := range o.Installers {
		if in == nil {
			return nil, errors.New("broker: nil installer")
		}
		if _, dup := s.installers[in.Name()]; dup {
			return nil, fmt.Errorf("broker: installer %q registered twice", in.Name())
		}
		s.installers[in.Name()] = in
	}
	for _, r := range o.Reporters {
		if r == nil {
			return nil, errors.New("broker: nil reporter")
		}
	}
	s.reporters = append([]provider.Reporter(nil), o.Reporters...)
	if s.now == nil {
		s.now = time.Now
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	s.seedBase = o.PublicURL.JoinPath("v1", "seed")
	s.reportURL = o.PublicURL.JoinPath("v1", "report")
	s.installURL = o.PublicURL.JoinPath("v1", "install")
	return s, nil
}

func httpURL(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// validMAC reports whether mac is a 48-bit address. Callers parse the text form with
// core.NormalizeMAC, which accepts colons, hyphens and none.
func validMAC(mac net.HardwareAddr) bool { return len(mac) == 6 }

// lookup finds the machine for id within LookupTimeout.
func (s *Service) lookup(ctx context.Context, id core.Identity) (core.Machine, error) {
	ctx, cancel := context.WithTimeout(ctx, s.lookupTimeout)
	defer cancel()
	return s.inv.Lookup(ctx, id)
}

func (s *Service) setState(ctx context.Context, ref core.MachineRef, ch core.StateChange) error {
	ctx, cancel := context.WithTimeout(ctx, s.lookupTimeout)
	defer cancel()
	return s.inv.SetState(ctx, ref, ch)
}

// journal writes a note and only logs a failure to do so.
func (s *Service) journal(ctx context.Context, ref core.MachineRef, level, note string) {
	ctx, cancel := context.WithTimeout(ctx, s.lookupTimeout)
	defer cancel()
	if err := s.inv.Journal(ctx, []core.MachineRef{ref}, level, note); err != nil {
		s.log.Warn("journal write failed", "kind", string(ref.Kind), "id", ref.ID, "err", err)
	}
}

func refKey(ref core.MachineRef) string { return fmt.Sprintf("%s:%d", ref.Kind, ref.ID) }

// stale reports whether m is in progress for longer than the deadline. core.Decide only says so
// for machines that have an installer; a machine without one must not stay in progress forever.
func (s *Service) stale(m core.Machine, now time.Time) bool {
	return m.State == core.StateInProgress && now.Sub(m.StateSince) > s.deadline
}

func (s *Service) env(mac net.HardwareAddr) provider.InstallEnv {
	return provider.InstallEnv{AssetsURL: s.assetsURL, SeedBase: s.seedBase, ReportURL: s.reportURL, MAC: mac}
}

// installerFor returns the registered installer for m's platform.
func (s *Service) installerFor(m core.Machine) (provider.Installer, bool) {
	if m.Platform == nil || m.Platform.Installer == "" {
		return nil, false
	}
	in, ok := s.installers[m.Platform.Installer]
	return in, ok
}

// warnings is a time-window store: the same key is allowed once per window.
type warnings struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// allow reports whether key may be used now, and records the use if so.
func (w *warnings) allow(key string, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.seen == nil {
		w.seen = map[string]time.Time{}
	}
	if at, ok := w.seen[key]; ok && now.Sub(at) < warnWindow {
		return false
	}
	if len(w.seen) >= maxWarnEntries {
		for k, at := range w.seen {
			if now.Sub(at) >= warnWindow {
				delete(w.seen, k)
			}
		}
		for k := range w.seen { // still full: everything is recent, drop one
			if len(w.seen) < maxWarnEntries {
				break
			}
			delete(w.seen, k)
		}
	}
	w.seen[key] = now
	return true
}

func (w *warnings) size() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.seen)
}

// warnOnce writes a journal warning for m unless the same reason was written for the same MAC
// within the window.
func (s *Service) warnOnce(ctx context.Context, mac net.HardwareAddr, m core.Machine, reason, note string) {
	if !s.warn.allow("warn:"+mac.String()+":"+reason, s.now()) {
		return
	}
	s.journal(ctx, m.Ref, provider.LevelWarning, note)
}

// short cuts s to at most n runes, marking the cut with an ellipsis.
func short(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// scrub removes the token and line breaks from a text that is about to be journaled.
func scrub(s, token string) string {
	if token != "" {
		s = strings.ReplaceAll(s, token, "***")
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

// sign returns the token for mac and an installation that started at since.
func (s *Service) sign(mac net.HardwareAddr, since time.Time) (string, error) {
	return callback.Sign(s.key, mac, since)
}
