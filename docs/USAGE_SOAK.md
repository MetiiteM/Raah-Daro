# Usage history resource checks

Run from the repository root. The tests only touch a temporary directory.
They do not open listeners or connect to peers.

```sh
go test -mod=vendor -count=1 ./internal/tunnels -run '^TestUsageAcceleratedRetention$'
RD_USAGE_SOAK=2m GOMAXPROCS=2 go test -mod=vendor -count=1 -v ./internal/tunnels -run '^TestUsageResourceSoak$'
```

For a longer run, increase both the workload duration and Go's timeout, for example
`RD_USAGE_SOAK=24h` and `-timeout 25h`. Allow space for repeated writes.

## Coverage

- The regular retention test replays 48 hours at minute intervals and a separate
  stream of 2,881 state transitions at one-second intervals. It checks the persisted
  endpoints and counts after reopening each snapshot. The expected windows are
  1,440 minute samples and 1,800 transition samples. Replay bypasses per-step writes.
- The optional timed test seeds 16 profiles with a full day of samples, persists
  the journal and reopens it. It then drives the real observation and atomic
  replacement code once per second. Each active profile adds about 1 MB received
  and 100 kB sent per tick. One profile is down for four ticks every twenty ticks.
  An independent read checks persisted state every ten ticks when clean and again
  after flushing. The final directory must contain exactly one file.
- Periodic bytes count the actual checkpoint or delta payload on each successful
  save, excluding the initial seed and final flush. They measure logical writes,
  not device I/O. On the previous build every save rewrote the full checkpoint.
- The current writer uses an atomic delta of at most 1 MiB, tied to the checkpoint
  by its SHA-256 digest. A new checkpoint supersedes an interrupted cleanup.
  Checkpoints occur on first save, after 30 minutes of changes, on structural
  changes, on reaching the delta limit, or on clean shutdown with pending data.
  Keep both files together for recovery after an unclean stop. Older binaries
  read only the checkpoint. Do not copy a running journal as a consistent backup.

## Previous full-snapshot writer

Windows amd64, Go 1.27.4, GOMAXPROCS=2. Both tests passed. The compiled Go test
process was sampled from PowerShell every 500 ms. CPU and working set include
the accelerated test, setup and Go test harness, excluding compilation. The last
sample can miss some CPU time at exit.

| Metric | Observed |
| --- | ---: |
| Timed observation | 120.144 s |
| Ticks / validation reads | 120 / 13 |
| Periodic replacements | 13 |
| Logical periodic bytes written | 29,364,930 |
| Initial snapshot | 2,258,186 bytes |
| Largest periodic and final snapshot | 2,259,329 bytes |
| Heap after final GC | 2,328,608 bytes |
| Peak process working set | 86,884,352 bytes |
| Sampled process CPU time | 3.39 s |

This is a short journal stress test with synthetic counters. It does not measure
network throughput, end-to-end availability, or full daemon resource consumption.
It cannot establish long-term leak freedom. Repeat on the intended OS and storage
before setting a capacity budget.

## Ten-minute comparison

Same Windows host, 16 seeded profiles, 600 observations and 61 reads each.
The previous run used the full writer at a6ce481. The delta run used 414c418.
The later idle-shutdown fix affects the final flush, outside this metric.

| Metric | Full writer | Delta writer |
| --- | ---: | ---: |
| Periodic saves | 66 | 67 |
| Periodic bytes | 149,213,516 | 2,891,790 |
| Initial checkpoint bytes | 2,258,186 | 2,235,146 |
| Final checkpoint bytes | 2,263,249 | 2,240,384 |
| Heap after GC, bytes | 2,329,832 | 2,332,008 |

This workload wrote 98.06% fewer periodic bytes. Timestamp encoding and timing
vary between runs. The result does not predict write amplification on disk,
or behavior over many 30-minute checkpoint cycles.

## Paired daemon traffic

Build with `make build` and run `python3 -B tests/e2e/daemon_soak.py bin/raah-daro --seconds 900`
on disposable Linux. Two unprivileged loopback daemons exchange checked random
payloads through a local echo service. One stream stays open and a new connection
is exercised about once per second. The summary includes process CPU seconds,
resident bytes, file descriptors and sampled Go scheduler counts. Scheduler
tracing adds overhead; a short stable run is not a long-term leak guarantee.
The separate hosted systemd test uses the installed rc.1 payload and measures
recovery across real service restarts. Never run that installer test on a host
with existing state.
