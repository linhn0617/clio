---
name: verify
description: Use after changing clio's code, schema, hooks or docs, before saying the work is done, committing or opening a PR. Covers the checks CI runs, how to run clio without touching your real index, what to confirm for each kind of change, and what counts as evidence.
---

# Verify a change to clio

Run everything from the repository root.

## Never touch the real index

clio reads `~/.claude`, `~/.codex` and `~/.gemini`, and keeps its index in the user data directory. `index`, `setup`, `install-hook`, `install-mcp`, `forget` and `prune-raw` change the index or the user's own Claude Code settings. Opening an index with a build that has new migrations also changes its schema, and there is no way back.

So run a build only with both variables pointing at a temporary directory:

```sh
T=$(mktemp -d)
go build -o "$T/clio" ./cmd/clio
run() { env HOME="$T/home" XDG_DATA_HOME="$T/data" "$T/clio" "$@"; }
```

Add `</dev/null` to `run recall`: it reads its hook input from stdin and waits forever when nothing closes it.

`XDG_DATA_HOME` moves the index. `HOME` moves the transcripts and the settings files. Setting only one is not enough.

## Checks

| Command | Notes |
|---|---|
| `gofmt -l .` | must print nothing |
| `go vet ./...` | |
| `go test ./...` | about 90 s; use this while working |
| `go test -race -timeout 20m ./...` | what CI runs, on Linux, macOS and Windows; slow in `internal/ingest` |
| `go test -timeout 10m -v -run TestRedactNeighbours ./internal/ingest` | separate CI step, about 45 s; needed after any change to redaction |
| `GOOS=windows CGO_ENABLED=0 go build ./...` | also try `linux`; needed after touching files with build tags |
| `OPENSPEC_TELEMETRY=0 openspec validate --specs` | after editing `openspec/specs/`; optional tool |

Run one package with `go test ./internal/search -run TestName -v`.

## Run it end to end

Tests passing is not enough for a change a user can see. Make a small made-up transcript, never a copy of a real one:

```sh
mkdir -p "$T/home/.claude/projects/-tmp-demo"
cat > "$T/home/.claude/projects/-tmp-demo/11111111-1111-4111-8111-111111111111.jsonl" <<'JSON'
{"type":"user","uuid":"a1","sessionId":"11111111-1111-4111-8111-111111111111","cwd":"/tmp/demo","timestamp":"2026-01-01T10:00:00.000Z","message":{"role":"user","content":"How do we fix the login timeout?"}}
{"type":"assistant","uuid":"a2","parentUuid":"a1","sessionId":"11111111-1111-4111-8111-111111111111","cwd":"/tmp/demo","timestamp":"2026-01-01T10:00:05.000Z","message":{"role":"assistant","model":"claude-opus-4-5","content":[{"type":"text","text":"Raise the login timeout to 30 seconds."}]}}
JSON
run index                     # 1 ingested, 2 messages added
run search "login timeout"    # both messages
run search nosuchword         # no results
run doctor                    # exits 1 here: this transcript has no usage data and the index is tiny
```

The MCP server, over stdin:

```sh
{ printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}' \
  '{"jsonrpc":"2.0","method":"notifications/initialized"}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search","arguments":{"query":"login timeout"}}}'; sleep 3; } | run mcp
```

## What to confirm

| Changed | Confirm |
|---|---|
| `internal/ingest` | Index the same files twice: the second run adds 0 messages. Then `run index --full` and compare the counts. |
| Redaction | `TestRedactNeighbours`, and index a made-up secret: it must be missing from `search`, from `show`, and from the database file itself. |
| `internal/db` migrations | Build the last release, index with it, then open that same temporary index with the new build. A fresh index does not test a migration. |
| `internal/search`, `ask` | `go test ./internal/eval`; try a short word, a Chinese word and a filter. For speed claims, measure before and after on the same index and say how large it is. |
| `internal/mcp` | Call the tool over stdin as above. Check `truncated` and `next` when the answer is cut. |
| `internal/cli` | Run the command, `--help`, and one wrong input; check the exit code. |
| Hooks (`recall`, `file-history`) | Run them with the temporary `HOME`. With no index they must print nothing and exit 0, so they never block Claude Code. |
| `setup`, `install-*` | Run with the temporary `HOME`, then read the settings files there. Run twice: no duplicates. Uninstall: other entries stay. |
| `internal/tui` | Open `run tui` in a real terminal. Tests do not show layout. |
| Behavior described in `openspec/specs/`, `README.md` or `docs/` | Update it in the same PR. |

## Easy to misread

- **Results look right, but from the wrong index.** Without the two variables you are searching your own history.
- **`no results` also exits 0.** Check the output, not the exit code.
- **A secret missing from `search` can still be in the stored raw event.** Check the database file too.
- **Changed parsing or redaction does not reach files already indexed** until `clio index --full`.
- **An installed `clio` is not your build.** Use `"$T/clio"`, not `clio` from `PATH`.

## Evidence

Give the commands you ran and their results, including the end-to-end run for anything a user can see. Say what you did not run and why. Output from your real index can contain private conversations: do not paste it into a PR or issue.
