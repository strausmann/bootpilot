// SPDX-License-Identifier: AGPL-3.0-or-later

// Package ubuntuautoinstall is the installer provider for Ubuntu Server's autoinstall: it
// builds the kernel command line that starts the live installer and the cloud-init NoCloud
// seed (user-data, meta-data, vendor-data) that answers it for one machine.
//
// Everything that ends up in the command line or the seed is checked against an allowlist
// first: host names, SSH keys, the asset directory and image name, the URLs, the MAC and the
// token. A value that fails the check makes the call fail; nothing is escaped into place.
package ubuntuautoinstall

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

// Name is the installer name a platform in the inventory refers to.
const Name = "ubuntu-autoinstall"

// ErrInvalid is wrapped by every error that rejects an input of Prepare or Seed.
var ErrInvalid = errors.New("invalid installer input")

// tokenRe matches what callback.Sign produces (base64url without padding).
var tokenRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// urlRe is the allowlist for every URL the installer places in a command line or a shell
// command: http(s), no userinfo, no query, no fragment, none of & | ; ' " space.
var urlRe = regexp.MustCompile(`^https?://[A-Za-z0-9._:/@,-]+$`)

// Installer implements provider.Installer for Ubuntu autoinstall.
type Installer struct {
	keys []string
}

var _ provider.Installer = (*Installer)(nil)

// New returns an installer that puts keys into root's authorized_keys. Every key must pass
// core.ValidSSHKey and at least one is required: without a key the machine would be
// unreachable after the installation.
func New(keys []string) (*Installer, error) {
	if len(keys) == 0 {
		return nil, errors.New("ubuntu autoinstall: at least one SSH key is required")
	}
	out := make([]string, 0, len(keys))
	for i, k := range keys {
		if !core.ValidSSHKey(k) {
			return nil, fmt.Errorf("ubuntu autoinstall: SSH key %d is not a valid single-line public key", i+1)
		}
		out = append(out, k)
	}
	return &Installer{keys: out}, nil
}

// Name returns "ubuntu-autoinstall".
func (*Installer) Name() string { return Name }

// checked is a machine and environment that passed validation, reduced to plain strings.
type checked struct {
	hostname, platform string
	assets, seed, rep  string
	dir, iso           string
	mac, token         string
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// checkURL returns u without a trailing slash, or an error naming what.
func checkURL(what string, u *url.URL) (string, error) {
	if u == nil {
		return "", invalid("%s is missing", what)
	}
	s := strings.TrimRight(u.String(), "/")
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !urlRe.MatchString(s) {
		return "", invalid("%s is not a plain http(s) URL", what)
	}
	return s, nil
}

func check(m core.Machine, token string, env provider.InstallEnv) (checked, error) {
	var c checked
	if m.Platform == nil {
		return c, invalid("machine has no platform")
	}
	if m.Ref.Kind != core.KindDevice && m.Ref.Kind != core.KindVM {
		return c, invalid("machine kind is unknown")
	}
	if !core.ValidHostname(m.Name) {
		return c, invalid("machine name is not a valid host name")
	}
	if !core.ValidAssetsDir(m.Platform.AssetsDir) {
		return c, invalid("assets directory is not valid")
	}
	if !core.ValidISOName(m.Platform.ISOName) {
		return c, invalid("ISO name is not valid")
	}
	if !tokenRe.MatchString(token) {
		return c, invalid("token is not valid")
	}
	if len(env.MAC) != 6 {
		return c, invalid("MAC is not a 48-bit address")
	}
	var err error
	if c.assets, err = checkURL("assets URL", env.AssetsURL); err != nil {
		return c, err
	}
	if c.seed, err = checkURL("seed base URL", env.SeedBase); err != nil {
		return c, err
	}
	if c.rep, err = checkURL("report URL", env.ReportURL); err != nil {
		return c, err
	}
	c.hostname, c.platform = m.Name, core.CleanLabel(m.Platform.Name)
	c.dir, c.iso = m.Platform.AssetsDir, m.Platform.ISOName
	c.mac, c.token = env.MAC.String(), token
	return c, nil
}

// Prepare returns the boot instruction for machine m. The notice names host and platform and
// never the token.
func (*Installer) Prepare(_ context.Context, m core.Machine, token string, env provider.InstallEnv) (provider.InstallSpec, error) {
	c, err := check(m, token, env)
	if err != nil {
		return provider.InstallSpec{}, err
	}
	base := c.assets + "/" + c.dir
	return provider.InstallSpec{
		Notice:    []string{fmt.Sprintf("Ubuntu autoinstall for %s - %s.", c.hostname, c.platform)},
		KernelURL: base + "/vmlinuz",
		InitrdURL: base + "/initrd",
		ShimURL:   base + "/bootx64.efi",
		Cmdline: "initrd=initrd root=/dev/ram0 ramdisk_size=4194304 ip=dhcp url=" + base + "/" + c.iso +
			" cloud-config-url=/dev/null autoinstall ds=nocloud;s=" + c.seed + "/" + c.mac + "/" + c.token + "/",
	}, nil
}
