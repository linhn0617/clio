# Measurements for tasks.md 7.4

**Result: the gate is not met.** Median time to replay a 5,000-step transcript after a one-step
append was 2.5 s on the quieter run and 3.2 s on the busier one. The gate is 500 ms, so
`design.md` §4 needs to be revisited.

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

