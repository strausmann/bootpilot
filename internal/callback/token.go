// SPDX-License-Identifier: AGPL-3.0-or-later

// Package callback signs and verifies the token an installing machine presents when it reports
// back. The token binds the report to one MAC and one installation start.
package callback

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"strconv"
	"time"
)

// ErrEmptyKey is returned by Sign for a key without bytes. An empty key is a configuration
// error, not a key. Sign and Verify check only for emptiness: the caller enforces a minimum
// key length (at load time of the configuration).
var ErrEmptyKey = errors.New("callback key is empty")

func macSum(key []byte, hw net.HardwareAddr, since time.Time) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(hw.String() + "|" + strconv.FormatInt(since.Unix(), 10)))
	return h.Sum(nil)
}

// Sign returns the token for a machine and the start of its installation: HMAC-SHA256 over the
// MAC and the Unix seconds, base64url without padding. An empty key yields ErrEmptyKey.
func Sign(key []byte, hw net.HardwareAddr, since time.Time) (string, error) {
	if len(key) == 0 {
		return "", ErrEmptyKey
	}
	return base64.RawURLEncoding.EncodeToString(macSum(key, hw, since)), nil
}

// Verify reports whether token is the token Sign returns for the same inputs. The comparison
// takes the same time whatever the input. An empty key never verifies, and only the canonical
// encoding is accepted (no non-zero padding bits in the last character).
func Verify(key []byte, hw net.HardwareAddr, since time.Time, token string) bool {
	if len(key) == 0 {
		return false
	}
	got, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil {
		return false
	}
	return hmac.Equal(got, macSum(key, hw, since))
}
