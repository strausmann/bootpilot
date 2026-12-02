# ADR-0001: Provider architecture with a pure core

**Status:** accepted
**Date:** 2026-12-02
**Supersedes:** —
**Superseded by:** —
**Related:** —

## Context

Bootpilot answers one question for a machine that boots over the network: what should it do now?
The answer depends on an inventory (which machine is this, what is it marked for), and it has to be
delivered in a form the machine's firmware understands (iPXE today, other boot loaders later).
Afterwards the result of an installation has to flow back somewhere.

The first release talks to NetBox and produces iPXE scripts. Further releases are expected to add
other boot targets (for example Raspberry Pi firmware over TFTP), real installers, secret stores and
hypervisors. If the decision logic knew NetBox or iPXE, every one of those additions would reach into
the core.

## Decision

Bootpilot has a **core** and **providers**.

- The core consists of `internal/core` (types and the pure decision logic, no I/O) and
  `internal/broker` (the flow: boot, install, report, sweep). It depends on the **interfaces** in
  `internal/provider` only.
- A provider implements one interface. The kinds are: inventory, boot target, installer, reporter.
  Secrets and hypervisor providers are reserved kinds that exist as interfaces only until a release
  needs them.
- The active providers are chosen by configuration (environment variables), not by build tags.
  `cmd/bootpilot` is the only place that knows the concrete implementations.
- **Rule:** `internal/core` and `internal/broker` do not import, directly or transitively, anything
  from `internal/inventory/`, `internal/boottarget/`, `internal/installer/` or
  `internal/reporter/`. `scripts/check-core-imports.sh` checks this in CI via `go list -deps`.
- The standard library is enough for the core and for the first providers; a dependency is added
  only with a reason recorded in the pull request.

## Consequences

- A new boot target, installer or inventory is a new package plus one line of wiring; the core and
  its tests stay untouched.
- The core is testable without a network, with in-memory fakes.
- The import check works on the default build's package graph. It does not see other build tags,
  test files or dynamic registration; the script header says so. Review has to cover those.
- The interfaces will change while the second implementation of each kind is written. Until 1.0 that
  is accepted; changes are made in one place and in one pull request.

## References

- `scripts/check-core-imports.sh`
