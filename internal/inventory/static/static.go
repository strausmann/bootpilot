// SPDX-License-Identifier: AGPL-3.0-or-later

// Package static is an inventory read from a JSON file. It exists for tests, for trying
// Bootpilot without NetBox and for very small setups. Changes (state, reinstall flag) live in
// memory only and are lost when the process ends; the file is never written.
package static

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

type fileFormat struct {
	Machines []fileMachine `json:"machines"`
}

type fileMachine struct {
	Kind       core.Kind     `json:"kind"`
	ID         int64         `json:"id"`
	Name       string        `json:"name"`
	MACs       []string      `json:"macs"`
	Platform   *filePlatform `json:"platform"`
	Role       *fileRole     `json:"role"`
	Reinstall  bool          `json:"reinstall"`
	State      core.State    `json:"state"`
	StateSince string        `json:"state_since"`
}

type filePlatform struct {
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	Installer string `json:"installer"`
	AssetsDir string `json:"assets_dir"`
	ISOName   string `json:"iso_name"`
}

type fileRole struct {
	Slug               string `json:"slug"`
	OnboardingTemplate int64  `json:"onboarding_template"`
}

type entry struct {
	m    core.Machine
	macs []net.HardwareAddr
}

// Inventory is the in-memory inventory. It is safe for concurrent use.
type Inventory struct {
	mu      sync.Mutex
	entries []*entry
	logger  *slog.Logger
}

// Load reads the inventory file. The format is {"machines":[{"kind","id","name","macs",
// "platform","role","reinstall","state","state_since"}]}; see examples/static-inventory.json.
// A MAC may appear on more than one machine: Lookup then reports core.ErrAmbiguous, the same as
// the NetBox inventory does.
func Load(path string) (*Inventory, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("static inventory: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var f fileFormat
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("static inventory: parse: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("static inventory: trailing data after the JSON document")
	}
	inv := &Inventory{logger: slog.Default()}
	seen := map[core.MachineRef]bool{}
	for i, fm := range f.Machines {
		e, err := fm.toEntry()
		if err != nil {
			return nil, fmt.Errorf("static inventory: machine %d: %w", i, err)
		}
		if seen[e.m.Ref] {
			return nil, fmt.Errorf("static inventory: machine %d: duplicate %s %d", i, e.m.Ref.Kind, e.m.Ref.ID)
		}
		seen[e.m.Ref] = true
		inv.entries = append(inv.entries, e)
	}
	return inv, nil
}

func (fm fileMachine) toEntry() (*entry, error) {
	if fm.Kind != core.KindDevice && fm.Kind != core.KindVM {
		return nil, errors.New("kind must be device or vm")
	}
	if fm.ID <= 0 {
		return nil, errors.New("id must be positive")
	}
	if fm.Name == "" {
		return nil, errors.New("name is empty")
	}
	e := &entry{m: core.Machine{
		Ref:       core.MachineRef{Kind: fm.Kind, ID: fm.ID},
		Name:      fm.Name,
		Reinstall: fm.Reinstall,
		State:     fm.State,
	}}
	for _, s := range fm.MACs {
		hw, err := core.NormalizeMAC(s)
		if err != nil {
			return nil, fmt.Errorf("mac: %w", err)
		}
		e.macs = append(e.macs, hw)
	}
	switch fm.State {
	case core.StateUnset, core.StatePendingApproval, core.StateIdle, core.StateInProgress, core.StateFailed:
	default:
		return nil, fmt.Errorf("unknown state %q", fm.State)
	}
	if fm.StateSince != "" {
		t, err := time.Parse(time.RFC3339, fm.StateSince)
		if err != nil {
			return nil, fmt.Errorf("state_since: %w", err)
		}
		e.m.StateSince = core.Now(t)
	}
	if p := fm.Platform; p != nil {
		if p.AssetsDir != "" && !core.ValidAssetsDir(p.AssetsDir) {
			return nil, errors.New("platform assets_dir is not a safe relative directory")
		}
		if p.ISOName != "" && !core.ValidISOName(p.ISOName) {
			return nil, errors.New("platform iso_name is not a plain file name")
		}
		e.m.Platform = &core.PlatformInfo{Slug: p.Slug, Name: p.Name, Installer: p.Installer, AssetsDir: p.AssetsDir, ISOName: p.ISOName}
	}
	if r := fm.Role; r != nil {
		e.m.Role = &core.RoleInfo{Slug: r.Slug, OnboardingTemplate: r.OnboardingTemplate}
	}
	return e, nil
}

// WithLogger sets the logger Journal writes to (the default logger otherwise) and returns the
// inventory.
func (inv *Inventory) WithLogger(l *slog.Logger) *Inventory {
	inv.mu.Lock()
	defer inv.mu.Unlock()
	inv.logger = l
	return inv
}

// snapshot returns a copy of m that shares no pointer with the stored entry.
func snapshot(m core.Machine) core.Machine {
	if m.Platform != nil {
		p := *m.Platform
		m.Platform = &p
	}
	if m.Role != nil {
		r := *m.Role
		m.Role = &r
	}
	return m
}

func (inv *Inventory) find(ref core.MachineRef) *entry {
	for _, e := range inv.entries {
		if e.m.Ref == ref {
			return e
		}
	}
	return nil
}

// Lookup implements provider.Inventory.
func (inv *Inventory) Lookup(ctx context.Context, id core.Identity) (core.Machine, error) {
	if err := ctx.Err(); err != nil {
		return core.Machine{}, err
	}
	inv.mu.Lock()
	defer inv.mu.Unlock()
	var hit *entry
	for _, e := range inv.entries {
		for _, hw := range e.macs {
			if len(id.MAC) > 0 && bytes.Equal(hw, id.MAC) {
				if hit != nil {
					return core.Machine{}, core.ErrAmbiguous
				}
				hit = e
				break
			}
		}
	}
	if hit == nil {
		return core.Machine{}, core.ErrNotFound
	}
	return snapshot(hit.m), nil
}

// SetState implements provider.Inventory.
func (inv *Inventory) SetState(ctx context.Context, ref core.MachineRef, ch core.StateChange) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	inv.mu.Lock()
	defer inv.mu.Unlock()
	e := inv.find(ref)
	if e == nil {
		return core.ErrNotFound
	}
	e.m.State = ch.State
	if !ch.Since.IsZero() {
		e.m.StateSince = core.Now(ch.Since)
	}
	if ch.ClearReinstall {
		e.m.Reinstall = false
	}
	return nil
}

// ListInProgress implements provider.Inventory. The result is ordered by kind, then id.
func (inv *Inventory) ListInProgress(ctx context.Context) ([]core.Machine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	inv.mu.Lock()
	defer inv.mu.Unlock()
	var out []core.Machine
	for _, e := range inv.entries {
		if e.m.State == core.StateInProgress {
			out = append(out, snapshot(e.m))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Ref, out[j].Ref
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.ID < b.ID
	})
	return out, nil
}

// Journal implements provider.Inventory. The static inventory has no journal; it writes the note
// to the log, once per object. An unknown object fails the whole call before anything is logged.
func (inv *Inventory) Journal(ctx context.Context, refs []core.MachineRef, level, note string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var lvl slog.Level
	switch level {
	case provider.LevelInfo:
		lvl = slog.LevelInfo
	case provider.LevelWarning:
		lvl = slog.LevelWarn
	default:
		return provider.ErrInvalidLevel
	}
	inv.mu.Lock()
	defer inv.mu.Unlock()
	names := make([]string, len(refs))
	for i, ref := range refs {
		e := inv.find(ref)
		if e == nil {
			return core.ErrNotFound
		}
		names[i] = e.m.Name
	}
	for i, ref := range refs {
		inv.logger.Log(ctx, lvl, "inventory journal", "kind", string(ref.Kind), "id", ref.ID, "name", names[i], "note", note)
	}
	return nil
}
