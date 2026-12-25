# Performance

Measured on 25 December 2026 with `scripts/bench.mjs`. **The one-hour sustained target has not been measured:** an attempt was stopped after 5 minutes because the computer ran low on memory. The figures below come from a complete 1-minute run and from that shortened run, so they say nothing about slow memory growth or behaviour over hours.

**Setup.** Laptop with an Intel Core i5-13450HX (16 logical cores) and 16 GB of memory, Windows 11, Docker Desktop 29.2.1 with 7.6 GiB for containers. Client, server and database shared this machine, which was also in use for other work during the 1-minute run. There was no network in between and no TLS.

**Load.** 10 simulated agents sending 50 metrics every 5 s, two simulated open dashboards refreshing every 5 s, and four alert rules evaluated every 2 s. Metric values are synthetic.

## Normal load

| 1-minute run, seen by the client | Requests | p50 | p95 | p99 |
|---|---|---|---|---|
| Ingest one batch (HTTP, checks, insert) | 110 | 6.4 ms | 11.5 ms | 16.4 ms |
| Chart query, last hour | 132 | 2.2 ms | 5.3 ms | 8.3 ms |
| Overview tiles | 22 | 3.7 ms | 8.6 ms | 16.5 ms |
| Host list | 22 | 3.6 ms | 7.9 ms | 11.5 ms |

No request failed. All 5,500 accepted samples were found in the database. Peak memory was 46 MiB for the backend, 52 MiB for PostgreSQL and 14 MiB for nginx; the backend and PostgreSQL each used just over 1 % of one core. With so few requests, p99 is close to the maximum.

**Shortened run (5 min 12 s).** 31,300 samples were stored for 10 agents, never more than 5.001 s apart, without a server error or restart.

## Maximum ingestion

The same 10 agents sending without pauses for 20 s stored about **34,600 samples per second** (13,824 batches, no errors; p50 10 ms, p95 37 ms, p99 64 ms). The backend used 1.3 cores and PostgreSQL 2.6. The per-agent rate limit was raised for this test. Normal load for 10 agents is 100 samples per second.

## Historical queries

Over 8.2 million generated samples (500 series, 5 s apart, 24 h), five repetitions each, seen by the client:

| Query | Median | Slowest |
|---|---|---|
| One host, CPU, 1 h | 14 ms | 17 ms |
| One host, CPU, 24 h | 16 ms | 23 ms |
| Average CPU of all hosts, 24 h | 46 ms | 64 ms |
| Host availability, 24 h | 77 ms | 79 ms |
| Every core of every host, 24 h (170 series) | 915 ms | 1,026 ms |
| Network rate of every interface, 24 h | 964 ms | 1,132 ms |
| Overview tiles | 17 ms | 19 ms |
| Host list | 16 ms | 20 ms |

**Execution plans**, captured with `auto_explain` (`ANALYZE`, `BUFFERS`) from the queries the API really runs:

- *One host, 24 h* (5.8 ms in the database): finds the series through the unique index and reads its samples by primary key.
- *All hosts, 24 h* (88 ms) and *availability* (82 ms): read about 164,000 samples; sorting them spills 5 to 7 MB to temporary files.
- *Overview tiles* (0.4 ms): 80 backward index scans, each reading one row.
- `metric_series` and `hosts` are read sequentially when all hosts are wanted, which is right at 500 and 10 rows.

The cost of a long query grows with the number of samples read. This is what rollups would fix.

## Storage

700 MB for 8.2 million samples, index included: about **85 bytes per sample**. A host with 50 series every 5 s therefore needs about 74 MB per day, or 0.5 GB for the default 7 days.

## Repeat it

```sh
node scripts/bench.mjs --minutes 1     # about 5 minutes in total
node scripts/bench.mjs --minutes 60    # the one-hour target; keep the computer awake
```

It uses a separate stack and removes it afterwards. Results and complete plans are written to `scripts/results/`.
