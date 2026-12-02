#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
#
# Enforces ADR-0001: internal/core and internal/broker must not import (directly or through
# another package) anything from the provider implementation packages
#   internal/inventory/..., internal/boottarget/..., internal/installer/..., internal/reporter/...
# They depend on the interfaces in internal/provider only.
#
# Usage: scripts/check-core-imports.sh      (run from the repository root)
#
# What this check cannot do, so nobody relies on more than it gives:
#   - It reads the package graph of the default build (`go list -deps`). Imports behind other
#     build tags are not seen.
#   - Test files are not part of the graph. A _test.go file in core or broker may import a
#     provider implementation (the broker tests use the static inventory); that is allowed.
#   - Dynamic wiring (reflection, plugins, a registry filled by init functions in a package the
#     core never imports) is invisible to it.
#   - It reports the package and the source line of the offending import, found with grep; the
#     grep can match the quoted path in a comment or string as well.
#
# Why this is a script and not a Go test: the property is the import graph of the module itself.
# A behavioural test would have to build a second module with a deliberately bad import. The
# counter-experiment (make core import a provider package, expect a failure naming it) is done
# by hand whenever the script changes.
set -euo pipefail

module="github.com/strausmann/bootpilot"
forbidden_re="^${module}/internal/(inventory|boottarget|installer|reporter)(/|$)"

roots=()
for dir in internal/core internal/broker; do
    if [[ -d "$dir" ]]; then
        roots+=("./$dir")
    fi
done
if [[ ${#roots[@]} -eq 0 ]]; then
    echo "FAIL: neither internal/core nor internal/broker exists; run from the repository root" >&2
    exit 2
fi

fail=0
# One line per package in the dependency closure: "<import path> <dir> <direct imports...>".
graph=$(go list -deps -f '{{.ImportPath}} {{.Dir}} {{join .Imports " "}}' "${roots[@]}")

while read -r pkg dir imports; do
    case "$pkg" in
        "$module"/*) ;;
        *) continue ;;
    esac
    for imp in $imports; do
        if [[ "$imp" =~ $forbidden_re ]]; then
            echo "FAIL: $pkg imports $imp, which core/broker must not depend on (ADR-0001)" >&2
            # `|| true`: the grep is only there to name the file and line.
            grep -n --include='*.go' --exclude='*_test.go' -r -F -- "\"$imp\"" "$dir" >&2 || true
            fail=1
        fi
    done
done <<<"$graph"

if [[ "$fail" -eq 0 ]]; then
    echo "OK:   ${roots[*]} import no provider implementation package"
fi
exit "$fail"
