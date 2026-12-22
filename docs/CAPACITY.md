# Concurrent TCP regression

From the repository root on a disposable Linux runner, run

```sh
GOPROXY=off make build
python3 -B tests/e2e/capacity.py bin/raah-daro
```

The harness accepts a local executable, creates two temporary identities, pairs
them and starts two standalone daemons plus an echo service on IPv4 loopback.
There is no destination flag. It uses the same profile and scheduler tracing
as the [daemon soak](USAGE_SOAK.md). The supervisor is tested separately.

Each stage first establishes 16, 64 or 128 simultaneous connections and
checks the first reply on each. Timing starts when every client reaches
the barrier. Each client sends 32 sequential 32 KiB random payloads and
opens a separate fresh connection every eight rounds for a 4 KiB payload.
All replies must match byte for byte. A missing reply, a timeout, a daemon
exit, a failed warmup or a short count fails the run. A final fresh echo
after each stage checks recovery outside the measured interval.

For a shorter smoke run append `--clients 4 16 --rounds 8`. Limits are five
stages, 128 clients per stage and 128 rounds. The first failed stage stops
the sweep. Use the default stages for comparisons.

| Field | Meaning |
| --- | --- |
| clients / ready | Requested concurrency and whether the full barrier was reached |
| held / fresh | Successful persistent echoes and successful new connections with verified replies |
| errors | Failed client tasks and barrier failures |
| held_ms / fresh_ms | Nearest-rank p50, p95 and p99 in milliseconds. Fresh timings include connect and close |
| mbps_each_way | Decimal payload megabits per second in each direction, excluding framing and warmup |
| direct / reverse | Linux-only daemon CPU seconds over the stage and sampled peaks in resident bytes and open file descriptors |

Process counters come from Linux procfs at barrier release, roughly every
100 ms and at stage end. Brief spikes may fall between samples. Thread
scheduling, random data generation, scheduler tracing, the Python echo
service and host limits all influence the result. This measures one
controlled workload, not an Internet speed or maximum user count.
