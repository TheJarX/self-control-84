# Architecture

`ctrl84` is one Go module, `github.com/thejarx/self-control-84`. The TUI is Bubble Tea, Lip Gloss, and Bubbles v2 (`charm.land/...`). Runtime state is SQLite through `modernc.org/sqlite`, which builds without cgo. Project data is files under `.ctrl84/`.

## Processes

The dashboard is the parent. Task agents and orchestrators are child processes of the same binary, each in its own process group.

```text
ctrl84                  dashboard
  ctrl84 agent          one process per task
  ctrl84 orchestrator   one process per open effort
```

They share `~/.config/ctrl84/state.db`. The parent polls it about every 200ms to refresh the screen. A child that needs approval inserts a row and polls until the dashboard sets the status. The same pattern is used for plan proposals. When the orchestrator is building, it inserts a `spawn_requests` row and the dashboard starts that task on a later poll. The orchestrator process does not exec the agent. The dashboard calls `Wait` on each child so exited processes are reaped.

The child does not inherit the terminal. Its stdin is `/dev/null`, and its stdout and stderr go to `~/.config/ctrl84/logs/`. The model transcript is the SQLite log, not that file.

## Packages

| Package | Responsibility |
| --- | --- |
| `cmd/ctrl84` | `ctrl84`, `init`, `agent`, and `orchestrator`. |
| `internal/tui` | Screens, the effort chat, and the decision to start a child. |
| `internal/project` | Init, the registry, and path expansion. |
| `internal/plan` | Read `## Goals` and write `plan.md` after confirmation. |
| `internal/task` | Parse and rewrite task markdown. |
| `internal/permissions` | Traits, destructive rules, and session-grant checks. |
| `internal/executor` | Run an argv array after the permission check, then redact the output. |
| `internal/redact` | The scrubber used by logs, previews, and tool results. |
| `internal/diff` | Unified diffs and binary-file previews for approvals and plan proposals. |
| `internal/effort` | Effort directory names, plan and task paths, and naming suggestions. |
| `internal/paths` | Shared `.ctrl84` path helpers. |
| `internal/model` | The OpenAI-compatible chat client. The orchestrator streams text tokens. Task agents still use one non-streaming response. |
| `internal/store` | SQLite schema, agents, logs, approvals, chat, proposals, and spawn requests. |
| `internal/agent` | The task loop, the orchestrator chat, the build loop, and process spawn. |

## Database

A new database is schema version 10. Version 10 recreates `permission_suggestions` with a unique key on `(project_path, effort_id, rule_key)`, and creates that table for databases that were stamped 9 without it. Version 9 first introduced `permission_suggestions`. Version 8 adds a unique index on `spawn_requests.task_path` for idempotent spawning. Version 7 added `effort_id` on `orchestrators` and `chat_messages`, so each effort has its own orchestrator and transcript. Older files are migrated in place. Version 2 added `orchestrators`, `chat_messages`, and `plan_proposals`. Version 3 added `project_grants`. Version 4 adds `activity` and `phase` on `orchestrators`, and the `spawn_requests` table the dashboard uses to start tasks the orchestrator has created. Version 5 adds `draft` on `orchestrators`, the in-progress orchestrator reply. When an orchestrator is marked ended, that draft is cleared. Version 6 adds `user_questions` for `ask_user_question`.

The tables are `agents`, `log_lines`, `permission_requests`, `session_grants`, `project_grants`, `orchestrators`, `chat_messages`, `plan_proposals`, `spawn_requests`, `user_questions`, and `permission_suggestions`. Session grants are deleted on quit. Project grants stay.

On startup, an agent or orchestrator still marked running whose pid is gone is marked failed. For a task agent, the task file is updated to `failed` as well.

## Build cache

The Makefile sets `GOMODCACHE` and `GOCACHE` to `.cache/go/` and that directory is gitignored. `go 1.26.0` in `go.mod` selects the toolchain. Do not run `go env -w` for this repo. A plain `go test` outside `make` still will not replace the system Go. It will download the toolchain into the default module cache instead of `.cache/go/`.
