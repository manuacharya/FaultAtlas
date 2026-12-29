# FaultAtlas · engineering portfolio

FaultAtlas turns a synthetic checkout into an experiment in failure propagation. A single Go binary launches four independent HTTP services and a local investigation workstation. The main engineering question is how to distinguish a caller reporting an error from the component that first showed abnormal behavior.

## Evidence-based résumé bullets

- Built a five-process Go lab with OpenTelemetry, W3C context propagation, Prometheus metrics and SQLite. Reconstructed 500 healthy traces covering 3,500 spans in a rate-limited benchmark.
- Implemented evidence-based incident ranking that matched four single-fault targets and retained both contributors in a compound incident.
- Verified five recoveries using 60 fresh orders and service probes. Measured a peak sampled aggregate process RSS of 89.28 MiB during the local benchmark.

[Benchmark method and data](../benchmarks/README.md) · [Investigation rules](INCIDENT_INVESTIGATION.md) · [Browser evidence](screenshots/)

## Interview discussion

- How do nested deadlines and request cancellation appear in the same trace? Walk through the HTTP 504 [waterfall](screenshots/trace.png).
- Why distinguish a lost export from a stopped receiver? Compare client evidence to independent health probes.
- How do queue limits and SQLite writes trade durability for bounded resource use? Discuss duplicate handling, loss counters and retention.
- Why can latency improve during an outage? Compare the healthy P95 with fast Payment errors.
- What would a second concurrent incident change? Consider grouping, baseline drift and competing explanations.

The workload is synthetic and local. The benchmark makes no claims about production throughput or general diagnostic accuracy.
