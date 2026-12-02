// SPDX-License-Identifier: AGPL-3.0-or-later

// Package callback signs and verifies the token an installing machine presents when it reports
// back. The token binds the report to one MAC and one installation start.
package callback

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net"
	"strconv"
	"time"
)

func mac(key []byte, hw net.HardwareAddr, since time.Time) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(hw.String() + "|" + strconv.FormatInt(since.Unix(), 10)))
	return h.Sum(nil)
}

// Sign returns the token for a machine and the start of its installation: HMAC-SHA256 over the
// MAC and the Unix seconds, base64url without padding.
func Sign(key []byte, hw net.HardwareAddr, since time.Time) string {
	return base64.RawURLEncoding.EncodeToString(mac(key, hw, since))
}

// Verify reports whether token is the token Sign returns for the same inputs. The comparison
// takes the same time whatever the input.
func Verify(key []byte, hw net.HardwareAddr, since time.Time, token string) bool {
	got, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return false
	}
	return hmac.Equal(got, mac(key, hw, since))
}
