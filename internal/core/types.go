// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"errors"
	"net"
	"time"
)

// State is the install state of a machine as kept in the inventory.
type State string

// The states a machine can be in. The empty state means the inventory carries no value yet.
const (
	StateUnset           State = ""
	StatePendingApproval State = "pending_approval"
	StateIdle            State = "idle"
	StateInProgress      State = "in_progress"
	StateFailed          State = "failed"
)

// Kind tells a physical device from a virtual machine in the inventory.
type Kind string

// The inventory object kinds.
const (
	KindDevice Kind = "device"
	KindVM     Kind = "vm"
)

// MachineRef addresses one inventory object.
type MachineRef struct {
	Kind Kind
	ID   int64
}

// Identity is what a booting client tells about itself. Values are cleaned at the HTTP
// boundary, not here.
type Identity struct {
	MAC          net.HardwareAddr
	Manufacturer string
	Product      string
}

// PlatformInfo describes the operating system a machine is assigned to. An empty Installer
// means "no installation offered".
type PlatformInfo struct {
	Slug      string
	Name      string
	Installer string
	AssetsDir string
	ISOName   string
}

// RoleInfo describes the role of a machine; OnboardingTemplate is the id of the onboarding
// job template, zero for none.
type RoleInfo struct {
	Slug               string
	OnboardingTemplate int64
}

// Machine is a known inventory object as the decision needs it.
type Machine struct {
	Ref        MachineRef
	Name       string
	Platform   *PlatformInfo
	Role       *RoleInfo
	Reinstall  bool
	State      State
	StateSince time.Time
}

// StateChange is a request to change the state of a machine. A zero Since leaves the stored
// "since" value unchanged.
type StateChange struct {
	State          State
	Since          time.Time
	ClearReinstall bool
}

// Errors returned by inventory and callback code. Compare with errors.Is.
var (
	ErrNotFound  = errors.New("machine not found")
	ErrAmbiguous = errors.New("machine identity is ambiguous")
	ErrForbidden = errors.New("not permitted")
	ErrBadToken  = errors.New("invalid callback token")
)

// LocalBoot names the iPXE exit used to hand over to the local disk.
type LocalBoot string

// The two local boot variants.
const (
	LocalExit0 LocalBoot = "exit0"
	LocalExit1 LocalBoot = "exit1"
)
