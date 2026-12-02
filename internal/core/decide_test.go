// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestDecide(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	const deadline = 2 * time.Hour

	withInstaller := &PlatformInfo{Slug: "os-test", Installer: "test-installer", AssetsDir: "os/1", ISOName: "x.iso"}
	noInstaller := &PlatformInfo{Slug: "os-test"}
	machine := func(p *PlatformInfo, s State, reinstall bool, since time.Duration) *Machine {
		return &Machine{Name: "node-test-01", Platform: p, State: s, Reinstall: reinstall, StateSince: now.Add(-since)}
	}

	restricted := Decision{Menu: MenuRestricted, Default: DefaultLocal}
	known := Decision{Menu: MenuKnown, Default: DefaultLocal}
	offerConfirm := Decision{Menu: MenuKnown, Default: DefaultLocal, OfferInstall: true, ConfirmInstall: true}
	offerInstall := Decision{Menu: MenuKnown, Default: DefaultInstall, OfferInstall: true}
	expire := Decision{Menu: MenuKnown, Default: DefaultLocal, OfferInstall: true, ConfirmInstall: true, Expire: true}

	tests := []struct {
		name string
		m    *Machine
		err  error
		want Decision
	}{
		{"network error", nil, errors.New("dial tcp 192.0.2.1: timeout"), restricted},
		{"network error with machine", machine(withInstaller, StateIdle, true, 0), errors.New("boom"), restricted},
		{"not found (nil)", nil, nil, restricted},
		{"not found (error)", nil, ErrNotFound, restricted},
		{"ambiguous", nil, fmt.Errorf("lookup: %w", ErrAmbiguous), restricted},
		{"pending, no platform", machine(nil, StatePendingApproval, false, 0), nil, restricted},
		{"pending, platform, mark on", machine(withInstaller, StatePendingApproval, true, 0), nil, restricted},
		{"unknown state", machine(withInstaller, State("bogus"), true, 0), nil, restricted},

		{"no platform, mark off", machine(nil, StateIdle, false, 0), nil, known},
		{"no platform, mark on", machine(nil, StateIdle, true, 0), nil, known},
		{"empty installer, mark off", machine(noInstaller, StateIdle, false, 0), nil, known},
		{"empty installer, mark on", machine(noInstaller, StateFailed, true, 0), nil, known},

		{"unset, mark off", machine(withInstaller, StateUnset, false, 0), nil, offerConfirm},
		{"idle, mark off", machine(withInstaller, StateIdle, false, 0), nil, offerConfirm},
		{"failed, mark off", machine(withInstaller, StateFailed, false, 0), nil, offerConfirm},
		{"unset, mark on", machine(withInstaller, StateUnset, true, 0), nil, offerInstall},
		{"idle, mark on", machine(withInstaller, StateIdle, true, 0), nil, offerInstall},
		{"failed, mark on", machine(withInstaller, StateFailed, true, 0), nil, offerInstall},

		{"in progress 1h", machine(withInstaller, StateInProgress, true, time.Hour), nil, known},
		{"in progress exactly deadline", machine(withInstaller, StateInProgress, true, deadline), nil, known},
		{"in progress 3h", machine(withInstaller, StateInProgress, true, 3*time.Hour), nil, expire},
		{"in progress 3h, mark off", machine(withInstaller, StateInProgress, false, 3*time.Hour), nil, expire},
		{"in progress 3h, no platform", machine(nil, StateInProgress, true, 3*time.Hour), nil, known},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Decide(tc.m, tc.err, now, deadline)
			if got != tc.want {
				t.Fatalf("Decide = %+v, want %+v", got, tc.want)
			}
		})
	}
}
