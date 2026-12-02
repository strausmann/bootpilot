# Bootpilot

[![ci](https://github.com/strausmann/bootpilot/actions/workflows/ci.yml/badge.svg)](https://github.com/strausmann/bootpilot/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/strausmann/bootpilot)](https://goreportcard.com/report/github.com/strausmann/bootpilot)
[![Go version](https://img.shields.io/github/go-mod/go-version/strausmann/bootpilot)](go.mod)
[![License: AGPL-3.0-or-later](https://img.shields.io/badge/license-AGPL--3.0--or--later-blue)](LICENSE)

Bootpilot is a small broker for network booting. A machine that boots over the network asks it
what to do; Bootpilot asks an inventory (NetBox) and answers with the matching
[iPXE](https://ipxe.org) script: boot from the local disk, start a live system, or install.

> **Status: pre-release.** The repository skeleton, the build and the quality gates are in place.
> The broker itself (`serve`, the inventory and boot-target providers) arrives in the 0.1.0 release
> candidates. Until then `bootpilot serve` and `bootpilot netbox-setup` exit with "not implemented".

## How it fits together

```
 machine (UEFI)                        DHCP server           Bootpilot            inventory
      |   DHCP: "boot file + server"       |                     |                    |
      |<-----------------------------------|                     |                    |
      |   TFTP: iPXE boot loader           |                     |                    |
      |   iPXE: chain http://bootpilot/v1/boot?mac=...           |                    |
      |--------------------------------------------------------->|  who is this?      |
      |                                                          |------------------->|
      |   iPXE script: menu, timer, default target               |<-------------------|
      |<---------------------------------------------------------|
```

- The decision (known device? marked for installation? unknown?) is a pure function in
  `internal/core`. It does no I/O.
- Everything that touches the outside world is a **provider** behind an interface: the inventory
  (NetBox, or a static file for tests), the boot target (iPXE), the installer and the reporter.
  Which providers are active is configuration. See
  [ADR-0001](docs/adr/0001-provider-architecture.md).
- A machine must never get stuck in iPXE. The HTTP endpoints always answer with a valid script; on
  any error, lock or inventory outage the answer is the restricted menu whose default is the local
  disk.

## Running it

The image is distroless, runs as a non-root user and has a built-in health check.

```bash
docker run --rm ghcr.io/strausmann/bootpilot:<version> version
```

The same image is published to Docker Hub as `bstrausmann/bootpilot`.

| Subcommand | Purpose |
|---|---|
| `serve` | run the HTTP server (not implemented yet) |
| `healthcheck` | probe `http://127.0.0.1:<port>/healthz`, exit 0 on HTTP 200; the container health check calls it |
| `netbox-setup` | create the NetBox custom fields Bootpilot needs, dry run by default (not implemented yet) |
| `version` | print version, commit and build date |

Configuration is read from environment variables with the prefix `BOOTPILOT_` only.

| Variable | Default | Meaning |
|---|---|---|
| `BOOTPILOT_LISTEN` | :8080 | listen address of the server as `host:port` with a numeric port; `healthcheck` uses its port |
| `BOOTPILOT_PUBLIC_URL` | required | address machines use to reach Bootpilot (`http` or `https`, no user part) |
| `BOOTPILOT_ASSETS_URL` | required | address of the installer assets server (`http` or `https`, no user part) |
| `BOOTPILOT_INVENTORY` | required | `netbox` or `static` |
| `BOOTPILOT_NETBOX_URL` |  | NetBox address, required with `netbox` (no query string) |
| `BOOTPILOT_NETBOX_TOKEN` |  | NetBox API token, required with `netbox` |
| `BOOTPILOT_NETBOX_TIMEOUT` | `3s` | timeout of one NetBox request |
| `BOOTPILOT_STATIC_FILE` |  | inventory file, required with `static` (see `examples/static-inventory.json`; changes stay in memory) |
| `BOOTPILOT_CALLBACK_KEY` | required | base64 key of at least 32 bytes that signs the report tokens |
| `BOOTPILOT_MENU_TIMEOUT` | `30s` | how long the boot menu waits before it starts the default entry |
| `BOOTPILOT_REINSTALL_DEADLINE` | `2h` | how long an installation may stay in progress |
| `BOOTPILOT_SWEEP_INTERVAL` | `1m` | how often stale installations are looked for |
| `BOOTPILOT_LOCAL_BOOT` | `exit1` | how a machine hands over to its disk: `exit0` or `exit1` |
| `BOOTPILOT_LOCAL_BOOT_RULES` |  | per-manufacturer override, `Manufacturer=exit0,Other=exit1`, matched without regard to case; entries are separated by commas, so a name cannot contain a comma; the last `=` of an entry separates name and value |
| `BOOTPILOT_INSTALLERS` | `ubuntu-autoinstall` | comma-separated installers |
| `BOOTPILOT_REPORTERS` | `log` | comma-separated reporters: `log`, `semaphore` |
| `BOOTPILOT_INSTALL_SSH_KEYS` |  | public keys for the installed system, separated by `\|` |
| `BOOTPILOT_SEMAPHORE_URL` |  | Semaphore address, required with the `semaphore` reporter (no query string) |
| `BOOTPILOT_SEMAPHORE_TOKEN` |  | Semaphore API token, required with the `semaphore` reporter |
| `BOOTPILOT_SEMAPHORE_PROJECT_ID` |  | Semaphore project number, required with the `semaphore` reporter |

## Development

```bash
npm install                                    # installs the commit-message hook
gofmt -s -l .                                  # must print nothing
go vet ./...
go test ./... -race -coverprofile=cover.out
./scripts/coverage-gate-strict.sh cover.out cmd/bootpilot:60 internal/core:85 internal/callback:90 internal/config:75 internal/inventory/static:75 internal/boottarget/ipxe:75 internal/installer/ubuntuautoinstall:85 internal/reporter/logreporter:75 internal/keyedmutex:85 internal/broker:85
./scripts/check-core-imports.sh
golangci-lint run ./...
docker build -t bootpilot:local .
```

Pull requests target the `next` branch. Read [CONTRIBUTING.md](CONTRIBUTING.md) first; every
contributor accepts the [CLA](CLA.md).

## Security

Please report vulnerabilities privately, see [SECURITY.md](SECURITY.md).

## License

Bootpilot is free software under the
[GNU Affero General Public License v3.0 or later](LICENSE). If you run a modified version as a
network service, the AGPL requires you to offer its source to the users of that service.
