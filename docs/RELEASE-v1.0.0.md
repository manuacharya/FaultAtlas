# FaultAtlas v1.0.0

**Map the Failure. Trace the Cause.**

This initial local release includes the Go supervisor, four commerce services, an embedded five-view workstation and SQLite history. Operators can generate seeded orders, apply six bounded scenarios, follow linked traces and logs, verify recovery and download incident reports.

## Run

Build with `CGO_ENABLED=1 go build -o faultatlas .` on Linux, then run `./faultatlas` and open [Mission Control](http://127.0.0.1:8410). Default ports are 8410 through 8414. The initial schema is created on first start. See the [walkthrough](../README.md) for the first investigation.

## Local validation

Formatting, module verification, vetting, unit tests, multi-process integration tests, the Go race detector and the build passed locally. Chrome exercised all five views, live traffic, failure injection, trace inspection, recovery, history and report download. [Six screenshots](screenshots/) and [benchmark evidence](../benchmarks/README.md) accompany this release. Hosted CI has not run.

## Limits

Linux and CGO are required. The API trusts local users. The custom telemetry transport uses JSON. Raw telemetry expires and one active incident groups concurrent observations. Candidate rankings are hypotheses. The benchmark measures a bounded local workload.
