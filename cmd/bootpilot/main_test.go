// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// runCmd calls run with an in-memory environment and returns exit code and both streams.
func runCmd(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	getenv := func(key string) string { return env[key] }
	code := run(args, getenv, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// listenPort returns the TCP port of a test server as the BOOTPILOT_LISTEN value.
func listenPort(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split server address: %v", err)
	}
	return ":" + port
}

// freePort returns a TCP port on which nothing listens.
func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split address: %v", err)
	}
	return port
}

func TestRunVersion(t *testing.T) {
	code, stdout, stderr := runCmd(t, nil, "version")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}
	first, _, _ := strings.Cut(stdout, "\n")
	if want := "bootpilot " + version + " " + commit; first != want {
		t.Errorf("first line = %q, want %q", first, want)
	}
	if !strings.Contains(stdout, "built "+buildDate) {
		t.Errorf("output %q does not carry the build date", stdout)
	}
}

func TestRunHealthcheck(t *testing.T) {
	status := func(code int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/healthz" {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(code)
		}))
	}

	tests := []struct {
		name     string
		listen   func(t *testing.T) string
		wantCode int
	}{
		{"200 is healthy", func(t *testing.T) string {
			srv := status(http.StatusOK)
			t.Cleanup(srv.Close)
			return listenPort(t, srv)
		}, 0},
		{"503 is unhealthy", func(t *testing.T) string {
			srv := status(http.StatusServiceUnavailable)
			t.Cleanup(srv.Close)
			return listenPort(t, srv)
		}, 1},
		{"204 is not 200", func(t *testing.T) string {
			srv := status(http.StatusNoContent)
			t.Cleanup(srv.Close)
			return listenPort(t, srv)
		}, 1},
		{"nothing listens", func(t *testing.T) string { return ":" + freePort(t) }, 1},
		{"unparsable listen address", func(t *testing.T) string { return "not-an-address" }, 1},
		{"non-numeric port", func(t *testing.T) string { return ":http" }, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"BOOTPILOT_LISTEN": tc.listen(t)}
			code, _, stderr := runCmd(t, env, "healthcheck")
			if code != tc.wantCode {
				t.Errorf("exit code = %d, want %d (stderr %q)", code, tc.wantCode, stderr)
			}
			if tc.wantCode != 0 && stderr == "" {
				t.Error("failure must explain itself on stderr")
			}
		})
	}
}

func TestRunHealthcheckTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Answer late, not never: if the client ignored its timeout the test then fails fast with a
		// wrong exit code instead of hanging until the test binary is killed.
		select {
		case <-release:
		case <-time.After(2 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	old := healthcheckTimeout
	healthcheckTimeout = 100 * time.Millisecond
	t.Cleanup(func() { healthcheckTimeout = old })

	start := time.Now()
	code, _, _ := runCmd(t, map[string]string{"BOOTPILOT_LISTEN": listenPort(t, srv)}, "healthcheck")
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if elapsed := time.Since(start); elapsed > 450*time.Millisecond {
		t.Errorf("healthcheck took %v, the timeout did not apply", elapsed)
	}
}

func TestHealthcheckURL(t *testing.T) {
	tests := []struct {
		name    string
		listen  string
		want    string
		wantErr bool
	}{
		{"default when unset", "", "http://127.0.0.1:8080/healthz", false},
		{"port only", ":8081", "http://127.0.0.1:8081/healthz", false},
		{"wildcard host", "0.0.0.0:9000", "http://127.0.0.1:9000/healthz", false},
		{"ipv6 wildcard", "[::]:9001", "http://127.0.0.1:9001/healthz", false},
		{"missing port", "localhost", "", true},
		{"port zero", ":0", "", true},
		{"port out of range", ":" + strconv.Itoa(70000), "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := healthcheckURL(func(string) string { return tc.listen })
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("url = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRunUnknownCommand(t *testing.T) {
	for _, args := range [][]string{{"frobnicate"}, {}} {
		code, stdout, stderr := runCmd(t, nil, args...)
		if code != 2 {
			t.Errorf("args %v: exit code = %d, want 2", args, code)
		}
		if stdout != "" {
			t.Errorf("args %v: usage must go to stderr, stdout was %q", args, stdout)
		}
		if !strings.Contains(stderr, "Usage:") {
			t.Errorf("args %v: stderr %q has no usage text", args, stderr)
		}
	}
}

func TestRunHelp(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		code, stdout, stderr := runCmd(t, nil, arg)
		if code != 0 {
			t.Errorf("%s: exit code = %d, want 0", arg, code)
		}
		if !strings.Contains(stdout, "Usage:") || stderr != "" {
			t.Errorf("%s: usage must be on stdout only (stdout %q, stderr %q)", arg, stdout, stderr)
		}
	}
}

func TestRunNotImplementedCommands(t *testing.T) {
	for _, cmd := range []string{"serve", "netbox-setup"} {
		code, _, stderr := runCmd(t, nil, cmd)
		if code != 2 {
			t.Errorf("%s: exit code = %d, want 2", cmd, code)
		}
		if !strings.Contains(stderr, "not implemented") {
			t.Errorf("%s: stderr %q does not say \"not implemented\"", cmd, stderr)
		}
	}
}
