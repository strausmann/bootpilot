// SPDX-License-Identifier: AGPL-3.0-or-later

package broker

import (
	"context"
	"net"

	"github.com/strausmann/bootpilot/internal/callback"
	"github.com/strausmann/bootpilot/internal/core"
)

// Seed returns one answer file for the installation of the machine with the given MAC. It
// reads only. Every way to be refused returns core.ErrNotFound, so a caller cannot tell an
// unknown machine from a wrong token, a finished installation or an unknown file.
//
// The token is bound to the start time of the installation, which does not change when it
// ends; so the token alone cannot tell a running installation from a finished one. The state
// and the deadline decide that.
func (s *Service) Seed(ctx context.Context, mac net.HardwareAddr, token, file string) ([]byte, error) {
	if !validMAC(mac) {
		return nil, core.ErrNotFound
	}
	m, err := s.lookup(ctx, core.Identity{MAC: mac})
	if err != nil {
		return nil, core.ErrNotFound
	}
	if m.State != core.StateInProgress || s.now().Sub(m.StateSince) > s.deadline {
		return nil, core.ErrNotFound
	}
	if !callback.Verify(s.key, mac, m.StateSince, token) {
		return nil, core.ErrNotFound
	}
	inst, ok := s.installerFor(m)
	if !ok {
		return nil, core.ErrNotFound
	}
	b, err := inst.Seed(ctx, m, token, s.env(mac), file)
	if err != nil {
		return nil, core.ErrNotFound
	}
	return b, nil
}
