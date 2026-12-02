// SPDX-License-Identifier: AGPL-3.0-or-later

package broker

import (
	"context"
	"errors"
	"net"
	"net/url"

	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

// Boot answers a booting machine. It never fails: whatever goes wrong, the machine gets a
// script, and an unknown or unreadable machine gets the restricted one that boots locally.
func (s *Service) Boot(ctx context.Context, id core.Identity) provider.BootScript {
	if !validMAC(id.MAC) {
		return s.script(id, nil, core.Decide(nil, core.ErrNotFound, s.now(), s.deadline))
	}
	m, err := s.lookup(ctx, id)
	if err != nil {
		if !errors.Is(err, core.ErrNotFound) {
			s.log.Warn("inventory lookup failed; answering with the restricted menu", "mac", id.MAC.String(), "err", err)
		}
		return s.script(id, nil, core.Decide(nil, err, s.now(), s.deadline))
	}
	now := s.now()
	dec := core.Decide(&m, nil, now, s.deadline)
	if dec.Expire || s.stale(m, now) {
		m = s.expire(ctx, id, m)
		now = s.now()
		dec = core.Decide(&m, nil, now, s.deadline)
	}
	dec = s.checkInstaller(ctx, id.MAC, m, dec)
	return s.script(id, &m, dec)
}

// expire ends a stale installation. It re-reads the machine under the lock, because the
// installation may have reported in the meantime, and returns the machine as it is afterwards.
func (s *Service) expire(ctx context.Context, id core.Identity, m core.Machine) core.Machine {
	unlock := s.locks.Lock(refKey(m.Ref))
	defer unlock()
	fresh, err := s.lookup(ctx, id)
	if err != nil {
		s.log.Warn("re-read before expiry failed", "mac", id.MAC.String(), "err", err)
		return m
	}
	if !s.stale(fresh, s.now()) {
		return fresh
	}
	if err := s.setState(ctx, fresh.Ref, core.StateChange{State: core.StateFailed, ClearReinstall: true}); err != nil {
		s.log.Warn("expiring an installation failed", "mac", id.MAC.String(), "err", err)
		return fresh
	}
	fresh.State, fresh.Reinstall = core.StateFailed, false
	s.journal(ctx, fresh.Ref, provider.LevelWarning, "Installation did not report back within "+s.deadline.String()+"; state set to failed.")
	return fresh
}

// checkInstaller withdraws the install offer when no registered installer can serve the
// machine's platform, and says why in the journal (at most once per window).
func (s *Service) checkInstaller(ctx context.Context, mac net.HardwareAddr, m core.Machine, dec core.Decision) core.Decision {
	switch {
	case m.Platform == nil:
		if m.Reinstall {
			s.warnOnce(ctx, mac, m, "no-platform", "Reinstall is marked but no platform is assigned; booting from the local disk.")
		}
		return dec
	case m.Platform.Installer == "":
		return dec // intended: this platform is not installed by Bootpilot
	}
	if _, ok := s.installerFor(m); ok {
		return dec
	}
	s.warnOnce(ctx, mac, m, "unknown-installer",
		"Platform names the installer \""+core.CleanLabel(m.Platform.Installer)+"\", which is not registered; no installation offered.")
	dec.OfferInstall, dec.ConfirmInstall, dec.Default = false, false, core.DefaultLocal
	return dec
}

// script turns a decision into what the boot target renders. m is nil for an unknown machine.
func (s *Service) script(id core.Identity, m *core.Machine, dec core.Decision) provider.BootScript {
	title := "unknown"
	if m != nil {
		title = m.Name
	}
	bs := provider.BootScript{
		Title:          title,
		MAC:            id.MAC,
		Menu:           dec.Menu,
		Default:        dec.Default,
		Timeout:        s.timeout,
		OfferInstall:   dec.OfferInstall,
		ConfirmInstall: dec.ConfirmInstall,
		LocalBoot:      s.rules.For(id.Manufacturer, s.localBoot),
	}
	if dec.OfferInstall && validMAC(id.MAC) {
		u := *s.installURL
		u.RawQuery = url.Values{"mac": {id.MAC.String()}}.Encode()
		bs.InstallURL = u.String()
	}
	return bs
}
