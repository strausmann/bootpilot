// SPDX-License-Identifier: AGPL-3.0-or-later

package broker

import (
	"context"
	"errors"
	"fmt"

	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

// Sweep ends every installation that is past the deadline and returns how many it ended. It
// keeps going after a failure and returns the failures joined.
func (s *Service) Sweep(ctx context.Context) (expired int, err error) {
	list, err := s.listInProgress(ctx)
	if err != nil {
		return 0, fmt.Errorf("broker: list installations: %w", err)
	}
	var errs []error
	for _, m := range list {
		if !s.stale(m, s.now()) {
			continue
		}
		ok, err := s.expireListed(ctx, m)
		if err != nil {
			errs = append(errs, err)
		}
		if ok {
			expired++
		}
	}
	return expired, errors.Join(errs...)
}

func (s *Service) listInProgress(ctx context.Context) ([]core.Machine, error) {
	ctx, cancel := context.WithTimeout(ctx, s.lookupTimeout)
	defer cancel()
	return s.inv.ListInProgress(ctx)
}

// expireListed ends one installation under the lock of its machine. The inventory cannot be
// asked for a machine by object (a machine does not carry its MAC), so the list is read again
// under the lock and the entry must still be there with the same start time and still be stale;
// otherwise a report that arrived meanwhile would be overwritten.
func (s *Service) expireListed(ctx context.Context, listed core.Machine) (bool, error) {
	unlock := s.locks.Lock(refKey(listed.Ref))
	defer unlock()
	again, err := s.listInProgress(ctx)
	if err != nil {
		return false, fmt.Errorf("broker: re-read installations: %w", err)
	}
	for _, m := range again {
		if m.Ref != listed.Ref || !m.StateSince.Equal(listed.StateSince) || !s.stale(m, s.now()) {
			continue
		}
		if err := s.setState(ctx, m.Ref, core.StateChange{State: core.StateFailed, ClearReinstall: true}); err != nil {
			return false, fmt.Errorf("broker: expire %s %d: %w", m.Ref.Kind, m.Ref.ID, err)
		}
		s.journal(ctx, m.Ref, provider.LevelWarning, "Installation did not report back within "+s.deadline.String()+"; state set to failed.")
		return true, nil
	}
	return false, nil
}
