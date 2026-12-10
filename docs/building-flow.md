# Building Flow

How the harness works from effort creation to build completion.

---

## 1. Effort created

`effort.Create(root, name)` writes:

```
.ctrl84/efforts/<id>/
  name        # display name
  plan.md     # empty template: "# Plan\n\n## Goals\n\n## Notes\n"
  tasks/      # directory for task files
```

The TUI opens the effort, which starts the orchestrator subprocess:

```
ctrl84 orchestrator --project <root> --session <id> --db state.db --config-dir <dir> --id orch-xxx --effort <id>
```

## 2. Orchestrator loop

The orchestrator polls every 200ms. On each tick it:

1. **Checks phase** from SQLite (`orchestrators.phase` column). If `"building"`, calls `advanceBuild()`.
2. **Checks for unread messages** (`chat_messages` where `consumed=0` and `role IN ('user','summary')`). If none, clears transient activity and sleeps.
3. **Handles a message** — the orchestrator calls the model with chat history and tools (`read_file`, `list_dir`, `search`, `propose_plan`, `ask_user_question`).

The phase starts at `"planning"`. The model can propose plan changes via `propose_plan`.

## 3. Plan proposal

When the model calls `propose_plan(markdown)`:

1. The orchestrator validates the markdown is non-empty.
2. It computes a unified diff against the current effort plan.
3. It inserts a row into `plan_proposals` with `status="pending"`.
4. It polls SQLite waiting for the dashboard to resolve it to `"approved"` or `"denied"`.

## 4. Plan approval — two paths

### Path A: `a` key on the Plan row (dashboard → agent.AcceptProposal)

The TUI calls `agent.AcceptProposal(db, root, effortID, orchID, proposal)`, which:

1. Validates the proposal is pending and belongs to this effort.
2. Parses the proposal body — must have `## Goals` with at least one `-` item.
3. Reads the current plan file so it can restore it on failure.
4. Calls `PrepareEffortWorktree(root, effortID)` — creates git branch `ctrl84/<id>` and worktree at `.ctrl84/worktrees/<id>` (or returns in-place if no commit exists).
5. Writes the new plan atomically (temp file + rename).
6. Resolves the proposal to `"approved"` in SQLite.
7. Sets the orchestrator phase to `"building"`.

### Path B: User types "build it" in chat (orchestrator process → StartBuild)

The orchestrator's `handle` function detects the user message matches `wantsBuild()`. It calls `beginBuild()` → `StartBuild()`:

1. Checks for pending proposals. If one exists, calls `AcceptProposal` (same as Path A).
2. If no pending proposal, loads the current plan from disk and validates it has goals.
3. Prepares the effort worktree.
4. Sets the orchestrator phase to `"building"`.

**Result:** Phase is now `"building"`. The plan file on disk is the authoritative plan.

## 5. Build loop

On every poll while phase is `"building"`, the orchestrator calls `advanceBuild()`:

1. **Loads the plan** from the effort's `plan.md` file.
2. **Loads existing tasks** from the effort's `tasks/` directory (reads all `.md` files).
3. For each goal in the plan's `## Goals` list, calls `classifyGoal()` to determine its state:

| State | Condition |
|-------|-----------|
| `goalDone` | A related task file has `status: done` |
| `goalRunning` | A related task has status `pending`, `in_progress`, or `blocked` |
| `goalBlocked` | A related task failed, and it was already a retry (`Previous attempt failed:` prefix) |
| `goalRetry` | A related task failed, but it was the first attempt (no retry prefix) |
| `goalReady` | No related task exists yet |

4. For `goalReady` and `goalRetry`:
   - Checks the parallel cap (`agent.parallel` from `.ctrl84/config.yaml`, defaults to 1).
   - Generates a new agent ID.
   - Creates a task markdown file in the effort's `tasks/` directory with `status: pending`, the resolved model name/URL, and the goal text.
   - Inserts a `spawn_requests` row with `status: "pending"`.
   - Sets orchestrator activity to `"tool:spawn_task"`.

5. For `goalRetry`, the goal text gets `\n\nPrevious attempt failed:\n<summary>` appended, so the retry agent can see what went wrong. A second failure produces `goalBlocked`.

6. If every goal is done:
   - Sets phase to `"built"` and posts `"The plan is built."` to the chat.
   - Generates a completion report (`.ctrl84/efforts/<id>/completion.md`).
   - The report includes a deterministic checklist of goals and task summaries.
   - The orchestrator model is called once to enrich it with "What has been done", "Why", and "How" sections. On model failure the deterministic version is kept.

### Orphaned task reconciliation

Before classifying goals, `advanceBuild()` checks every pending task file:

- If it has a live agent or a pending spawn request, it's left running.
- If it has neither, a fresh spawn request is inserted for that task.
- This recovers from crashes between task creation and spawn insertion, or after a dashboard restart.

### Build resumption on restart

When a new orchestrator starts for an effort, it checks if a previous orchestrator was in `building` phase with unfinished tasks. If so, it resumes building instead of starting in `planning`. The previous orchestrator's phase is recovered from the database.

## 6. Agent spawning

The dashboard polls SQLite every 200ms and calls `loadSnap()` → `kickSpawns()`:

1. Queries all pending spawn requests (`spawn_requests WHERE status='pending'`).
2. For each spawn not yet started:
   - Loads the task file. If its status isn't `pending`, skips it (another agent may have already started it).
   - Atomically claims the spawn via `ClaimSpawn()` (only one dashboard process can claim it).
   - Calls `launch()` which:
     - Sets task status to `in_progress` and writes it.
     - Prepares the effort worktree (idempotent, reuses existing).
     - Starts a subprocess: `ctrl84 agent --task <path> --session <id> --db state.db --config-dir <dir> --work-root <worktree>`.
     - Spawns a goroutine that calls `cmd.Wait()` to reap the process.
   - On success, marks the spawn as started locally to avoid duplicate processing.

Spawn requests use a unique index on `task_path`. `InsertSpawn` is idempotent: it resets a pending/failed spawn to pending but leaves a freshly claimed (`started`) spawn alone.

## 7. Agent execution

The agent subprocess:

1. Loads the task file, project config, and permissions.
2. Resolves the effective model config (global default → project override for the "agent" role).
3. Creates a model client and runs a tool loop (max 40 turns by default).
4. Tools: `read_file`, `list_dir`, `search`, `write_file`, `run_command`, `bash`, `update_task`, `finish`. An edit is a `search` followed by `write_file` with `old` and `new`. `read_file` does not return a file longer than 80 lines.
5. Receives a context-rich goal prompt including:
   - Task ID and title
   - Effort name and workspace path
   - Sibling goals from the effort plan
   - A structured finish contract (outcome, files changed, decisions, verification)
6. When it calls `finish(summary)`:
   - Writes the task file with `status: done` and the summary.
   - Updates the SQLite agent row to `done`.
   - Inserts a chat message with `role: summary` so the orchestrator picks it up.
7. If it crashes or is killed, the dashboard's `Reap` function (called on every poll) detects the dead PID, marks the agent `failed`, and updates the task file.

## 8. Orchestrator consumes summaries

On the next poll, the orchestrator sees the unread summary message. Its `handle` function:

1. Detects `trigger.Role == "summary"`.
2. Calls the model with the summary text and the instruction "Stay quiet. Call propose_plan only if the goals should change."
3. If the model produces text, it's stored as a hidden `note` (not shown in the chat transcript).
4. If the model calls `propose_plan`, it appears as a normal proposal.

## 9. Goal progression

On the next `advanceBuild()` poll, `classifyGoal` sees the task's `status: done` and marks the goal `goalDone`. When all goals are done, the phase becomes `"built"`.

During building, intermediate task summaries are skipped — the build loop (`advanceBuild()`) handles goal tracking by reading task files directly.

## 10. Post-build

When the last goal finishes:

1. The build loop posts a completion message to chat with goal counts.
2. The orchestrator phase is set to `"built"`.
3. A completion report is generated:
   - **Deterministic fallback**: goal checklist and task summaries.
   - **Model enhancement**: the orchestrator is called once with a completion prompt to produce What / Why / How / Evidence sections. On failure the deterministic version is kept.
   - Written to `.ctrl84/efforts/<id>/completion.md`. The chat limit does not shorten this file. Task summaries are copied in full.
4. The outcome screen (press `o` or select **Review results**) renders the report.

### Durable built state

The built status is derived from the effort's plan and task files, not from the orchestrator process. After closing and reopening ctrl84, a completed effort still shows **Continue**, **Fork**, and **Review results**. No live orchestrator is required for Review or Fork; Continue can start or reuse one.

Active writers suppress built actions even if stale done records exist.

### Post-build actions

From the Goals section (when the effort is durably built):

- **Continue this effort** — resets to `planning` so the user can propose further changes without losing the existing plan or tasks.
- **New effort from this one** — creates a fork with:
  - Parent effort ID reference.
  - Copy of the parent completion report as `context.md`.
  - Fresh plan with no active goals.
  - Worktree branched from the parent effort's branch.
- **Review results** — opens the scrollable completion report.
- **Permission suggestions** — when the build completes, permission requests approved multiple times during the effort are analyzed and presented as suggested project rules:
  - **`cap` kind**: an existing capability (`go.test`, `npm.run`, etc.) that was repeatedly approved can have its `confirm` changed to `never`.
  - **`argv` kind**: an exact-argv command that was approved multiple times can become a new project capability with `confirm: never`, added to the `LocalDev` trait.
  - Destructive, shell, denied, and secret-containing requests are excluded.
  - Existing project grants and already-allowed capabilities are not suggested again.
  - `a` accepts and atomically updates `.ctrl84/permissions.yaml`; `d` dismisses. Decisions persist across restarts.
  - Press `P` to open the suggestion review screen from the effort view.

### Status bar

A one-line bar at the bottom of the work pane shows:

```
building · starting a task | 2/4 goals · 50% | 1 active | 1 attention
```

On narrow terminals it collapses to essential information.

### Visual dividers

Consistent dim-style separators:

- Wide effort view: full-height vertical `│` between the work list and chat.
- Narrow effort view: full-width horizontal `─` between the work list and chat.
- Chat pane: horizontal `─` between the transcript and the status/input area.
- Home screen: horizontal `─` between the stat grid and the project list.

---

## State diagram

```
        ┌──────────────────────────────────────────────┐
        │  User creates effort → orchestrator starts   │
        │  Phase: planning                              │
        └──────────┬───────────────────────────────────┘
                   │
         ┌─────────▼──────────┐
         │  Model proposes     │
         │  plan via tool      │
         └─────────┬──────────┘
                   │
         ┌─────────▼──────────┐
         │  User approves (a)  │
         │  or types "build"   │
         │  ── AcceptProposal  │
         │  ── Phase: building │
         └─────────┬──────────┘
                   │
         ┌─────────▼──────────┐     ┌─────────────────┐
         │  advanceBuild()    │────▶│  classifyGoal()  │
         │  loops every 200ms │     │  per goal:       │
         └─────────┬──────────┘     │  ready/running/  │
                   │                │  done/retry/     │
         ┌─────────▼──────────┐     │  blocked         │
         │  Create tasks for   │     └─────────────────┘
         │  ready goals        │
         │  Insert spawn_req   │
         └─────────┬──────────┘
                   │
         ┌─────────▼──────────┐
         │  Dashboard polls   │
         │  spawn_requests     │
         │  → launches agent   │
         │  subprocess         │
         └─────────┬──────────┘
                   │
         ┌─────────▼──────────┐
         │  Agent runs tools,  │
         │  calls finish()     │
         │  → summary in chat  │
         └─────────┬──────────┘
                   │
         ┌─────────▼──────────┐
         │  advanceBuild()     │
         │  sees done goal     │
         │  → next goal        │
         └─────────┬──────────┘
                   │
         ┌─────────▼──────────┐
         │  All goals done     │
         │  Phase: built       │
         │  "The plan is built."│
         └─────────────────────┘
```

## Key files and tables

| What | Where |
|------|-------|
| Effort plan | `file: .ctrl84/efforts/<id>/plan.md` |
| Plan proposal | `db: plan_proposals (pending/approved/denied)` |
| Orchestrator phase | `db: orchestrators.phase (planning/building/built)` |
| Task definition | `file: .ctrl84/efforts/<id>/tasks/TASK-###.md` |
| Agent runtime | `db: agents (in_progress/done/failed/blocked)` |
| Spawn queue | `db: spawn_requests (pending/started/failed)` |
| Orchestrator activity | `db: orchestrators.activity (thinking/tool:name/error)` |
| Goal classification | Derived from plan.md + task files at each `advanceBuild` poll |
| Completion report | `file: .ctrl84/efforts/<id>/completion.md` |
| Permission suggestions | `db: permission_suggestions (pending/accepted/dismissed)` |
| Fork context | `file: .ctrl84/efforts/<id>/context.md` |
| Fork parent reference | `file: .ctrl84/efforts/<id>/parent` |
| Model config | Global `~/.config/ctrl84/config.yaml` + project `.ctrl84/config.yaml models:` |