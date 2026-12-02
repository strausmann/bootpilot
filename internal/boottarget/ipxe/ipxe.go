// SPDX-License-Identifier: AGPL-3.0-or-later

// Package ipxe renders Bootpilot answers as iPXE scripts.
//
// Every dynamic value passes a check before it reaches a template:
//   - Titles and notice lines are cleaned by an allowlist; characters outside it are dropped.
//     Dropping is safe for text that is only displayed.
//   - URLs are parsed with net/url, rebuilt from the parsed value and then checked against an
//     allowlist. A URL that fails makes the offer disappear (menu) or the render fail (install).
//   - iPXE joins commands with && and ||, so neither & nor | is allowed in any text that is not a
//     URL; in a URL only a single & between query parameters is.
//   - The kernel command line is not cleaned but checked, and rejected as a whole: a command
//     line with a character silently removed would start an installation that differs from the
//     one that was asked for.
//
// A render that fails writes nothing.
package ipxe

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

// ErrInvalid is wrapped by every error that rejects a script or an install specification.
var ErrInvalid = errors.New("invalid ipxe input")

// Target is the iPXE boot target.
type Target struct{}

// New returns the iPXE boot target.
func New() *Target { return &Target{} }

// Platform returns "ipxe".
func (*Target) Platform() string { return "ipxe" }

const (
	titleAllowed   = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789 ._:/-"
	noticeAllowed  = titleAllowed + "=?"
	cmdlineAllowed = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789 ._:/=,;?@-"
	urlAllowed     = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._~:/?&=%@,;+-[]"
)

// clean keeps only the allowed characters. Everything else, including every control character,
// is dropped.
func clean(s, allowed string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(allowed, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// checkedURL parses raw with net/url and returns the rebuilt form. Only http and https with a
// host are accepted, and the rebuilt text may only contain the URL allowlist (no $, no space,
// no fragment).
func checkedURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("%w: not an http(s) URL", ErrInvalid)
	}
	s := u.String()
	// iPXE reads && as an operator between commands; one & between query parameters is fine.
	if strings.Trim(s, urlAllowed) != "" || strings.Contains(s, "&&") {
		return "", fmt.Errorf("%w: URL has characters outside the allowlist", ErrInvalid)
	}
	return s, nil
}

// checkedCmdline returns s unchanged or an error. Spaces are allowed only between parameters.
func checkedCmdline(s string) (string, error) {
	if strings.Trim(s, cmdlineAllowed) != "" || s != strings.TrimSpace(s) || strings.Contains(s, "  ") {
		return "", fmt.Errorf("%w: kernel command line has characters outside the allowlist", ErrInvalid)
	}
	// A semicolon is only needed inside a parameter (ds=nocloud;s=...). Next to a space it
	// would look like a command separator to anyone reading the script.
	for i := 0; i < len(s); i++ {
		if s[i] == ';' && (i == 0 || i == len(s)-1 || s[i-1] == ' ' || s[i+1] == ' ') {
			return "", fmt.Errorf("%w: semicolon outside a parameter", ErrInvalid)
		}
	}
	return s, nil
}

type menuData struct {
	Title, MAC, InstallURL, Default, Exit string
	TimeoutMS                             int64
	Install, Confirm                      bool
}

func exitStatement(lb core.LocalBoot) (string, error) {
	switch lb {
	case core.LocalExit0:
		return "0", nil
	case core.LocalExit1:
		return "1", nil
	}
	return "", fmt.Errorf("%w: unknown local boot %q", ErrInvalid, lb)
}

// newMenuData validates s and builds the template input. forceLocal makes the local entry the
// default whatever s asks for.
func newMenuData(s provider.BootScript, forceLocal bool) (menuData, error) {
	exit, err := exitStatement(s.LocalBoot)
	if err != nil {
		return menuData{}, err
	}
	if s.Menu != core.MenuKnown && s.Menu != core.MenuRestricted {
		return menuData{}, fmt.Errorf("%w: unknown menu %q", ErrInvalid, s.Menu)
	}
	ms := s.Timeout.Milliseconds()
	if ms < 1 || s.Timeout > 24*time.Hour {
		return menuData{}, fmt.Errorf("%w: timeout %v out of range", ErrInvalid, s.Timeout)
	}
	d := menuData{
		Title:     clean(s.Title, titleAllowed),
		MAC:       s.MAC.String(),
		Exit:      exit,
		TimeoutMS: ms,
		Default:   string(core.DefaultLocal),
	}
	if s.Menu == core.MenuRestricted || !s.OfferInstall {
		return d, nil
	}
	if u, err := checkedURL(s.InstallURL); err == nil {
		d.Install, d.InstallURL, d.Confirm = true, u, s.ConfirmInstall
		if s.Default == core.DefaultInstall && !forceLocal {
			d.Default = string(core.DefaultInstall)
		}
	}
	return d, nil
}

func renderMenu(b *bytes.Buffer, s provider.BootScript, header, forceLocal bool) error {
	d, err := newMenuData(s, forceLocal)
	if err != nil {
		return err
	}
	if header {
		if err := headerTmpl.Execute(b, d); err != nil {
			return err
		}
	} else if _, err := fmt.Fprintf(b, "echo Bootpilot - %s\n", d.Title); err != nil {
		return err
	}
	if s.Menu == core.MenuRestricted {
		return restrictedTmpl.Execute(b, d)
	}
	return knownTmpl.Execute(b, d)
}

// Render writes the boot menu for s.
func (*Target) Render(w io.Writer, s provider.BootScript) error {
	var b bytes.Buffer
	if err := renderMenu(&b, s, true, false); err != nil {
		return err
	}
	_, err := w.Write(b.Bytes())
	return err
}

type installData struct {
	Notice               []string
	Kernel, Initrd, Shim string
}

// RenderInstall writes the install answer for s. When the installation cannot start (a load
// fails, or the boot returns), the script continues with the menu of fallback, whose default is
// forced to the local boot so that a failing installation cannot loop.
func (*Target) RenderInstall(w io.Writer, s provider.InstallSpec, fallback provider.BootScript) error {
	var d installData
	for _, n := range s.Notice {
		// A leading - would be read by echo as an option, and an unknown option aborts the script.
		d.Notice = append(d.Notice, strings.TrimLeft(clean(n, noticeAllowed), "- "))
	}
	for _, f := range []struct {
		raw string
		dst *string
	}{{s.KernelURL, &d.Kernel}, {s.InitrdURL, &d.Initrd}, {s.ShimURL, &d.Shim}} {
		u, err := checkedURL(f.raw)
		if err != nil {
			return err
		}
		*f.dst = u
	}
	cmdline, err := checkedCmdline(s.Cmdline)
	if err != nil {
		return err
	}
	if cmdline != "" {
		d.Kernel += " " + cmdline
	}
	var b bytes.Buffer
	if err := installTmpl.Execute(&b, d); err != nil {
		return err
	}
	if err := renderMenu(&b, fallback, false, true); err != nil {
		return err
	}
	_, err = w.Write(b.Bytes())
	return err
}
