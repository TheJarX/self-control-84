# Projects and tasks

## Efforts

A repository holds many efforts under `.ctrl84/efforts/<id>/`. Each one has `plan.md`, `name`, and `tasks/`. Approving the plan in a repository that already has a commit creates git branch `ctrl84/<id>` and worktree `.ctrl84/worktrees/<id>`. Every task agent for that effort runs in that worktree and commits on that branch. If the directory is not a git repository, or it has no commit yet, the same approval runs the agents in the project directory. The chat says so. A branch is not created until there is a commit. Any other git error leaves the plan and the pending proposal untouched; the error is shown and no agent starts.

## Layout

```text
.ctrl84/
  plan.md
  permissions.yaml
  config.yaml
  tasks/
    TASK-001.md
  efforts/
    <effort-id>/
      name
      plan.md
      tasks/
        TASK-001.md
  worktrees/
    <effort-id>/
```

The root `plan.md` and `tasks/` are legacy project-level locations. The dashboard and the effort orchestrators use the copies under `efforts/<id>/`.

`config.yaml` in a new project looks like this:

```yaml
default_traits:
  - LocalDev
agent:
  max_turns: 40
  parallel: 1
```

`default_traits` is copied onto each task you spawn from the dashboard, and onto each task the orchestrator creates when you accept a plan. `max_turns` is how many times that agent may call the model before it stops and marks the task failed. `parallel` is how many of that effort’s goals may be `pending`, `in_progress`, or `blocked` at once. It does not limit other efforts. Missing or less than 1 means one. Values above 8 are treated as 8. `true` is not a value. There is no trait picker in the dashboard. Edit this file to change the default. An existing project picks up one-at-a-time without adding the key.

Set `agent.worktree` to `true` to give each task its own git worktree:

```yaml
agent:
  max_turns: 40
  worktree: true
```

The default is false. When it is true, starting a task that is not part of an effort runs `git worktree add .ctrl84/worktrees/TASK-001 HEAD`. File tools and commands use that directory, so they do not write the main checkout. The task file, permissions, and `plan.md` stay in the main `.ctrl84/`. If the directory is not a git repository, or the worktree command fails, the task is marked `failed` and no agent starts. The worktree is left in place after the agent finishes. Remove it with `git worktree remove` when you are done. `ctrl84` does not edit `.gitignore`. This setting currently has no effect from the dashboard because every dashboard-spawned task belongs to an effort and uses the effort worktree.

A new `plan.md` is:

```markdown
# Plan

## Goals

## Notes
```

Init will not replace a `plan.md` that is already there.

## Task file

One agent works on one task. The agent does not create more tasks. Spawn writes a file like:

```markdown
---
id: TASK-001
title: Fix auth token refresh
status: in_progress
agent: agent-0123abcd
created: 2026-12-04
traits: [LocalDev]
effort: fix-login
---

## Goal
Fix auth token refresh

## Progress
- [ ] Fix auth token refresh

## Summary
```

The title is the first line of the goal, cut at 80 characters. The id is the next `TASK-###` number in that `tasks/` directory.

Status moves through `pending`, `in_progress`, `blocked`, `done`, and `failed`. `blocked` means the agent is waiting on an approval. `done` is only set by the agent's `finish` tool, which also fills Summary. If the process exits without finishing, or you quit the dashboard while it is running, the status becomes `failed`.

The agent can rewrite its own checklist with `update_task`. That is the supported way to record progress. `update_task` may set the task to `in_progress` and change the checklist. It cannot set `pending`, `blocked`, `done`, or `failed`; those statuses are owned by ctrl84. A general file write is not how it should edit its task file.

## What the agent can call

The model only receives these tools:

| Tool | Effect |
| --- | --- |
| `read_file` | Read a short text file inside the work root. A file longer than 80 lines is not returned. |
| `list_dir` | List one directory. |
| `search` | Substring search of project text files. Skips `.git` and `.ctrl84/worktrees`, resolves symlinks, skips files that land outside the project, skips binaries, caps at 50 hits, and truncates long lines. This is how an edit is located. |
| `write_file` | Create a file with `content`, or replace one exact `old` substring with `new`. `old` must match once. `content` is ignored when `old` is set. Writes anywhere under `.ctrl84/` are denied. |

To change an existing file, the agent calls `search` and then `write_file` with the matched text as `old`. It does not read the whole file first. `content` is for a new file or a short replacement.
| `run_command` | Run an argv array. |
| `bash` | Run a shell command with a timeout. Shell syntax always takes the destructive confirmation. |
| `update_task` | Set this task to `in_progress` and change its checklist. |
| `finish` | Mark the task done and write the summary. |

`run_command` does not start a shell. Its working directory is the work root: the effort worktree when there is one, otherwise the project root. Output is redacted, then cut at 32KiB before it is sent back to the model or stored in the log.

Reads and writes outside the project raise an approval request. Writes anywhere under `.ctrl84/` are denied outright to task agents; plan and task metadata changes go through the orchestrator or the dashboard. Pipes, redirects, and `sh -c` are available only through the `bash` tool, and every shell-syntax command takes the destructive confirmation.

When a task finishes, the agent writes one summary line for the orchestrator: the task id, the title, and the finish summary. That line is redacted before it is stored.

## Processes

The dashboard starts each task as:

```text
ctrl84 agent --task .ctrl84/efforts/<effort-id>/tasks/TASK-001.md --session <id> --db <state.db> --config-dir <dir> --work-root <work-root>
```

You do not need to run that yourself. Stdout and stderr from the child go to `~/.config/ctrl84/logs/` so they do not fight the full-screen UI. The transcript you see in the agent view is the redacted log in SQLite.
