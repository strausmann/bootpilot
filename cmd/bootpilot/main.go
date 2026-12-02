// SPDX-License-Identifier: AGPL-3.0-or-later

// Command bootpilot is an iPXE boot broker: it asks an inventory what a booting
// machine should do and answers with the matching iPXE script.
package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"
)

// Build information, overridden at link time with -ldflags "-X main.version=...".
var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

// healthcheckTimeout bounds the request made by the healthcheck subcommand. It is a variable so
// that a test can shorten it.
var healthcheckTimeout = 2 * time.Second

const (
	// defaultListen is the listen address of the server inside the container.
	defaultListen = ":8080"
	usage         = `Usage: bootpilot <command>

Commands:
  serve         run the HTTP server
  healthcheck   probe the local server (for the container HEALTHCHECK)
  netbox-setup  create the custom fields NetBox needs (dry run unless --apply)
  version       print version information
  help          print this text
`
)

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

// run executes one subcommand and returns the process exit code. All input comes in through the
// arguments, so a test can drive it without touching the process environment.
func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version":
		fmt.Fprintf(stdout, "bootpilot %s %s\nbuilt %s\n", version, commit, buildDate)
		return 0
	case "healthcheck":
		return runHealthcheck(getenv, stderr)
	case "serve", "netbox-setup":
		fmt.Fprintf(stderr, "bootpilot: %s is not implemented yet\n", args[0])
		return 2
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "bootpilot: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

// runHealthcheck probes the local /healthz endpoint and returns 0 only for HTTP 200.
func runHealthcheck(getenv func(string) string, stderr io.Writer) int {
	url, err := healthcheckURL(getenv)
	if err != nil {
		fmt.Fprintf(stderr, "bootpilot: healthcheck: %v\n", err)
		return 1
	}
	client := &http.Client{Timeout: healthcheckTimeout}
	resp, err := client.Get(url)
	if err != nil {
		fmt.Fprintf(stderr, "bootpilot: healthcheck: %v\n", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(stderr, "bootpilot: healthcheck: %s answered %s\n", url, resp.Status)
		return 1
	}
	return 0
}

// healthcheckURL derives the probe address from BOOTPILOT_LISTEN. Only the port counts: the
// probe always goes to the loopback interface of the container.
func healthcheckURL(getenv func(string) string) (string, error) {
	listen := getenv("BOOTPILOT_LISTEN")
	if listen == "" {
		listen = defaultListen
	}
	_, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("BOOTPILOT_LISTEN %q: %w", listen, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("BOOTPILOT_LISTEN %q: %q is not a TCP port", listen, portText)
	}
	return "http://" + net.JoinHostPort("127.0.0.1", portText) + "/healthz", nil
}
