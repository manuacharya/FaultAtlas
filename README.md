<p align="center"><img src="web/mark.svg" alt="FaultAtlas folded map and failure path" width="84"></p>
<h1 align="center">FaultAtlas</h1>
<p align="center"><strong>Map the Failure. Trace the Cause.</strong></p>
<p align="center">Distributed systems failure investigation lab · v1.0.0 · Linux</p>

A gateway returns 504. Did the gateway stall, did an order time out, or did a dependency stop responding? **FaultAtlas** lets you reproduce that question locally, follow a request through independent services and test a diagnosis against fresh recovery traffic.

Orders, stock and payments are synthetic. HTTP calls, connection failures, cancellations, traces, logs and timings come from running processes.

![FaultAtlas Mission Control showing discovered dependencies during healthy traffic](docs/screenshots/mission.png)

## Start locally

Use Linux, Go 1.24 or newer, CGO and a C compiler. The SQLite driver includes SQLite. The first build downloads Go modules. The browser assets ship inside the executable.

```sh
go mod download
CGO_ENABLED=1 go build -o faultatlas .
./faultatlas
```

Open [Mission Control](http://127.0.0.1:8410). Use **Ctrl+C** to stop the supervisor and its children. The local history database defaults to `data/faultatlas.db`. Use `./faultatlas -help` to inspect port and detection options. For an isolated experiment, choose another database path and automatic ports.

```sh
./faultatlas -db experiment.db -control-port 0 -gateway-port 0 -order-port 0 -inventory-port 0 -payment-port 0
```

## Investigate a slowdown

1. Select **Run traffic**. Wait for 120 orders to finish. Three observed connections appear and a successful run establishes service reference latencies.
2. In **Chaos Lab**, choose **Inventory latency** and **Apply & run**. The default 220 ms delay can raise gateway latency even when every order succeeds.
3. Open **Mission Control** and follow the highlighted route. In **Investigation**, compare Inventory's observed peak with its healthy P95. Select **Inspect trace** to see the nested spans and correlated logs.
4. When traffic finishes, select **Restore & verify**. This clears faults, restarts stopped processes and checks a fresh workload. **Emergency reset** clears controls immediately and leaves the investigation open.
5. In **Archive**, inspect the resolved record and **Export report** to download JSON. Restart the lab on the same database to revisit it.
6. Repeat with **Downstream timeout** to inspect HTTP 504 and the canceled Inventory span. Try **Compound incident** to see two plausible contributors.

| Experiment | What changes |
|---|---|
| Healthy baseline | Clears fault controls and supports reference traffic |
| Inventory latency | Adds 50–350 ms to stock checks |
| Payment failure | Returns HTTP 503 for a deterministic share of tickets |
| Service unavailable | Stops a managed Inventory or Payment process |
| Downstream timeout | Adds 500–900 ms against a 400 ms deadline |
| Compound incident | Combines slow inventory with payment errors |

## Inside the lab

```mermaid
flowchart LR
  UI[Browser] <--> C[FaultAtlas control plane]
  C -->|Seeded orders| G[API Gateway]
  G --> O[Order]
  O --> I[Inventory]
  O --> P[Payment]
  G & O & I & P -. spans and logs .-> C
  C <-->|Evidence and history| D[(SQLite)]
```

One Go executable starts four child HTTP processes. The control plane serves vanilla JavaScript, HTML and native SVG. Each request carries W3C Trace Context. The OpenTelemetry Go SDK records server and client spans, then a bounded custom JSON exporter forwards completed spans and structured log entries to SQLite. The exporter uses a private transport. Prometheus text metrics are available at `/metrics` without a separate collector.

The detector checks latency, error ratios, dependency failures, repeated timeouts, trace gaps and health probes. The investigation engine follows span parents, discounts propagated failures and ranks local or corroborating observations. It has no scenario input. A single likely service remains a hypothesis. Multiple candidates and evidence gaps stay visible. Resolution requires four healthy probes and 12 fresh, complete, successful orders below the latency threshold.

| Experiment controls | Observed degradation |
|---|---|
| [![Chaos Laboratory](docs/screenshots/laboratory.png)](docs/screenshots/laboratory.png) | [![Degraded topology](docs/screenshots/degraded.png)](docs/screenshots/degraded.png) |
| **Failed request** | **Evidence and timeline** |
| [![Trace Explorer](docs/screenshots/trace.png)](docs/screenshots/trace.png) | [![Incident Investigation](docs/screenshots/investigation.png)](docs/screenshots/investigation.png) |

[View the recovered Incident Archive](docs/screenshots/archive.png)

## Measurements and verification

The [recorded benchmark](benchmarks/README.md) completed **500/500 healthy orders** with 20 configured clients at **79.58 orders/s**. Client P50 was **15.32 ms** and P95 was **43.84 ms**. The audit linked all 500 healthy traces. Four single-fault diagnoses matched the injected targets and the compound case surfaced both contributors. All 60 recovery orders passed. The peak sampled aggregate RSS was 89.28 MiB. These are bounded local measurements.

```sh
test -z "$(gofmt -l .)"
go vet ./...
go test ./...
GORACE=atexit_sleep_ms=0 go test -race ./...
```

The process integration test uses temporary storage and automatic service ports. The [CI workflow](.github/workflows/ci.yml) runs formatting, vetting, tests, a build and a loopback smoke test.

## Boundaries and limitations

- Use a trusted local machine. Listeners bind to IPv4 loopback. Keep management ports private. There is no user authentication or remote deployment mode.
- Targets and fault modes are fixed. The simulator accepts no URLs. Faults last at most 120 seconds. The controller signals only child processes it started.
- One active investigation groups observations in a short window. Unrelated faults can overlap. A shared host can make several services slow together.
- Retention is bounded. Detailed spans can expire before a saved incident. Export reports while the evidence is still available.
- Future work could add replay of saved evidence, longer reference comparisons and separate incident grouping for simultaneous independent events.

Read the [architecture and API](docs/ARCHITECTURE.md), [diagnostic rules](docs/INCIDENT_INVESTIGATION.md), [portfolio notes](docs/PORTFOLIO.md), [release notes](docs/RELEASE-v1.0.0.md) and [changelog](CHANGELOG.md).
