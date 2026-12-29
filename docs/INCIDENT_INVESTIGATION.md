# How FaultAtlas investigates an incident

## Detection

Every half second the control plane polls each managed service and reconstructs recent traces. It inspects up to 240 traces in a 15-second window and gives exporters a 250 ms settling interval after the latest observed span. Startup and successful recovery establish new detection boundaries. A rolling window can contain both healthy and abnormal requests.

The defaults are `-minimum 3`, `-latency 120` milliseconds and `-error-rate 0.2`. The minimum accepts 2–10, latency 20–1,000 and error ratio greater than zero through one.

| Trigger | Required observation |
|---|---|
| Elevated errors | At least the minimum gateway errors and the configured fraction of all evaluated traces |
| High latency | At least the minimum traces at or above the latency threshold |
| Dependency failures | At least the minimum traces with a failed client span |
| Repeated timeouts | At least the minimum traces with a direct client deadline error |
| Incomplete telemetry | At least the minimum traces with detected gaps |
| Service offline | Consecutive failed probes for a service reach the minimum |

Error ratio and unavailability triggers raise severity to Critical. Other triggers produce Warning. Missing gateway responses use observed trace extent for timing. A poll timestamp identifies the incident. Its timeline records the first occurrence of each abnormal event type in the retained evidence window and the separate lifecycle transitions.

## Evidence rules

The pure `investigate` function in `evidence.go` takes linked traces, failed health probe counts, healthy service P95s and thresholds. It has no access to operator commands, scenario names or injection settings. A fully observed, successful traffic run below the latency limit can refresh the healthy reference if there is no open incident.

1. Inspect abnormal traces and identify failed or slow calls. Mark affected services along the observed path.
2. If a server has a failed or slow client child, treat the server outcome as a possible propagated symptom. A received timeout error is distinct from the client's own deadline.
3. Count local 5xx outcomes, slow server work, direct client connection failures, direct timeouts and consecutive unhealthy probes separately. A candidate needs at least the minimum count in one channel.
4. Rank by the highest applicable evidence level. Break ties alphabetically for reproducibility.

| Rank | Level | Evidence |
|---|---|---|
| 1 | Indirect | Direct client connection or timeout evidence pointing to a peer |
| 2 | Direct | Repeated local server errors, slow work or unhealthy probes |
| 3 | Corroborated | Repeated slow work with peak above twice healthy P95, or failed probes plus connection failures |

These are ordinal rules. They do not establish causation. A healthy probe can coexist with request errors. An absent server span might reflect a transport failure or a lost export. A slow span may also reflect host contention. If the data identifies no candidate, the engine reports insufficient evidence. If several qualify it retains all candidates and withholds single-cause attribution.

## Reading a case

In the timeout experiment, inspect the Order client span targeting Inventory. At roughly 400 ms it reaches its deadline. The Inventory server observes cancellation and records 499. Order returns 504, which the Gateway propagates. The five observed spans explain why the call never reached Payment. A stopped Payment process instead leaves an outbound attempt with no corresponding server span.

The interface links example trace IDs to the waterfall and service logs. A case advances from Detected through Investigating to Cause identified or Insufficient evidence. One active case retains the window with more qualifying candidates, then the larger combined count of failed, slow and incomplete traces. Counts can overlap. Most recent windows win ties. The findings describe a window, not totals over the life of the case. Fault commands are recorded separately.

## Recovery

Reset restores the controlled environment. The incident remains open until a separate verification produces fresh evidence. **Restore & verify** performs both operations. Wait until the workload finishes, then start verification. Fault changes are blocked during the check, except emergency reset.

The controller enters Monitoring recovery and sends 12 new orders with three clients. Each must succeed, have a complete seven-span trace and finish below the gateway latency threshold. All four probes must pass. The decision stores the run, health snapshots, number verified and elapsed time. Failed or interrupted verification leaves the incident open. A passing check records Resolved and begins a fresh detection window.

Export JSON from the case or Archive. Compare the finding's gateway P95 and failure count with the verification workload and probes. Client P95 includes transport time. Example traces and logs are attached while retained, with expired IDs listed separately. The recorded benchmark evaluates outcomes against known faults outside the investigator.
