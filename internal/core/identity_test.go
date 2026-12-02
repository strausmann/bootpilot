// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"strings"
	"testing"
	"time"
)

func TestNormalizeMAC(t *testing.T) {
	const want = "02:00:00:ab:cd:ef"
	tests := []struct {
		name string
		in   string
		ok   bool
	}{
		{"colon upper", "02:00:00:AB:CD:EF", true},
		{"hyphen lower", "02-00-00-ab-cd-ef", true},
		{"bare", "020000abcdef", true},
		{"eui-64", "02:00:00:ff:fe:ab:cd:ef", false},
		{"empty", "", false},
		{"not hex", "zz:00:00:ab:cd:ef", false},
		{"bare not hex", "02000zabcdef", false},
		{"short group", "2:00:00:ab:cd:ef", false},
		{"hyphen short group", "2-00-00-ab-cd-ef", false},
		{"too few groups", "02:00:00:ab:cd", false},
		{"too few hyphen groups", "02-00-00-ab-cd", false},
		{"bare too short", "020000abcd", false},
		{"mixed separators", "02:00-00:ab:cd:ef", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeMAC(tc.in)
			if (err == nil) != tc.ok {
				t.Fatalf("NormalizeMAC(%q) error = %v, want ok=%v", tc.in, err, tc.ok)
			}
			if tc.ok && got.String() != want {
				t.Fatalf("NormalizeMAC(%q) = %s, want %s", tc.in, got, want)
			}
		})
	}
}

func TestCleanLabel(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain", "Dell Inc.", "Dell Inc."},
		{"dollar and newline", "Opti$Plex\n", "OptiPlex"},
		{"keeps punctuation set", "A_b-c (d) 1.0", "A_b-c (d) 1.0"},
		{"strips unicode", "Büro", "Bro"},
		{"trims", "  x  ", "x"},
		{"empty", "", ""},
		{"leading spaces, then truncates", "  " + strings.Repeat("a", 64), strings.Repeat("a", 64)},
		{"trailing space after cut", strings.Repeat("a", 63) + " b", strings.Repeat("a", 63)},
		{"truncates", strings.Repeat("a", 70), strings.Repeat("a", 64)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CleanLabel(tc.in); got != tc.want {
				t.Fatalf("CleanLabel(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestNow(t *testing.T) {
	in := time.Date(2026, 1, 2, 12, 0, 0, 987654321, time.FixedZone("x", 2*3600))
	want := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	got := Now(in)
	if !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("Now = %v, want %v in UTC", got, want)
	}
}

func TestValidHostname(t *testing.T) {
	tests := []struct {
		in string
		ok bool
	}{
		{"node-test-01", true},
		{"a", true},
		{strings.Repeat("a", 63), true},
		{"", false},
		{strings.Repeat("a", 64), false},
		{"Node", false},
		{"a_b", false},
		{"-a", false},
		{"a-", false},
		{"a\nb", false},
		{"a\n", false},
		{"a: b", false},
		{"a,b", false},
		{"*", false},
		{"all", false},
		{"ungrouped", false},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			if got := ValidHostname(tc.in); got != tc.ok {
				t.Fatalf("ValidHostname(%q) = %v, want %v", tc.in, got, tc.ok)
			}
		})
	}
}

func TestValidSSHKey(t *testing.T) {
	const body = "AAAAC3NzaC1lZDI1NTE5AAAAIEXAMPLEEXAMPLEEXAMPLEEXAMPLEEXAMPLEEXAMPL"
	tests := []struct {
		name, in string
		ok       bool
	}{
		{"ed25519", "ssh-ed25519 " + body, true},
		{"ed25519 comment", "ssh-ed25519 " + body + " ops@example.invalid", true},
		{"rsa", "ssh-rsa " + body + "==", true},
		{"newline", "ssh-ed25519 " + body + "\n", false},
		{"embedded newline", "ssh-ed25519 AAAA\n - evil", false},
		{"missing type", body, false},
		{"unknown type", "ssh-dss " + body, false},
		{"empty", "", false},
		{"comment with space", "ssh-ed25519 " + body + " a b", false},
		{"comment too long", "ssh-ed25519 " + body + " " + strings.Repeat("a", 65), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ValidSSHKey(tc.in); got != tc.ok {
				t.Fatalf("ValidSSHKey(%q) = %v, want %v", tc.in, got, tc.ok)
			}
		})
	}
}

func TestValidAssetsDir(t *testing.T) {
	tests := []struct {
		in string
		ok bool
	}{
		{"ubuntu/2604", true},
		{"ubuntu", true},
		{"ubuntu/24-04/server", true},
		{"ubuntu/../x", false},
		{"..", false},
		{"../x", false},
		{"a//b", false},
		{"/a", false},
		{"a/", false},
		{"a b", false},
		{"a\nb", false},
		{"", false},
		{"Ubuntu", false},
		{"a/b.c", false},
		{strings.Repeat("a", 65), false},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			if got := ValidAssetsDir(tc.in); got != tc.ok {
				t.Fatalf("ValidAssetsDir(%q) = %v, want %v", tc.in, got, tc.ok)
			}
		})
	}
}

func TestValidISOName(t *testing.T) {
	tests := []struct {
		in string
		ok bool
	}{
		{"ubuntu-26.04-live-server-amd64.iso", true},
		{"a_b.iso", true},
		{".", false},
		{"-x.iso", false},
		{".hidden.iso", false},
		{"a..iso", false},
		{"..", false},
		{"a b.iso", false},
		{"a\n.iso", false},
		{"a/b.iso", false},
		{"", false},
		{strings.Repeat("a", 97), false},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			if got := ValidISOName(tc.in); got != tc.ok {
				t.Fatalf("ValidISOName(%q) = %v, want %v", tc.in, got, tc.ok)
			}
		})
	}
}
