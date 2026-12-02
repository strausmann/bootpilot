// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"encoding/hex"
	"errors"
	"net"
	"regexp"
	"strings"
	"time"
)

// NormalizeMAC parses a 48-bit MAC written with colons, hyphens or no separator. Anything else,
// including 8-byte identifiers, is an error.
func NormalizeMAC(s string) (net.HardwareAddr, error) {
	raw := s
	switch {
	case strings.Contains(s, ":"):
		parts := strings.Split(s, ":")
		if len(parts) != 6 {
			return nil, errors.New("invalid MAC: want 6 groups")
		}
		raw = strings.Join(parts, "")
		for _, p := range parts {
			if len(p) != 2 {
				return nil, errors.New("invalid MAC: want 2 digits per group")
			}
		}
	case strings.Contains(s, "-"):
		parts := strings.Split(s, "-")
		if len(parts) != 6 {
			return nil, errors.New("invalid MAC: want 6 groups")
		}
		raw = strings.Join(parts, "")
		for _, p := range parts {
			if len(p) != 2 {
				return nil, errors.New("invalid MAC: want 2 digits per group")
			}
		}
	}
	if len(raw) != 12 {
		return nil, errors.New("invalid MAC: want 12 hex digits")
	}
	b, err := hex.DecodeString(raw)
	if err != nil {
		return nil, errors.New("invalid MAC: not hexadecimal")
	}
	return net.HardwareAddr(b), nil
}

const maxLabelLen = 64

// CleanLabel reduces a manufacturer or product string from the client to [A-Za-z0-9 ._()-],
// trims surrounding spaces, keeps at most 64 characters and trims again.
func CleanLabel(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == ' ', r == '.', r == '_', r == '(', r == ')', r == '-':
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if len(out) > maxLabelLen {
		out = out[:maxLabelLen]
	}
	return strings.TrimSpace(out)
}

// Now returns t in UTC, truncated to whole seconds.
func Now(t time.Time) time.Time {
	return t.UTC().Truncate(time.Second)
}

var (
	hostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	sshKeyRe   = regexp.MustCompile(`^ssh-(ed25519|rsa) [A-Za-z0-9+/=]+( [A-Za-z0-9._@:-]{0,64})?$`)
	assetsRe   = regexp.MustCompile(`^[a-z0-9]+(/[a-z0-9-]+)*$`)
	isoNameRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,95}$`)
)

// ValidHostname reports whether s is a safe host name for the answer file. The words that
// Ansible treats as group names ("all", "ungrouped") are refused.
func ValidHostname(s string) bool {
	if s == "all" || s == "ungrouped" {
		return false
	}
	return hostnameRe.MatchString(s)
}

// ValidSSHKey reports whether s is a single-line public key. This is the only allowlist for keys
// that end up in an answer file.
func ValidSSHKey(s string) bool {
	return sshKeyRe.MatchString(s)
}

// ValidAssetsDir reports whether s is a relative directory below the assets root: lowercase
// path segments, no dot segments, no empty segments, at most 64 characters.
func ValidAssetsDir(s string) bool {
	return len(s) <= 64 && assetsRe.MatchString(s)
}

// ValidISOName reports whether s is a plain file name for an installer image: it starts with a
// letter or digit (no dot files, no leading hyphen) and contains no "..". This is stricter than
// the plan expression on purpose.
func ValidISOName(s string) bool {
	return isoNameRe.MatchString(s) && !strings.Contains(s, "..")
}
