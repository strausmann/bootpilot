// SPDX-License-Identifier: AGPL-3.0-or-later

package callback

import (
	"encoding/base64"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestVerify(t *testing.T) {
	key := []byte("test-key-0123456789")
	mac := net.HardwareAddr{0x02, 0, 0, 0xab, 0xcd, 0xef}
	other := net.HardwareAddr{0x02, 0, 0, 0xab, 0xcd, 0xee}
	since := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	token, _ := Sign(key, mac, since)

	tests := []struct {
		name  string
		key   []byte
		mac   net.HardwareAddr
		since time.Time
		token string
		want  bool
	}{
		{"own token", key, mac, since, token, true},
		{"same instant, other zone", key, mac, since.In(time.FixedZone("x", 7200)), token, true},
		{"sub-second difference ignored", key, mac, since.Add(500 * time.Millisecond), token, true},
		{"other mac", key, other, since, token, false},
		{"other since", key, mac, since.Add(time.Second), token, false},
		{"other key", []byte("another-key-0123456"), mac, since, token, false},
		{"empty token", key, mac, since, "", false},
		{"truncated token", key, mac, since, token[:len(token)-1], false},
		{"first 8 characters only", key, mac, since, token[:8], false},
		{"prefix matches, tail wrong", key, mac, since, token[:8] + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", false},
		{"not base64", key, mac, since, "!!!", false},
		{"last char low bits flipped", key, mac, since, flipLast(token), false},
		{"empty key", nil, mac, since, token, false},
		{"padded variant", key, mac, since, token + "=", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Verify(tc.key, tc.mac, tc.since, tc.token); got != tc.want {
				t.Fatalf("Verify = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSign(t *testing.T) {
	key := []byte("test-key-0123456789")
	mac := net.HardwareAddr{0x02, 0, 0, 0xab, 0xcd, 0xef}
	since := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	a, _ := Sign(key, mac, since)
	b, _ := Sign(key, mac, since)
	if a != b {
		t.Fatalf("Sign is not deterministic: %q vs %q", a, b)
	}
	if len(a) != 43 { // 32 bytes, base64url without padding
		t.Fatalf("token length = %d, want 43", len(a))
	}
}

// flipLast changes the low bits of the last character to another valid base64url character that
// decodes to the same bytes in a lenient decoder (the last character of a 43-character token
// carries 2 unused bits).
func flipLast(tok string) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	i := strings.IndexByte(alphabet, tok[len(tok)-1])
	return tok[:len(tok)-1] + string(alphabet[i^1])
}

func TestSignEmptyKey(t *testing.T) {
	mac := net.HardwareAddr{0x02, 0, 0, 0xab, 0xcd, 0xef}
	tok, err := Sign(nil, mac, time.Unix(0, 0))
	if !errors.Is(err, ErrEmptyKey) || tok != "" {
		t.Fatalf("Sign(nil key) = %q, %v; want empty token and ErrEmptyKey", tok, err)
	}
	if _, err := Sign([]byte{}, mac, time.Unix(0, 0)); !errors.Is(err, ErrEmptyKey) {
		t.Fatalf("Sign(empty key) error = %v, want ErrEmptyKey", err)
	}
}

// A token computed with an empty key (what Sign would have produced before it refused one) must
// not verify: the check is in Verify itself, not only in Sign.
func TestVerifyEmptyKeyRejectsForgedToken(t *testing.T) {
	mac := net.HardwareAddr{0x02, 0, 0, 0xab, 0xcd, 0xef}
	since := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	forged := base64.RawURLEncoding.EncodeToString(macSum(nil, mac, since))
	if Verify(nil, mac, since, forged) {
		t.Fatal("Verify accepted a token made with an empty key")
	}
}
