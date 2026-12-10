# Development

This is the guide for changing `ctrl84`. The other files in `docs/` describe the program a person runs. [Architecture](architecture.md) is the map of processes, packages, and tables. A few spec items are not built: per-project orchestrator and coding-agent model overrides editing in the Settings UI, global permission grants, container isolation, MCP, and custom layouts. Guides describe what the code does today.

## Build and test

Go 1.26 is selected by `go.mod`. The Makefile pins `GOMODCACHE` and `GOCACHE` to `.cache/go/`, which is gitignored. Leave the system Go install alone. Do not set those paths with `go env -w`.

```shell
make build
make test
```

`make build` writes `bin/ctrl84`. `make test` runs `go test ./...` with the repo caches. A plain `go test` still works, and it downloads the toolchain into the default module cache instead of `.cache/go/`. The first build needs a network when the toolchain is not already cached.

## Run against a throwaway config

The dashboard reads `~/.config/ctrl84/` unless you pass `--config-dir`. Use a temp directory when you want a clean registry and database.

```shell
make build
mkdir -p /tmp/ctrl84-dev
bin/ctrl84 init --config-dir /tmp/ctrl84-dev /path/to/project
bin/ctrl84 --config-dir /tmp/ctrl84-dev
```

Put `model.base_url` and `model` in that directory's `config.yaml`. Set `CTRL84_API_KEY` in the environment when the endpoint needs a key. The key is not written into the yaml and it is not logged.

The dashboard starts task agents and the orchestrator. You do not launch those commands yourself in normal use. Their stdout and stderr go to `<config-dir>/logs/`. The chat transcript and the agent log on screen come from SQLite, not from those files.

## Where a change goes

| Change | Where |
| --- | --- |
| Screen, keys, polling | `internal/tui` |
| Task loop, orchestrator loop, process spawn | `internal/agent` |
| Chat completion and token streaming | `internal/model` |
| Tables and migrations | `internal/store` |
| Traits, destructive rules, grants | `internal/permissions` |
| Scrubbing secrets before they are stored | `internal/redact` |
| Unified diffs and binary previews | `internal/diff` |
| Effort names, paths, and suggestions | `internal/effort` |
| Shared `.ctrl84` path helpers | `internal/paths` |
| `plan.md`, task files, init, registry | `internal/plan`, `internal/task`, `internal/project` |

`cmd/ctrl84` only parses flags and starts one of those paths. The commands are `ctrl84`, `ctrl84 init`, `ctrl84 agent`, and `ctrl84 orchestrator`.

The dashboard, each task agent, and each orchestrator are separate processes of this binary. They share one SQLite file. A child writes a row. The dashboard polls and draws it. The child polls when it is waiting for a decision, such as an approval or a plan proposal.

The dashboard poll is 200ms. While an orchestrator reply is streaming, that poll is 50ms. The orchestrator writes its live text to `orchestrators.draft` about every 80ms, then stores the finished Markdown in `chat_messages` and clears the draft in one transaction. Task agents still wait for a full `Complete` response.

When a feature needs both processes, add the column or table in `internal/store`, write it from the child, and read it from the poll in `internal/tui`. Keep the model transcript in SQLite. The log files under `logs/` are for crashes.

## Model client

`internal/model.Client` posts to `{base_url}/chat/completions`.

- `Complete` is one JSON response. Task agents use it.
- `Stream` sets `"stream": true` and reports text fragments. The orchestrator uses it. Tool-call fragments are assembled into the returned message and are not sent to the chat pane.
- A body that is a normal completion object is accepted as one fragment, so an endpoint that ignores `stream` still answers.

Tests live in `client_test.go` and use `httptest`. Orchestrator tests do the same and then watch `ChatView` for the draft and the committed line.

## Schema changes

A new database is created from the `schema` string in `internal/store/store.go`. An existing file is upgraded in `migrate`.

1. Add the column or table to `schema`, and raise the version inserted there.
2. Add a `schemaVN` statement that upgrades the previous version.
3. Run that statement from `migrate` when `version < N`, then set the stored version and the local `version` variable.
4. Open an older database file in `store_test.go` and check the new shape.
5. Update the database section in [Architecture](architecture.md).

`SetOrchestratorStatus` clears `draft` when the row is marked ended. `Reap` uses that path for a dead pid.

## TUI

Imports are `charm.land/bubbletea/v2`, `charm.land/bubbles/v2`, and `charm.land/lipgloss/v2`.

`View` returns a `tea.View`. The alt screen and cell-motion mouse mode are fields on that view. Key events arrive as `tea.KeyPressMsg`. `tea.Quit()` is a message. Return it from a command, as `quit` does after it stops the session's children.

Tests construct a `Model` and call `Update`, `onKey`, or a render helper. They do not open a terminal. `TestTranscriptShowsDraftOnce` is the pattern for a chat drawing change.

## Docs

User-facing behavior goes in the matching guide: getting started, dashboard, projects and tasks, permissions, or orchestrator. Process and schema facts go in `architecture.md`. This file is for the workflow and the invariants above. When a change alters what a person sees, update the guide in the same change. The PRD stays the spec. Do not describe an unbuilt spec item as if it already runs.

## Git hooks

Versioned hooks live in `.githooks/`. Install them once after cloning:

```shell
make setup-hooks
```

| Hook | When | What it does |
| --- | --- | --- |
| `commit-msg` | Before recording a commit | Validates the subject follows Conventional Commits. |
| `pre-commit` | Before recording a commit | Checks for whitespace errors, conflict markers, and that staged `.go` files are `gofmt`-clean. |
| `pre-push` | Before pushing | Clears Git's hook environment, then runs `make verify` (format check, vet, full test suite, build). |

### Conventional Commits

Subject format:

```
type(optional-scope)!: description
```

- **Types:** `build`, `chore`, `ci`, `docs`, `feat`, `fix`, `perf`, `refactor`, `revert`, `style`, `test`.
- **Scope:** lowercase alphanumeric with `.`, `_`, `-`, `/` (e.g., `agent`, `tui`, `store`).
- **Breaking change:** add `!` before the colon.
- **Description:** non-empty, keep under 72 characters.

Git-generated merge and revert messages are allowed automatically.

### Verifying locally

```shell
make verify    # fmt-check → vet → test → build
make fmt       # format all Go source
make fmt-check # check without modifying
```

### Bypassing hooks

Hooks can be skipped with `--no-verify`, but this should be rare. CI will enforce the same checks.

## CI

Every push to `master` and every pull request runs on GitHub Actions:

| Job | What it runs | Notes |
| --- | --- | --- |
| `verify` | `make verify` | Format check, vet, full test suite, build. |
| `race` | `go test -race ./...` | Detects data races (300s timeout). |
| `tidy` | `make tidy-check` | `go mod tidy` is a no-op on a clean tree. |
| `commit-lint` (PR only) | Validates each commit | Follows the same Conventional Commits rules as the local hook. |
