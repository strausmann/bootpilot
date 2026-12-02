# Contributing to Bootpilot

Thank you for your interest. This file explains how a change gets through the quality gates.

## Before you start

- Read [`docs/adr/`](docs/adr/), especially
  [ADR-0001](docs/adr/0001-provider-architecture.md): the core never imports a provider.
- For anything larger than a fix, open an issue first and agree on the direction.
- **Contributor License Agreement:** every contributor accepts [`CLA.md`](CLA.md). The CLA bot
  asks you on your first pull request.
- Report security problems privately, see [`SECURITY.md`](SECURITY.md). Never in a public issue.
- Never put real data into an issue, a test or a fixture: no real addresses of your network, no
  serial numbers, no MAC addresses of real machines, no tokens. Use the documentation ranges
  `192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`, locally administered MACs (`02:00:00:xx:xx:xx`),
  serials like `TESTSERIAL001` and hosts like `netbox.example.invalid`.

## Workflow

1. Branch from `next` (not from `main`). Pull requests target `next`. `main` receives `next` only
   when a release is cut.
2. **Test first.** Write a failing test, watch it fail for the right reason, then implement. A
   function that mutates something (HTTP POST/PUT/PATCH, file write, inventory write) needs a
   happy path, a backend error path and a network error/timeout test.
3. Run the same checks as CI before you push:

   ```bash
   gofmt -s -l .                      # must print nothing
   go vet ./...
   go test ./... -race -coverprofile=cover.out
   ./scripts/coverage-gate-strict.sh cover.out cmd/bootpilot:60 internal/core:85 internal/callback:90 internal/config:75 internal/inventory/static:75 internal/boottarget/ipxe:75 internal/installer/ubuntuautoinstall:85 internal/reporter/logreporter:75 internal/keyedmutex:85 internal/broker:85
   ./scripts/check-core-imports.sh
   golangci-lint run ./...
   ```

   The coverage thresholds per package are listed in
   [`.github/workflows/ci.yml`](.github/workflows/ci.yml). They are a floor, measured when the
   package was introduced, not a target.
4. Only the Go standard library is used unless an issue agrees on a dependency.
5. A decision that is hard to reverse gets an ADR (copy [`docs/adr/template.md`](docs/adr/template.md),
   add it to the registry).
6. Update the README and the documentation in the same pull request when behaviour or
   configuration changes.

## Commits

[Conventional Commits](https://www.conventionalcommits.org/), checked by commitlint in a Git hook
(installed by `npm install`) and again in CI:

- types: `feat`, `fix`, `docs`, `refactor`, `test`, `chore`, `ci`, `build`, `perf`;
- the subject starts in lower case, the header is at most 100 characters;
- the scope comes from the list in [`.commitlintrc.json`](.commitlintrc.json);
- reference the issue in the body: `Refs #N` or `Closes #N`.

Never bypass the hook with `--no-verify`. Run `npm install` once after cloning; without it the hook
is not active and a bad message only fails later in CI.

## Pull requests

- The target branch is `next`. Branch protection requires a green CI and a resolved review.
- Use the pull request template. State how you verified the change.
- A release candidate is cut from `next` by a maintainer, a release from `main`. Nobody releases
  from a feature branch.
