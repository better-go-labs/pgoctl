# Testing Guide

## Overview

This document outlines testing expectations for each internal package and the coverage gates enforced by CI.

## Per-Package Test Status

### Packages with Logic and Active Gates

| Package | Gate | Current | Notes |
|---|---|---|---|
| `internal/testkit` | 80% | ~90% | Fakes, fixtures, invariant + property tests |

### Skeleton Packages (exempt at 0% until they gain logic)

The following packages contain only a `doc.go` placeholder. They are excluded from
coverage gates. When a package gains real implementation, add it to the gates table
above and update `hack/check-coverage.sh`.

- `auth`
- `billing`
- `collections`
- `config`
- `domain`
- `faceengine`
- `gallery`
- `httpapi`
- `ingest`
- `matching`
- `queue`
- `quota`
- `ratelimit`
- `storage`
- `store`
- `thumbs`
- `uploads`
- `vector`

## Coverage Gates

Gates are enforced by `hack/check-coverage.sh`, called from the `Coverage Check` CI step.
The script runs `go test -coverprofile` per gated package and fails the build if any
package falls below its gate.

**Ratchet process**: raise a gate on the PR that adds the new tests, never lower it.
When a skeleton package gains its first real implementation, add a conservative gate
(50-70%), then raise it on subsequent PRs as coverage improves.

Gates are intentionally per-package rather than project-wide so that adding skeleton
packages does not dilute the aggregate.

## Property-Based Tests

Property tests live in `internal/testkit/properties_test.go` and use
[`pgregory.net/rapid`](https://github.com/flyingmutant/rapid). They cover:

| Test | Invariant |
|---|---|
| `TestPropG4_ReserveCapNeverExceeded` | G4: TotalUsed never exceeds cap under any Reserve sequence |
| `TestPropG4_CommitNeverExceedsCapWhenRealLEDeclared` | G4: Commit with real <= declared never breaches cap |
| `TestPropG5_UpsertIdempotent` | G5: Upserting any multiset of face IDs yields exactly the unique set |
| `TestPropG8_ThresholdAlwaysRespected` | G8: Search never returns a face beyond the threshold distance |
| `TestPropG8_DedupeStableUnderReorder` | G8: Image-ID deduplication is stable under any face-insert permutation |
| `TestPropG11_EntitlementIdempotent` | G11: Any event replay count yields exactly one entitlement per event ID |

Each property test runs 100 iterations by default. Set `RAPID_CHECKS=N` to override.

## Running Tests Locally

Run all tests with coverage:
```bash
make test
```

Run the coverage gate check:
```bash
bash hack/check-coverage.sh
```

Run the full CI check locally:
```bash
make verify
```

Generate a browsable HTML coverage report:
```bash
go test -coverprofile=cover.out ./internal/testkit/...
go tool cover -html=cover.out
```
