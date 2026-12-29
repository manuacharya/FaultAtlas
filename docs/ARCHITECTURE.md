# FaultAtlas architecture

## Process model

The Linux supervisor binds all listeners on IPv4 loopback before starting children. It passes each service its own listener as a file descriptor and closes the parent copy. Each child runs the same executable with an internal role. The supervisor keeps a process handle for each child. An offline experiment stops only the selected child and releases its listener. Restore binds the same address again and checks the replacement's health. A port conflict fails restoration. Shutdown cancels traffic and stops owned processes.

| Role | Default port | Responsibility |
|---|---:|---|
| Control | 8410 | Embedded UI, API, telemetry ingestion, SQLite, simulation and investigation |
| Gateway | 8411 | Accept orders and call Order with a one-second deadline |
| Order | 8412 | Validate input, check stock, then request payment with 400 ms per dependency |
| Inventory | 8413 | Check deterministic stock for the requested SKU |
| Payment | 8414 | Approve or decline an order using a deterministic value limit |

An example direct request is

```sh
curl -s http://127.0.0.1:8411/orders -H 'Content-Type: application/json' \
  -d '{"SKU":4,"Quantity":2,"Ticket":17}'
```

The gateway returns the trace ID in the response body and `X-Trace-ID`. Stock is checked without reservation. SKUs range from 1 through 20 and quantities and tickets must be positive. Stock is 10 plus the SKU modulo 7. A quantity times SKU above 150 produces a decline. The simulator picks quantities from 1 through 5 to keep normal orders valid. Leaf operations wait 2–7 ms by ticket before adding any configured delay.

## Request evidence

A server span extracts W3C `traceparent`. Without an incoming context the SDK creates a new trace. Each outgoing call starts a client span and injects its context. A healthy order has seven spans.

```text
Gateway server
└── Gateway client → Order
    └── Order server
        ├── Order client → Inventory
        │   └── Inventory server
        └── Order client → Payment
            └── Payment server
```

A per-service OpenTelemetry SDK span processor records completion time, IDs, operation, HTTP outcome, peer and classification. It emits a structured log at the same completion point. A queue holds up to 2,048 span/log pairs. Every 50 ms the sender drains batches of up to 128 to a private JSON endpoint with a one-second deadline. Queue overflow and failed deliveries increment a per-process dropped-record counter. There is no retry or OTLP receiver. Abrupt termination can lose in-flight evidence.

The control plane groups spans by trace ID and links parents by span ID. It flags missing parents, missing receivers and absent operations on successful checkouts. A failed stock check can legitimately skip payment. The trace waterfall uses wall-clock start and end timestamps in microseconds. Duration fields use elapsed milliseconds. A server may record 499 when its caller cancels without receiving a response.

## Local API

Use same-origin requests, JSON bodies for POST, and the control port unless otherwise specified. Control accepts localhost or 127.0.0.1 on the configured port. API errors contain an `error` string. Mutations respond with JSON true when accepted. Poll status for asynchronous completion.

| Method and route | Result |
|---|---|
| GET /api/status | Services, recent samples, edges, limits, healthy reference, open incident, run, scenario and operator actions |
| GET /api/traces | Latest 80 results after filtering up to 250 recent matching traces |
| GET /api/traces?id=… | Lowercase hex prefix search. A full 32-character ID includes spans and correlated logs |
| GET /api/incidents | Newest 100 incident snapshots with findings and lifecycle events |
| GET /api/runs | Latest 100 workload summaries |
| GET /api/report/{id} | Download incident JSON, retained example traces, unavailable IDs and recovery evidence |
| POST /api/traffic | Start one bounded workload |
| POST /api/fault | Apply an allowlisted scenario and replace earlier controls |
| POST /api/reset | Send `{}` to clear controls and restore missing children |
| POST /api/verify | Send `{}` to restore an active incident and start verification |
| GET /health | Service ports only. Returns the process snapshot |
| GET /metrics | Prometheus text, aggregated on control or scoped to a service on its port |

Trace filters include `service` with a lowercase service name and `status` with ok, error, slow or incomplete. Times are Unix microseconds. The browser displays UTC. Topology nodes come from managed-service probes. Edges come only from observed client spans among the latest 240 traces started within 60 seconds. Mean edge duration and failure fraction use that edge's observed calls. Historical failing edges can remain visible after recovery.

Example control usage follows.

```sh
curl -s http://127.0.0.1:8410/api/traffic -H 'Content-Type: application/json' \
  -d '{"Total":120,"Clients":6,"Rate":12,"Timeout":1500,"Seed":42}'
curl -s http://127.0.0.1:8410/api/fault -H 'Content-Type: application/json' \
  -d '{"Scenario":"latency","Target":"inventory","Seconds":60,"Intensity":220}'
```

The traffic limits are 1–1,000 orders, 1–50 clients, 1–150 starts/s, 100–3,000 ms timeout and seed 0–1,000,000,000. A ticker paces work and available workers bound concurrency. The target is always the managed gateway. Redirects and HTTP proxies are disabled for lab requests.

| Scenario | Target | Intensity |
|---|---|---|
| baseline | Empty string | 0 |
| latency | inventory | 50–350 ms |
| failure | payment | 1–100 percent, deterministic ticket buckets |
| offline | inventory or payment | 0 |
| timeout | inventory | 500–900 ms |
| compound | inventory | 50–350 ms plus 100 percent payment failure |

Duration is 2–120 seconds. A baseline clears controls immediately. Leaf handlers ignore expired overrides and the supervisor restores stopped processes on its next poll. A new workload or verification cannot overlap an active run. Emergency reset remains available. It leaves any running workload in progress.

## Metrics and persistence

Service counters cover completed business requests since process start. HTTP codes of 400 or greater count as failures. Active requests are in flight. Downstream failures count failed client calls. The rolling sample contains at most 4,096 completions per process over ten seconds. Rate divides the count by ten, even during startup. Error ratio divides failed completions by all completions. Empty windows display zero. P50 and P95 use sorted elapsed times at one-based rank ceil(p × n), including errors. Service restarts reset process counters. Dashboard trends keep 60 samples at a nominal 500 ms interval.

Simulator summaries count completed attempts including client failures. Timeout counts include client deadline errors and HTTP 504. End-to-end throughput uses elapsed wall time including pacing. Client timings include the HTTP round trip. Trace collection counts match returned IDs against SQLite. A client timeout before receiving an ID can leave an unmatched server trace.

SQLite uses WAL, a single database connection, indexed trace IDs and start times. A batch transaction stores each immutable span with its log under a unique span ID. Duplicate delivery cannot add another row. A keyed history table stores JSON snapshots. Each incident update includes lifecycle transitions, evidence and recovery in one write. Trimming runs roughly every ten seconds. The limits are about 21,000 spans or 24 hours, 900 observations, 100 incidents, 100 runs, 200 actions and 200 report records. The latest healthy reference is retained. Trimming can leave partial traces. SQLite can reuse freed pages.

## Trust boundary

This is a single-user local lab. Private ingestion and fault routes require a random per-launch key passed to children. The public control API is unauthenticated and intended for trusted local callers. Keep the listeners off shared networks, avoid port forwarding and use a separate database for each concurrent lab. The API accepts no shell commands, executables, PIDs, external service addresses or custom network rules.
