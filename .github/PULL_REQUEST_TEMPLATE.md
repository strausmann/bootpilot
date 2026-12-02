## What and why

<!-- What does this change, and why is it needed? -->

## Related issue

Refs #<!-- or: Closes # -->

## Checklist

- [ ] The pull request targets `next`.
- [ ] Test first: the new or changed behaviour had a failing test before the change.
- [ ] Mutating code has a happy-path, a backend-error and a network-error test.
- [ ] `gofmt -s`, `go vet`, `go test -race`, the coverage gate, `scripts/check-core-imports.sh` and
      `golangci-lint` pass locally.
- [ ] README and docs are updated if behaviour or configuration changed.
- [ ] An ADR is added and registered if the change contains an architecture decision.
- [ ] Commits follow Conventional Commits with a scope from `.commitlintrc.json`.
- [ ] No real data (addresses, serials, MACs, tokens, hostnames) in code, tests or this description.

## How it was verified

<!-- Test output, manual check, counter-experiment against the unfixed version. -->
