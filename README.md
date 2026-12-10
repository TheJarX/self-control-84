# ctrl84

`ctrl84` is a terminal dashboard for running task agents in your projects. You register a project, open one of its efforts, and talk to that effort’s orchestrator about the plan. When you accept the plan, the orchestrator schedules one task agent per goal. You can also spawn a task agent yourself. The agent can read, edit, and run commands inside that effort’s workspace. Anything outside its grants, and any change to the plan, waits for you.

The binary is `ctrl84`. Project files live in `.ctrl84/`. Global config and the runtime database live in `~/.config/ctrl84/`.

## Requirements

The build uses Go 1.26. If your `go` command is older, `make` still works: Go downloads that toolchain into `.cache/go/` inside this repo and leaves the system Go install alone. The first build needs a network.

Agents talk to any OpenAI-compatible chat endpoint that supports tool calls. A local server such as llama.cpp is fine. The endpoint is not started by `ctrl84`.

## Build

```shell
make build
make test
```

`make build` writes `bin/ctrl84`.

## Start

```shell
bin/ctrl84 init /path/to/project
```

Then set the model in `~/.config/ctrl84/config.yaml`:

```yaml
model:
  base_url: http://127.0.0.1:8080/v1
  model: local
```

`base_url` should include `/v1` when the server uses that prefix. `ctrl84` posts to `{base_url}/chat/completions`.

Put the API key in the environment instead of the file:

```shell
export CTRL84_API_KEY=...
```

Open the dashboard from any directory:

```shell
bin/ctrl84
```

Press `s` to open the Settings screen, or `Ctrl+P` for the command palette. Model configuration can be edited from the Settings UI. Per-project orchestrator and coding-agent model overrides can be set in the project's `.ctrl84/config.yaml`.

Press `?` inside the dashboard for the key list.

## What you can read next

- [Getting started](docs/getting-started.md) covers init, the model config, and the first task.
- [Dashboard](docs/dashboard.md) covers the home screen, the effort split, and the keys.
- [Projects and tasks](docs/projects-and-tasks.md) covers `.ctrl84/`, task files, and what an agent is allowed to do.
- [Permissions](docs/permissions.md) covers traits, approvals, and secret redaction.
- [Orchestrator](docs/orchestrator.md) covers the plan, the chat, and the build loop.
- [Architecture](docs/architecture.md) covers the processes and the packages.
- [Development](docs/dev-guide.md) covers the build, the tests, and where to change the code.

## Contributing

This repository uses [Conventional Commits](https://www.conventionalcommits.org/) and ships
versioned Git hooks to enforce it. Install them once after cloning:

```shell
make setup-hooks
```

The hooks run before every commit and push:

| Hook | When | What it does |
|---|---|---|
| `commit-msg` | Before commit | Validates the commit message format. |
| `pre-commit` | Before commit | Checks whitespace and staged `.go` files. |
| `pre-push` | Before push | Runs `make verify` (fmt, vet, tests, build). |

Run `make verify` manually at any time.
