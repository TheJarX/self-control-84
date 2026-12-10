# Dashboard

`ctrl84` is one full-screen terminal UI. The mouse can select rows, focus panes, scroll content, and select text for copying. Left-click on the chat to focus it; left-click on the work list to focus the work pane. The mouse wheel scrolls whichever pane is under the cursor. `Ctrl+C` always quits; `Esc` closes overlays and view modes.

Press `?` to toggle the key list. `Ctrl+C` always quits, including while an overlay is open; `Esc` closes overlays and view modes.

## Home

The top of the home screen is four counts:

| Count | What it includes |
| --- | --- |
| Agents | Every task agent in the database. |
| Attention | Permission requests that are still pending, plus plan proposals that are still pending. |
| Working | Task agents whose status is `pending`, `in_progress`, or `blocked`. |
| Done | Task agents whose status is `done`. Failed agents stay in the Agents total and are not counted here. |

On a wide terminal the four counts are boxes. On a narrow one they are two lines of text.

Under that is **Projects**:

- `+ New project` opens the path prompt.
- Each registered project shows its folder name, how many of its agents are working, and a `>`. When the terminal is wide enough, the full path is shown beside the name.

`j` and `k`, or the arrow keys, move. Enter on `+ New project` is the same as `i`. Enter on a project opens its efforts. `n` asks for a new effort name on that list. The line starts with a suggested name. Enter creates it. Esc cancels. Enter on an effort opens its plan and chat. `t` opens the global attention queue. `q` quits.

The list is only projects saved in the config. Starting `ctrl84` inside an unregistered directory does not add it. Starting inside a registered project, or in a subdirectory of one, moves that project to the top and leaves it selected. The rest of the registry keeps its saved order.

`Ctrl+P` opens the command palette with Settings selected by default. In view mode, `j`/`k` navigate and `i`/`a` enter insert mode; in insert mode, printable characters filter the query. Settings also opens in view mode: `j`/`k` choose a field, `i`/`a`/`Enter` edit it, `s` saves, and `t` tests the connection. Saving or canceling returns to the screen and pane from which Settings was opened.

## Effort view

Enter on an effort opens a split. The work list is on the left. That effort's orchestrator chat is on the right. A vertical rule sits between them. `tab` moves between them. The focused side's title is marked.

Below 80 columns the chat stacks under the status list, with a horizontal rule between them. `q` from the split returns to the effort list and leaves the orchestrator running.

The left side is the effort status, whether or not a proposal is waiting. A status bar at the bottom shows phase, activity, goal progress, active agents, and attention count:

- **Goals**, a checklist of the `-` items under `## Goals`. A goal whose task is `done` shows `[x]`. Every other goal shows `[ ]`. When every goal is done, the list also shows `The plan is built.` The bottom line shows `done/total` and that share as a percent. No goals yet shows `0%`.
- **Active**, this effort's running task agents. The heading is the count and the cap, such as `Active 1/1`. The cap is `agent.parallel` in that repository's `.ctrl84/config.yaml`. Each effort counts against that cap on its own, so two efforts can each have one agent running.
- **Done**, agents whose status is `done` or `failed`.
- **Attention**, pending approvals for this effort.
- **Plan**, the first lines of the current plan, or of the proposal when one is waiting.

`j` and `k` move inside the current section. `J` and `K` move to the next or previous section: Goals, Active, Done, Attention, Plan. From Plan, `J` opens the plan beside the chat. `K` from that view returns to Attention. `tab` moves to the chat and back to the same section. Enter on an agent opens its log. `n` spawns a task. `c` focuses the chat. `P` opens permission suggestions when the effort is built and suggestions exist. In chat view mode, `a`/`i` enter insert mode; acceptance requires selecting the plan row and pressing `a`.

With Plan selected, `z` hides the status list and shows the rendered plan beside the chat. `j` and `k` scroll it. `z` or `esc` returns to the status list. `a` writes a proposal and starts the build. `d` keeps the current file. The chat can still be maximized on its own from view mode. `q` from that full chat returns to the split.

## Chat

The chat pane is the transcript, a status line, and the input. Press Enter to send. An empty line is not sent. The message is drawn immediately and written to the database before the model replies. The status line reads `sending` until the next poll sees that row, then it follows the orchestrator:

| Activity | Status line |
| --- | --- |
| orchestrator not running | `orchestrator is not running` |
| empty | `idle` |
| `thinking` | `thinking`, or `idle` once reply text is on screen |
| `tool:read_file` | `reading` |
| `tool:search` | `searching` |
| `tool:list_dir` | `listing` |
| `tool:propose_plan` | `proposing a plan` |
| `tool:spawn_task` | `starting a task` |
| `tool:ask_user_question` | `asking a question` |
| anything else | the redacted error, until the next idle poll clears it |

`sending`, `thinking`, and a tool name get a spinner in front of the word. Idle does not.

Your lines stay plain text. Orchestrator replies are rendered when drawn: headings, lists, and fenced code blocks. The renderer is a small in-tree one. The database keeps the Markdown the model returned. While a reply is streaming, the draft is shown with a cursor.

The chat has two modes. Insert is the default when you focus it: every letter types, including `z`, `j`, `k`, and `q`. Enter sends. `esc` leaves insert and enters view mode. In view mode, `j` and `k` scroll, `z` maximizes the chat, and `i` or `a` returns to insert without typing that letter. `q` in view mode is the back key. In chat view mode `Y` or `Ctrl+Shift+C` copies the latest orchestrator reply as raw Markdown using the terminal's OSC52 clipboard support; not all terminals support OSC52, and `Ctrl+Shift+C` is the most reliable binding.

New messages pin the transcript to the bottom. Up, Down, Page Up, and Page Down scroll in both modes. The work list does not move while the chat is focused.

**Mouse selection:** Click and drag across the chat transcript to select visible text (whole-line granularity). The selected range is highlighted in reverse video and copied automatically on release. Press `Y` or `Ctrl+Shift+C` to re-copy the selection. `Esc` cancels the selection. When no selection is active, `Y`/`Ctrl+Shift+C` copies the latest orchestrator reply as raw Markdown. Copying uses `pbcopy` on macOS and OSC52 on other platforms; not all platforms support OSC52.

Bracketed paste works in the chat input, task and effort names, Settings fields, and the command palette query. Chat and task/effort inputs insert at the cursor; Settings and palette values append to the active single-line value, with newlines and tabs converted to spaces.

`@` opens a file list for the project while you are in insert mode. Typing after `@` narrows it. The list skips `.git` and `.ctrl84/worktrees`, and it includes `plan.md` and the other files under `.ctrl84`. Up and Down move. Enter or Tab inserts `@relative/path` and closes the list. Esc closes the list and leaves the `@` in the input. The transcript shows the `@path` token. The model is told to read that file. The file body is not pasted into the prompt. A path that does not exist stays as text.

If the orchestrator calls `ask_user_question`, a card appears above the input. In view mode, `j` and `k` move through the options, Enter answers, and `1` through `6` pick an option directly. `d` dismisses the card. Details are in [Orchestrator](orchestrator.md).

## Attention

The global queue (`t` from home) lists every pending command and file approval. Each row names the effort when the request belongs to one. The effort view lists the ones for the open effort. The effort list shows how many are waiting on each effort.

| Key | Effect |
| --- | --- |
| `a` | Approve once. On the plan row, write the proposed `plan.md` and start the build. Plan actions apply only when the plan row is selected. |
| `A` | Remember this command or path for the current dashboard session. Not offered for a destructive command or a plan change. |
| `b` | Approve once every pending request with the same rule key. The global queue covers the project. An effort page covers that effort. Destructive rows stay pending. |
| `B` | Same as `b`, and remember that rule key for this dashboard session. |
| `p` | Approve once and remember the rule key for this project, including after you quit. Not offered for a destructive command or a plan change. |
| `d` | Deny. A denied plan proposal leaves `plan.md` as it is. |
| `y` | The second step after `a` on a destructive command. Any other key cancels that step. |

A file write and a plan proposal show a unified diff under the selected row. Removed lines are red and added lines are green. The stored text has no color codes. A binary file is named instead of diffed. Commands still show the quoted argv.

A destructive command is one that matches the rules in [Permissions](permissions.md), such as a force push. Those always ask, and a session grant cannot skip them.

## Agent screen

The agent screen shows the checklist from the task file and the latest log lines. Log text is already redacted before it is stored. If this agent is blocked on an approval, the same `a`, `A`, and `d` keys work here.

`q` returns to the project when you opened the agent from one, and returns home otherwise.

## Where the process lives

Quitting the dashboard sends `SIGTERM` to every child it started, waits briefly, then sends `SIGKILL`. Session grants for that dashboard session are deleted. Agents that had not finished are marked `failed`, and their task files are updated to match.
