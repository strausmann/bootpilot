// SPDX-License-Identifier: AGPL-3.0-or-later

package broker

import (
	"context"
	"fmt"
	"time"

	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

// Install starts an installation. manual is true when the operator chose the menu entry; an
// automatic start (the timer ran out on the install entry) additionally needs the reinstall
// mark. The BootScript is the menu to fall back to when the installation cannot start; it is
// returned together with an error.
//
// The order is fixed: the state is written first, the token is signed from exactly the start
// time that was written, and only then is the installer asked. The lock per machine makes the
// first of several simultaneous calls the only one that gets this far.
func (s *Service) Install(ctx context.Context, id core.Identity, manual bool) (provider.InstallSpec, provider.BootScript, error) {
	restricted := func() provider.BootScript {
		return s.script(id, nil, core.Decide(nil, core.ErrNotFound, s.now(), s.deadline))
	}
	if !validMAC(id.MAC) {
		return provider.InstallSpec{}, restricted(), core.ErrForbidden
	}
	first, err := s.lookup(ctx, id)
	if err != nil {
		return provider.InstallSpec{}, restricted(), core.ErrForbidden
	}

	unlock := s.locks.Lock(refKey(first.Ref))
	defer unlock()
	m, err := s.lookup(ctx, id)
	if err != nil {
		return provider.InstallSpec{}, restricted(), core.ErrForbidden
	}
	now := s.now()
	dec := core.Decide(&m, nil, now, s.deadline)
	fallback := s.script(id, &m, s.checkInstaller(ctx, id.MAC, m, dec))
	if !dec.OfferInstall || (!manual && dec.Default != core.DefaultInstall) {
		return provider.InstallSpec{}, fallback, core.ErrForbidden
	}
	inst, ok := s.installerFor(m)
	if !ok {
		s.warnOnce(ctx, id.MAC, m, "unknown-installer", "Installation refused: the platform's installer is not registered.")
		return provider.InstallSpec{}, fallback, core.ErrForbidden
	}
	if !core.ValidHostname(m.Name) {
		s.warnOnce(ctx, id.MAC, m, "bad-hostname", "Installation refused: the object name is not a valid host name.")
		return provider.InstallSpec{}, fallback, core.ErrForbidden
	}

	since := core.Now(now)
	if !since.After(m.StateSince) {
		// The token signs whole seconds. A start in the same second as the previous one (a retry
		// right after a failure) would reproduce the previous token and revive it.
		since = core.Now(m.StateSince).Add(time.Second)
	}
	if err := s.setState(ctx, m.Ref, core.StateChange{State: core.StateInProgress, Since: since}); err != nil {
		return provider.InstallSpec{}, fallback, fmt.Errorf("broker: start installation: %w", err)
	}
	m.State, m.StateSince = core.StateInProgress, since
	tok, err := s.sign(id.MAC, since)
	if err == nil {
		var spec provider.InstallSpec
		if spec, err = inst.Prepare(ctx, m, tok, s.env(id.MAC)); err == nil {
			s.journal(ctx, m.Ref, provider.LevelInfo, "Installation started ("+inst.Name()+").")
			return spec, fallback, nil
		}
	}
	// The state says in progress but nobody received a token. End it now rather than leave the
	// machine blocked until the deadline; the mark goes too, or every boot would try again.
	s.log.Warn("preparing the installation failed", "mac", id.MAC.String(), "err", err)
	if serr := s.setState(ctx, m.Ref, core.StateChange{State: core.StateFailed, ClearReinstall: true}); serr != nil {
		s.log.Warn("could not end the failed installation start", "mac", id.MAC.String(), "err", serr)
	}
	s.journal(ctx, m.Ref, provider.LevelWarning, "Installation could not be prepared: "+short(scrub(err.Error(), tok), maxNote))
	return provider.InstallSpec{}, fallback, fmt.Errorf("broker: prepare installation: %w", err)
}
