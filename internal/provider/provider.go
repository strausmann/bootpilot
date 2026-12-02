// SPDX-License-Identifier: AGPL-3.0-or-later

// Package provider defines the interfaces between the Bootpilot core and the systems around it:
// the inventory, the boot target (the firmware dialect that answers a booting machine), the
// installer (which operating system is installed and how), and the reporter (who learns about
// the outcome). Implementations live in their own packages and are selected by configuration.
package provider

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"time"

	"github.com/strausmann/bootpilot/internal/core"
)

// Journal levels accepted by Inventory.Journal.
const (
	LevelInfo    = "info"
	LevelWarning = "warning"
)

// ErrInvalidLevel is returned by Inventory.Journal for a level other than LevelInfo or
// LevelWarning.
var ErrInvalidLevel = errors.New("invalid journal level")

// Inventory is the source of truth for machines and their install state.
type Inventory interface {
	// Lookup finds the machine that owns the identity's MAC. It returns core.ErrNotFound for an
	// unknown MAC and core.ErrAmbiguous when the MAC belongs to more than one object.
	Lookup(ctx context.Context, id core.Identity) (core.Machine, error)
	// SetState applies a state change to one object. Unknown objects yield core.ErrNotFound.
	SetState(ctx context.Context, ref core.MachineRef, ch core.StateChange) error
	// ListInProgress returns every machine whose state is core.StateInProgress.
	ListInProgress(ctx context.Context) ([]core.Machine, error)
	// Journal records a note (level LevelInfo or LevelWarning) on the given objects. An
	// inventory without a journal may only log it.
	Journal(ctx context.Context, refs []core.MachineRef, level, note string) error
}

// BootScript is everything a boot target needs to render the menu answer.
type BootScript struct {
	Title          string
	MAC            net.HardwareAddr
	Menu           core.MenuKind
	Default        core.DefaultChoice
	Timeout        time.Duration
	OfferInstall   bool
	ConfirmInstall bool
	InstallURL     string
	LocalBoot      core.LocalBoot
}

// InstallSpec is the boot instruction for one installation: lines for the screen, the files to
// load, and the kernel command line.
type InstallSpec struct {
	Notice                                 []string
	KernelURL, InitrdURL, ShimURL, Cmdline string
}

// BootTarget renders boot scripts in the dialect of one firmware (for example iPXE).
type BootTarget interface {
	Platform() string
	Render(w io.Writer, s BootScript) error
	// RenderInstall renders the install answer; fallback is the menu to return to when the
	// installation cannot start.
	RenderInstall(w io.Writer, s InstallSpec, fallback BootScript) error
}

// InstallEnv carries the addresses an installer puts into what it hands out, and the MAC of the
// installing machine that the seed and report URLs are bound to (core.Machine does not carry it).
type InstallEnv struct {
	AssetsURL, SeedBase, ReportURL *url.URL
	MAC                            net.HardwareAddr
}

// ErrUnknownSeedFile is returned by Installer.Seed for a file name the installer does not serve.
var ErrUnknownSeedFile = errors.New("unknown seed file")

// Installer prepares the installation of one operating system family.
type Installer interface {
	Name() string
	// Prepare returns the boot instruction for machine m. token authenticates the machine's
	// report back to Bootpilot.
	Prepare(ctx context.Context, m core.Machine, token string, env InstallEnv) (InstallSpec, error)
	// Seed returns the content of one answer file for machine m, or ErrUnknownSeedFile.
	Seed(ctx context.Context, m core.Machine, token string, env InstallEnv, file string) ([]byte, error)
}

// The events a machine reports during an installation.
const (
	EventStarted = "started"
	EventSuccess = "success"
	EventFailure = "failure"
)

// Result is one report from an installing machine. Event is one of EventStarted, EventSuccess
// and EventFailure. MAC is the address the report was authenticated for (core.Machine does not
// carry it); reporters that need to name the machine to an outside system use it.
type Result struct {
	Event   string
	Message string
	At      time.Time
	MAC     net.HardwareAddr
}

// Reporter passes a result on to an external system. The returned note is a short text for the
// inventory journal; it may be empty.
type Reporter interface {
	Name() string
	Report(ctx context.Context, m core.Machine, r Result) (note string, err error)
}
