# Measurements for tasks.md 7.4

**Superseded gate.** The first gate was a median replay of at most 500 ms after a one-step
append to a 5,000-step transcript. It was not met (2.5 s and 3.2 s, below). The maintainer
replaced it with the watcher's replay limit and the four gates now in `tasks.md` 7.4; the old
figures are kept as the reason. **What the new gates show is in the last section.**

## Command

```sh
CLIO_MEASURE=1 go test -count=1 -timeout 60m -run TestMeasureAntigravityAppend -v ./internal/ingest/
```

The test is `internal/ingest/antigravity_measure_test.go`. Without `-race`.

## Input

Synthetic transcript: 5,000 steps, 5.8 MB, about 1,000 bytes of text per step. Of every ten
steps one is user input, five are planner responses with one `view_file` call each, and four are
tool results. A summaries database with one row is present, so each replay includes the copy and
lookup. Each sample is one `IngestFile` call after appending one line, as the watcher does; 200
samples. Generated words are more repetitive than real text.

## Machine

Apple M4, 10 cores, 24 GiB, macOS 26.6, go1.27.5 darwin/arm64. The machine was not idle: other
programs were running during both runs.

## Results

| | Run 1 (busy) | Run 2 (quieter) |
|---|---|---|
| Load average (1 min) at start / end | 11 (about 150 partway) / 15 | 3 / 6 (about 4 to 22 partway) |
| First ingest, empty index | 1.98 s | 1.42 s |
| Median append replay | **3.16 s** | **2.53 s** |
| Minimum | 2.26 s | 2.03 s |
| 95th percentile | 13.0 s | 6.1 s |
| Maximum | 35.8 s | 11.2 s |
| `fts bloat` before appends | ratio 0.7 (13.1 MB / 19.6 MB) | ratio 0.7 (13.1 MB / 19.6 MB) |
| `fts bloat` after 200 appends | ratio 1.9 (38.9 MB / 20.4 MB) | ratio 1.9 (38.9 MB / 20.4 MB) |

After the appends `doctor` still reports `fts bloat` as OK, but the ratio is close to its 2.0
threshold. The index file was 63 MB with a 46 MB `-wal` for 7,800 messages.

Where the time goes within a replay was not profiled.

# With the replay limit

The results above are one replay per append with no limit; they are why the watcher now limits
slow replays (`design.md` §4).

## Command

```sh
CLIO_MEASURE=1 go test -count=1 -timeout 60m -run TestMeasureAntigravityThrottled -v ./internal/ingest/
```

Same transcript and machine. 200 steps are appended, one every 2 s of simulated time, through
the watcher's `Flush` with the real ingester, plus a full `IngestAll` every 60 s as the backstop
does. The clock is real time with idle time skipped, so replay durations are real. The 500 ms
batch window is not simulated, and no fsnotify events are involved.

## Results

| | Run 3 | Run 4 |
|---|---|---|
| Load average (1 min) at start / end | 6 / 9 | 12 / 10 |
| Session length | 6 m 50 s | 6 m 45 s |
| Replays by the watcher (of 200 appends) | 27 | 21 |
| Full backstop replays | 5 | 6 |
| Time replaying, watcher | not separated | 73 s, **18.0%** |
| Time replaying, backstop | not separated | 27 s, 6.6% |
| Time replaying, total | 89 s, 22% | 100 s, 24.6% |
| Longest wait from append to indexed | 24 s | 35 s |
| `fts bloat` after | ratio 1.9 | ratio 0.7 |
| Final index equals from-scratch | yes (7,800 messages) | yes (7,800 messages) |

Run 3 was made before the test reported the two kinds of replay separately, so it cannot be
checked against gate (a). Gates (b) to (d) hold in both runs, and (a) in run 4. The bloat ratio
differs between runs, so one run does not show what it will be; 1.9 is close to the threshold.

# Later runs: concurrent writer, full comparison, bloat over time

Same machine and synthetic transcript, after the watcher learned to retry a given-up replay.
From here "equals from-scratch" compares the session row (title and project path included, both
sides having the same summaries database), messages with `raw_json`, tool calls, targets and
usage: 13,002 rows. Runs 1 to 4 above compared messages only (`seq`, role, content).

## Replay limit, simulated clock (`TestMeasureAntigravityThrottled`)

No other writer: appends happen between replays.

| | Run 5 | Run 6 | Run 7 |
|---|---|---|---|
| Load average (1 min) at start / end | 4 / 5 | 5 / 6 | 6 / 6 |
| Watcher replays, share of the session | 27, 17.2% | 28, 17.2% | 28, 17.1% |
| Backstop replays, share | 5, 3.3% | 6, 3.9% | 4, 2.4% |
| Longest wait from append to indexed | 20 s | 20 s | 19 s |
| `fts bloat` ratio after each replay, min / max / last | 0.66 / 1.95 / 1.91 | 0.67 / 1.95 / 1.29 | 0.67 / 1.95 / 1.91 |
| Equals from-scratch | yes | yes | yes |

## One replay per append (`TestMeasureAntigravityAppend`), no limit

Load 6 / 5. Median 2.32 s, minimum 2.18 s, p95 2.80 s, maximum 10.6 s; first ingest 1.64 s.
`fts bloat` sampled after each of the 200 appends: min 0.66, max 1.95, last 1.91.

## Another writer appending while the watcher runs (`TestMeasureAntigravityConcurrentWriter`)

```sh
CLIO_MEASURE=1 go test -count=1 -timeout 60m -run TestMeasureAntigravityConcurrentWriter -v ./internal/ingest/
```

The real `Run` with fsnotify events and the backstop, on the real clock. A separate goroutine
appends one step per interval for 3 minutes. A replay is "given up" when the file changed
between the read and the commit, so nothing was indexed.

| Interval | Runs | Replays given up (most in a row) | Longest wait from append to indexed |
|---|---|---|---|
| 10 s | 2 | 0, 0 | 14 s, 16 s |
| 2 s | 2 | 1, 2 (1) | 16 s, 17 s |
| 200 ms | 1 | 230 (135) | **1 m 55 s** |

At 200 ms only two states of the index were seen: the one before the writer started and the one
after it stopped. A write lands during every read and parse, so no replay can commit, and the
wait grows with how long the writer keeps going. Retrying does not help; the watcher only keeps
the cost down (230 attempts in 3 minutes, each given up before the write to the index). The
final index and the share of time spent were not checked in these runs. (An earlier version of
this test appended from the goroutine that polled the index, which a commit could block; its
figures are not reported.)

## Why the bloat ratio differed between runs

Sampled after every replay, the ratio rises and then falls back, over and over: from about 0.7
up to 1.95, with 10 or 11 falls of more than 0.2 in a limited run and 66 in the run of one
replay per append. So the figure at the end of a run depends on where in that cycle it stopped,
which is why one run showed 1.9 and another 0.7. The falls are presumably FTS5 merging away the
segments that rewrites leave behind (nothing on this path runs `optimize`); that was not traced.

## The gates of `tasks.md` 7.4

| Gate | What was measured | Result and limits |
|---|---|---|
| (a) watcher replays take at most 20% of the session | Simulated clock, 200 appends every 2 s | Held: 18.0% (run 4), 17.1 to 17.2% (runs 5 to 7). Full passes are reported beside it, not counted. Not measured with a concurrent writer or with real text |
| (b) every appended step indexed within 45 s | Both tests above | Held at one append per 2 s (at most 24 to 35 s simulated in runs 3 and 4, 20 s in runs 5 to 7, 17 s with a real writer) and per 10 s. **Not met** when appends are closer together than one read and parse: 1 m 55 s at 200 ms, bounded only by the writer pausing |
| (c) the final index equals a from-scratch ingest | Simulated clock | Held in runs 5 to 7 with the full comparison. Not compared after the concurrent-writer runs |
| (d) `fts bloat` under 2.0 | Sampled after every replay, runs 5 to 7 and the append run | Held, peak 1.95, on this synthetic transcript. The margin is small and other content was not measured, so it is not a guarantee |

On 2026-12-26 the maintainer decided the gate: (b) is required at one append per 2 s or slower,
and the lag under faster continuous appends is a known limit (`design.md` §4). `tasks.md` 7.4 is
ticked on that basis; the results above are unchanged.
