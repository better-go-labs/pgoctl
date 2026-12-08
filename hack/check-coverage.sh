#!/usr/bin/env bash
# Per-package coverage gate check.
#
# GATES maps module-qualified package paths to their minimum coverage percentage.
# Packages not listed here are skeleton/placeholder (doc.go only) and are exempt.
#
# Ratchet: when a package gains real logic, add it here with a conservative gate,
# then raise the gate on the next PR once the initial tests are merged.
#
# How to add a new gate:
#   1. Remove the package from the SKELETON comment below.
#   2. Add an entry: GATES["github.com/gyanesh-m/declick/internal/<pkg>"]=<pct>
#   3. Update TESTING.md with the new gate value.

set -euo pipefail

MODULE="github.com/gyanesh-m/declick"

# Skeleton packages (doc.go only, 0% exempt until they gain logic):
#   auth billing collections config domain faceengine gallery httpapi
#   ingest matching queue quota ratelimit storage store thumbs uploads vector

declare -A GATES=(
    ["${MODULE}/internal/testkit"]=80
)

fail=0

for pkg in "${!GATES[@]}"; do
    gate="${GATES[$pkg]}"
    cover_file=$(mktemp /tmp/cov.XXXXXX.out)
    if ! go test -coverprofile="$cover_file" "$pkg" > /dev/null 2>&1; then
        echo "FAIL: could not run tests for $pkg"
        fail=1
        rm -f "$cover_file"
        continue
    fi
    pct=$(go tool cover -func="$cover_file" | tail -1 | grep -oP '\d+\.\d+(?=%)' || echo "0")
    pct="${pct:-0}"
    if awk "BEGIN { exit ($pct >= $gate) ? 1 : 0 }"; then
        echo "FAIL: $pkg: ${pct}% is below gate ${gate}%"
        fail=1
    else
        echo "OK: $pkg: ${pct}% >= gate ${gate}%"
    fi
    rm -f "$cover_file"
done

exit $fail
