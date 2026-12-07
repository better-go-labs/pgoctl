# Testing Guide

## Overview

This document outlines testing expectations for each internal package and coverage gates.

## Per-Package Test Status

### Skeleton Packages (0% coverage, no logic yet)
- `auth`: placeholder, no tests required
- `billing`: placeholder, no tests required
- `collections`: placeholder, no tests required
- `config`: placeholder, no tests required
- `domain`: placeholder, no tests required
- `faceengine`: placeholder, no tests required
- `gallery`: placeholder, no tests required
- `httpapi`: placeholder, no tests required
- `ingest`: placeholder, no tests required
- `matching`: placeholder, no tests required
- `queue`: placeholder, no tests required
- `quota`: placeholder, no tests required
- `ratelimit`: placeholder, no tests required
- `storage`: placeholder, no tests required
- `store`: placeholder, no tests required
- `thumbs`: placeholder, no tests required
- `uploads`: placeholder, no tests required
- `vector`: placeholder, no tests required

## Coverage Gates

Current gate: 0% minimum coverage (skeleton has no logic).

As packages gain implementation, coverage gates will be tightened per package. Gates will be tracked in this file and enforced by CI.

## Running Tests Locally

Run all tests with race detector and coverage:
```bash
make test
```

Verify full CI check locally:
```bash
make verify
```

Generate coverage report:
```bash
go test -coverprofile=cover.out ./...
go tool cover -html=cover.out
```
