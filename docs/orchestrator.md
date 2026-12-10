# Orchestrator

Each effort inside a repository has one orchestrator. A bug, a feature, and an epic are efforts. The orchestrator reads that effort's plan and the summaries of its tasks. It does not read other efforts. It does not run arbitrary commands or write source files. It does not exec a task agent. After you accept the plan, or tell it to build, one shared acceptance routine creates the effort worktree, writes the effort plan, and the dashboard starts one task agent per goal in that worktree, or in the project directory when there is no commit yet.

## When it starts

The first time you open an effort in a dashboard session, `ctrl84` starts:

```text
ctrl84 orchestrator --project <root> --session <id> --db <state.db> --config-dir <dir> --id orch-… --effort <effort-id>
```

That happens only when `model.base_url` and `model` are set. Otherwise the plan still opens, the note names the config file, and the chat status line says the orchestrator is not running.

Going back to the effort list does not stop it. Opening the same effort again reuses the running process. Quitting the dashboard stops it with the other children.

It polls SQLite about every 200ms. It calls the model when there is a new user message or a new task summary. While a build is running it also checks the goals on that same poll, even when nobody has written.

## Chat

The chat is the right side of the effort view. Press `c` or `tab` to focus it, type, and press Enter. An empty line is not sent. The line is redacted before it is stored. It shows up in the transcript immediately, with your text as you sent it, including any `@path` tokens.

The reply grows in the pane while the model is writing. A dim cursor sits at the end of that live text. Tool rounds do not keep a partial line: text from a turn that calls a tool disappears, and the status line names the tool instead. What is stored is the finished Markdown, rendered when the screen is drawn. Headings, lists, and fenced code are styled. The colored rendering is not what is stored. Task summaries are not chat lines, and they are not shown while they stream.

A fenced block longer than 4 lines is not stored. A reply that is that block, or a short note telling you to create the file yourself, is stored as one sentence: add the change as a goal and build. A longer explanation keeps the surrounding text and replaces the block with `(omitted N lines)`. A reply longer than 2000 characters is cut and ends with `(truncated)`. The same limit is applied to the live draft. Tool results and `propose_plan` markdown are not cut. When you ask for a file, the orchestrator is supposed to call `propose_plan` instead of pasting the contents.

The status line under the transcript is how you can tell the message was stored and what the orchestrator is doing. See [Dashboard](dashboard.md) for the words it uses and for scrolling, maximize, and `@`.

If you write `@main.go`, and that file exists, the text sent to the model adds an instruction to `read_file` that path. The file contents are not inserted. A missing path is left as text and is not added to the instruction.

## Quiet after a task

When a task agent finishes, it stores one summary: task id, title, and finish text. The orchestrator reads that summary once.

The instructions tell it to stay quiet unless the goals should change. If it only produces chat text for a summary, that text is stored as a note and is not added to the on-screen transcript. If it calls `propose_plan`, the proposal shows up in the Plan section, labeled `proposed`.

## Changing the plan

`propose_plan` sends the full replacement markdown. The orchestrator does not write `plan.md` on its own. One shared acceptance routine writes it after you confirm, whether you confirm with the `a` key or the build phrase.

The proposal row shows a unified diff of the current effort `plan.md` and the new markdown. The screen colors removed and added lines. The stored preview is plain text and is redacted.

- `a` writes the new markdown to `.ctrl84/efforts/<effort-id>/plan.md` and tells the orchestrator the proposal was approved.
- `d` leaves the file unchanged and tells the orchestrator it was denied.

There is no session grant for a plan write. Each proposal is its own confirmation.

The system prompt tells the orchestrator to keep a `## Goals` list and to call `propose_plan` only when those goals should change. The dashboard lists the `-` items under that heading. A file without the heading is shown as unstructured text.

`propose_plan` during a build still waits for `a` or `d`. The build does not rewrite goals on its own.

## Accepting a plan

`a` on the plan row writes the proposed markdown and starts the build. You can also tell the orchestrator `build`, `build it`, `start building`, `start the build`, `go ahead and build`, or `ship it`. That accepts a pending proposal if there is one, writes the plan, and starts the build. The model has no `start_build` tool; the phrase is handled deterministically only when the message comes from you. `d` leaves the file unchanged. A repository with a commit gets branch `ctrl84/<effort>` and a worktree. If that branch already exists, the worktree attaches to it. A directory with no git repository, or no commit yet, runs the agents in the project directory, and the chat says `No commit yet, so this effort runs in the project directory.` Any other git error leaves the plan and the pending proposal untouched, starts no agent, and shows that git error.

While the phase is `planning`, the orchestrator does not start task agents. `n` still starts one yourself.

## Build loop

`building` is a loop in the orchestrator process. It reads the goals and continues until every goal is finished or a goal needs you.

- One task per goal. The task goal is the goal text. The trait is the project's `default_traits`. The task file is created with the same writer `n` uses.
- The orchestrator inserts a `spawn_requests` row. It does not exec the agent binary. The dashboard poll starts the process in the effort’s worktree, or in the project directory when the effort has no commit. Quit still stops those children.
- How many goals run at once is `agent.parallel` in `.ctrl84/config.yaml`. Missing or less than 1 means one. Values above 8 are treated as 8. Further goals wait.
- A goal that already has a `pending`, `in_progress`, or `blocked` task is not started again. A second poll does not duplicate it.
- A goal with a `done` task is finished.
- A goal whose task `failed` may get one follow-up. The follow-up goal is the original text, then a blank line, then `Previous attempt failed:`, then the failure summary. A second failure stops that goal, posts `Blocked on goal: …` once, and does not spawn again.
- Task agents still have no tool to create tasks.
- When every goal is finished, the orchestrator posts `The plan is built.`, sets the phase to `built`, and goes quiet. A new build needs either another accepted proposal or the build phrase. The completion report for Review results is written in full from the plan and the task summaries. The chat limit does not shorten that file.

## Questions

`ask_user_question` takes a question and two to six options. The orchestrator waits until you answer. The chat shows a card. The tool result is the option text, or `denied` if you dismiss it. It is not an Attention row and it does not change `plan.md`.

## What it cannot do

The tool list is `read_file`, `list_dir`, `search`, `propose_plan`, and `ask_user_question`. There is no tool that runs a command, writes a file, or execs an agent. Reads use the `Orchestrator` trait, which is the `ReadOnly` set. A read outside the project is denied rather than raised as a dashboard approval.

You can still spawn a task yourself with `n` while the phase is `planning`, `building`, or `built`.
