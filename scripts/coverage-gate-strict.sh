#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
#
# Hard per-package coverage gate.
#
# Usage: scripts/coverage-gate-strict.sh <coverprofile> <path-prefix>:<threshold> [...]
#
# <path-prefix> is matched as a plain substring against the lines of `go tool cover -func`
# (for example "internal/core" or "cmd/bootpilot"). The figure compared with the threshold is
# the average of the per-function percentages of all matching lines, not a statement-weighted
# total: a function that no test calls pulls the figure down as much as a large one does.
#
# A prefix that matches nothing is a FAILURE, never a silent skip: a typo or a removed package
# in the threshold list must not switch a gate off unnoticed.
set -euo pipefail

if [[ $# -lt 2 ]]; then
    echo "Usage: $0 <coverprofile> <path-prefix>:<threshold> [...]" >&2
    exit 2
fi

coverprofile="$1"
shift

# Fetch the full report once. If `go tool cover` itself fails (broken profile), the failure is
# reported here instead of aborting a loop halfway through.
func_output=$(go tool cover -func="$coverprofile")

fail=0
for spec in "$@"; do
    prefix="${spec%%:*}"
    threshold="${spec##*:}"

    # `|| true` keeps a grep without match (exit 1) from ending the script silently under
    # `set -euo pipefail`; the empty result is handled explicitly below.
    # `--` stops option parsing, so a prefix starting with a hyphen is not read as a grep flag.
    matches=$(printf '%s\n' "$func_output" | grep -F -- "$prefix" || true)

    if [[ -z "$matches" ]]; then
        echo "FAIL: $prefix has no coverage data (is the package missing from the profile?)" >&2
        fail=1
        continue
    fi

    value=$(printf '%s\n' "$matches" | awk '{gsub("%","",$NF); sum+=$NF; count++} END {if (count>0) printf "%.1f", sum/count; else print "0.0"}')
    ok=$(awk -v a="$value" -v t="$threshold" 'BEGIN{print (a+0 >= t+0) ? 1 : 0}')
    if [[ "$ok" -ne 1 ]]; then
        echo "FAIL: $prefix coverage ${value}% is below the required ${threshold}%" >&2
        fail=1
    else
        echo "OK:   $prefix coverage ${value}% >= ${threshold}%"
    fi
done

exit "$fail"
