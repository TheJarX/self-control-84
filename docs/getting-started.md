# Getting started

## Register a project

A project is any directory that contains `.ctrl84/`. Create that directory with init. The target directory must already exist.

```shell
bin/ctrl84 init /path/to/project
```

Init writes four things when they are missing, and does not overwrite them later:

| Path | Role |
| --- | --- |
| `.ctrl84/plan.md` | Legacy project-level plan. Effort plans live under `.ctrl84/efforts/<id>/plan.md`. |
| `.ctrl84/permissions.yaml` | Traits, command allow-lists, and destructive rules. |
| `.ctrl84/config.yaml` | Default trait and the agent turn limit. |
| `.ctrl84/tasks/` | Legacy project-level task directory. Effort tasks live under `.ctrl84/efforts/<id>/tasks/`. |

It also appends the absolute path to `projects` in `~/.config/ctrl84/config.yaml`.

You can do the same thing from the dashboard. On the home screen, select `+ New project` and press Enter, or press `i`. Type a path and press Enter.

- `~/work/app` expands `~` to your home directory.
- A relative path is resolved from the directory where you launched `ctrl84`, then stored as an absolute path.
- A missing directory is rejected. The registry is left unchanged.

`bin/ctrl84 init` with no path uses the current directory.

## Point it at a model

Create or edit `~/.config/ctrl84/config.yaml`:

```yaml
model:
  base_url: http://127.0.0.1:8080/v1
  model: local
projects: []
```

`base_url` and `model` are both required before an agent or the orchestrator can start. The home screen and the effort still open without them. Spawn and chat then show an error naming this file, and the chat status line says the orchestrator is not running.

If the server needs a key, set `CTRL84_API_KEY`. Init does not copy that value into the yaml file. An `api_key` field in the file is also read, and the environment variable wins when both are set.

The client sends `Authorization: Bearer <key>` only when a key is present. Local servers that do not use a key can leave it empty.

Task agents send a non-streaming `POST` to `{base_url}/chat/completions` with tools. The orchestrator streams its reply from the same endpoint. The server must actually return tool calls. A model that only returns text cannot finish a task. Open the Settings screen with `s` to edit the model configuration, or use `Ctrl+P` for the command palette.

## Open the dashboard

```shell
bin/ctrl84
```

The project list is the registry, not whatever directory you happened to be in. If that directory is already registered, or it sits inside a registered project, that project is moved to the top and selected.

## Open an effort

Enter on a repository lists its efforts. `n` asks for a name on that same screen. The line starts with the folder name, or `name-2` when that effort already exists. Enter creates it. Esc cancels. Each effort has its own plan, tasks, and orchestrator. Enter opens that chat. The first effort in the list stays selected.

## Run one task

1. Open the project with Enter.
2. Open or create an effort with Enter or `n`.
3. Inside the effort, press `n` and type a goal.
4. Enter creates `TASK-001.md` in that effort’s `tasks/` directory, starts an agent process, and returns to the effort view.

The agent uses the traits in `.ctrl84/config.yaml`. A new project uses `LocalDev`. When it needs a command that trait does not allow, the request shows under Attention. Press `a` to allow it once, `A` to allow that same command for the rest of this dashboard session, or `d` to deny it.

## Talk to the orchestrator

The open effort is a split. The work list is on the left and the chat is on the right. Press `tab` or `c` to focus the chat, type, and press Enter. The message shows immediately. The line under the transcript says what the orchestrator is doing.

When the orchestrator proposes a plan, select the Plan row and press `a`, or tell it `build it`. That writes the effort plan, creates branch `ctrl84/<effort>` and a worktree, and starts one agent per goal on that branch, up to the `agent.parallel` cap. If the directory has no commit yet, the agents run in the project directory instead, and the chat says so. Press `d` to keep the current plan. The chat starts in insert mode, so `z`, `j`, and `k` type. `esc` switches to view mode. `J` and `K` move between the status sections. Goals are a checklist. The bottom line shows how many are done, as a percent.

Press `q` to go back to the effort list. The orchestrator for that effort keeps running. Quitting the dashboard, or pressing `ctrl+c`, stops every agent and orchestrator started in that session.

## Useful flags

```shell
bin/ctrl84 --config-dir /tmp/ctrl84-config
bin/ctrl84 init --config-dir /tmp/ctrl84-config /path/to/project
bin/ctrl84 help
```

`--config-dir` replaces `~/.config/ctrl84` for that process. Tests and a scratch config can use it so they do not touch your real config.
