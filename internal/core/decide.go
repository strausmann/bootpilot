// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"time"
)

// MenuKind selects the boot menu variant.
type MenuKind string

// The menu variants: known machines see their own menu, everything else the restricted one.
const (
	MenuKnown      MenuKind = "known"
	MenuRestricted MenuKind = "restricted"
)

// DefaultChoice is the menu entry that starts when the timer runs out.
type DefaultChoice string

// The possible defaults.
const (
	DefaultLocal   DefaultChoice = "local"
	DefaultInstall DefaultChoice = "install"
)

// Decision is the outcome of Decide. Expire asks the caller to reset a stale in-progress state.
type Decision struct {
	Menu           MenuKind
	Default        DefaultChoice
	OfferInstall   bool
	ConfirmInstall bool
	Expire         bool
}

var restricted = Decision{Menu: MenuRestricted, Default: DefaultLocal}

// Decide chooses what a machine is shown. It is pure: no I/O and no knowledge of any installer.
//
// Installation is never the default unless the machine is known, has a platform with an
// installer, is not mid-installation and carries the reinstall mark.
func Decide(m *Machine, lookupErr error, now time.Time, deadline time.Duration) Decision {
	if lookupErr != nil || m == nil {
		return restricted
	}
	known := Decision{Menu: MenuKnown, Default: DefaultLocal}
	switch m.State {
	case StatePendingApproval:
		return restricted
	case StateUnset, StateIdle, StateFailed, StateInProgress:
	default:
		return restricted
	}
	if m.Platform == nil || m.Platform.Installer == "" {
		return known
	}
	if m.State == StateInProgress {
		if now.Sub(m.StateSince) <= deadline {
			return known
		}
		known.OfferInstall = true
		known.ConfirmInstall = true
		known.Expire = true
		return known
	}
	known.OfferInstall = true
	if m.Reinstall {
		known.Default = DefaultInstall
	} else {
		known.ConfirmInstall = true
	}
	return known
}
