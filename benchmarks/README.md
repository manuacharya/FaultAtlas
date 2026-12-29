# FaultAtlas · local benchmark

[Raw measurements](results.json) · [Reproduction script](run.py)

This bounded experiment ran one control process and four HTTP services on loopback. A seeded generator submitted **710 orders** across a healthy run, five fault runs and five recovery runs. All 710 produced trace records. **680** had a fully linked span tree. The other 30 were missing the stopped Payment server's span. The audit found no gap in the other workloads.

## Client observations

| Workload | Clients | Passed / failed | Orders/s | P50 ms | P95 ms | Linked / collected | Detection ms |
|---|---:|---:|---:|---:|---:|---:|---:|
| Healthy | 20 | 500 / 0 | 79.58 | 15.32 | 43.84 | 500 / 500 | — |
| Inventory +210 ms | 8 | 30 / 0 | 15.82 | 223.59 | 229.89 | 30 / 30 | 1040 |
| Payment 503 | 8 | 0 / 30 | 17.67 | 8.76 | 17.44 | 30 / 30 | 657 |
| Payment offline | 8 | 0 / 30 | 17.88 | 8.97 | 17.00 | 0 / 30 | 595 |
| Inventory timeout | 8 | 0 / 30 | 14.49 | 403.22 | 407.35 | 30 / 30 | 1282 |
| Compound | 8 | 0 / 30 | 15.88 | 219.31 | 222.62 | 30 / 30 | 784 |

The healthy generator targeted 80 orders/s and the fault runs targeted 18. All used seed 41 and a 1,600 ms client deadline. Clients are a worker ceiling. Throughput divides completed attempts by elapsed time including pacing. Percentiles use nearest rank over all client outcomes, including failures. Fast failures explain the low Payment 503 latency. The 680 ms timeout injection was cut short by the 400 ms dependency deadline.

Detection measures time from simulator start to the beginning of the first detecting observation cycle. It includes pacing, collection and polling uncertainty. The peak **sampled** sum of process RSS was **89.28 MiB** across 149 Linux process snapshots. Shared pages can be counted more than once and brief peaks may fall between samples.

## Evaluation after diagnosis

| Fault | Ranked candidates | Outcome | Verified | Verification ms | Post-recovery P95 ms |
|---|---|---|---:|---:|---:|
| Inventory latency | Inventory | Correct | 12/12 | 1126 | 18.73 |
| Payment errors | Payment | Correct | 12/12 | 1114 | 17.27 |
| Payment offline | Payment | Correct | 12/12 | 1109 | 20.47 |
| Deadline exceeded | Inventory | Correct | 12/12 | 1105 | 26.07 |
| Latency + errors | Inventory, Payment | Ambiguous | 12/12 | 1100 | 21.63 |

The script compares archived findings to injection targets only after verification. Four single-service diagnoses matched, one returned both contributors, zero were incorrect and zero lacked evidence. Verification time starts after clearing controls and restoring listeners. It includes 12 orders at 12/s with three workers, telemetry collection and final health checks. Recovery produced 60 linked traces and 420 spans.

An independent SQLite pass groups spans by trace, checks a single gateway root, client/server parent kinds and service identities, child counts, timestamps and log IDs. It found 3,500 spans on the healthy path. The offline path produced six spans per order. No placeholder spans were added.

## Reproduce

From the repository root on Linux with Python 3 and the Go build prerequisites, run

```sh
go build -o faultatlas .
python3 benchmarks/run.py
```

The script starts an isolated instance with automatic ports, uses a temporary database and replaces `benchmarks/results.json` on success. This table describes the recorded run. Scheduling, contention and storage change the results. A rate-limited loopback run does not establish capacity or production reliability.
