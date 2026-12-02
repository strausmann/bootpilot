// SPDX-License-Identifier: AGPL-3.0-or-later

package broker

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/strausmann/bootpilot/internal/callback"
	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

// Report takes the report of an installing machine.
//
// core.ErrBadToken is returned for every refusal that the caller could probe with: an unknown
// machine, a wrong or outdated token, and a machine that is not in progress. An inventory
// failure is returned as such, so the machine can retry.
//
// A terminal event (success, failure) writes the state first; if that fails, the error is
// returned and no reporter runs, so the machine's retry finds the state still in progress. Once
// the state is written the outcome is final: the reporters and the journal run detached from the
// request (a client that hangs up must not lose the onboarding), and their failures never change
// the return value.
func (s *Service) Report(ctx context.Context, mac net.HardwareAddr, token string, r provider.Result) error {
	if !validMAC(mac) {
		return core.ErrBadToken
	}
	id := core.Identity{MAC: mac}
	r.MAC = append(net.HardwareAddr(nil), mac...)
	if r.At.IsZero() {
		r.At = core.Now(s.now())
	}
	first, err := s.lookup(ctx, id)
	if err != nil {
		return s.reportLookupError(err)
	}

	m, err := s.finish(ctx, id, first.Ref, token, r)
	if err != nil {
		return err
	}
	if r.Event == provider.EventStarted {
		s.log.Info("installation started", "mac", mac.String(), "kind", string(m.Ref.Kind), "id", m.Ref.ID)
		return nil
	}

	// The state is final. Nothing below changes the result.
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reportTimeout)
	defer cancel()
	level, text := provider.LevelInfo, "Installation reported success."
	if r.Event == provider.EventFailure {
		level, text = provider.LevelWarning, "Installation reported failure."
	}
	s.journal(dctx, m.Ref, level, text)
	for _, rep := range s.reporters {
		note, rerr := rep.Report(dctx, m, r)
		if rerr != nil {
			s.log.Warn("reporter failed", "reporter", rep.Name(), "mac", mac.String(), "err", rerr)
			s.journal(dctx, m.Ref, provider.LevelWarning,
				"Reporter "+core.CleanLabel(rep.Name())+" failed: "+short(scrub(rerr.Error(), token), maxNote))
			continue
		}
		if note != "" {
			s.journal(dctx, m.Ref, provider.LevelInfo, short(scrub(note, token), maxNote))
		}
	}
	return nil
}

func (s *Service) reportLookupError(err error) error {
	if errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrAmbiguous) {
		return core.ErrBadToken
	}
	return fmt.Errorf("broker: look up machine: %w", err)
}

// finish checks token and state under the lock and, for a terminal event, writes the new state.
// It returns the machine as it was when the report was accepted.
func (s *Service) finish(ctx context.Context, id core.Identity, ref core.MachineRef, token string, r provider.Result) (core.Machine, error) {
	unlock := s.locks.Lock(refKey(ref))
	defer unlock()
	m, err := s.lookup(ctx, id)
	if err != nil {
		return core.Machine{}, s.reportLookupError(err)
	}
	if m.State != core.StateInProgress || !callback.Verify(s.key, id.MAC, m.StateSince, token) {
		return core.Machine{}, core.ErrBadToken
	}
	var next core.State
	switch r.Event {
	case provider.EventStarted:
		return m, nil
	case provider.EventSuccess:
		next = core.StateIdle
	case provider.EventFailure:
		next = core.StateFailed
	default:
		return core.Machine{}, ErrInvalidEvent
	}
	if err := s.setState(ctx, m.Ref, core.StateChange{State: next, ClearReinstall: true}); err != nil {
		return core.Machine{}, fmt.Errorf("broker: record the outcome: %w", err)
	}
	return m, nil
}
