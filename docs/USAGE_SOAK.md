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
- The reported periodic bytes sum the sizes of snapshots written during observation.
  This excludes the initial seed and final flush. It describes logical file writes,
  not device-level I/O. The journal rewrites a complete snapshot on each save.
  Frequent transitions can increase write volume even with bounded retention.

## Local sample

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
