# Permissions

Every command and file operation starts denied. It runs only when a trait allows it, or when you approve it. The rules ship in `.ctrl84/permissions.yaml`. Edit that file to change them. Init will not overwrite your edits.

The check order is:

1. A destructive rule matches. The dashboard asks, then asks again with `y`. A session grant cannot skip this.
2. A grant from this dashboard session matches the same command or path. It runs.
3. A capability on one of the agent's traits matches and is marked `confirm: never`. It runs.
4. Otherwise the dashboard asks.

## Traits

| Trait | What it adds |
| --- | --- |
| `ReadOnly` | `git status`, `log`, `diff`, `show`, `rev-parse`, `git remote -v`, read-only `gh` commands, and reading, listing, and searching files inside the project. |
| `LocalDev` | `ReadOnly`, plus `git add`, `git commit`, `git switch -c`, `git checkout -b`, `git branch` without delete flags, `go test`, `go build`, `npm test`, `npm run`, the same test and run forms for `pnpm`, `yarn test`, `cargo test`, `cargo build`, `make`, `make test`, `make build`, and writing files inside the project. |
| `PRReviewer` | `ReadOnly`, plus `gh pr comment` and `gh pr review`. |
| `Orchestrator` | `ReadOnly`. The orchestrator exposes read tools, `propose_plan`, and `ask_user_question`. Through those tools it does not run commands or write files. |

`git branch -d`, `git branch -D`, and `git branch --delete` are not covered by `LocalDev`. They ask once. `make install` is not covered either. Only bare `make`, `make test`, and `make build` match.

`npm run publish` is still a publish, so it takes the destructive path even though `npm run` is allowed.

Task agents also have `bash`. A command with no pipes, redirects, or other shell syntax is split into argv and checked with the same rules as `run_command`. `git status` under `LocalDev` still runs. A command that needs the shell always asks, and every shell-syntax command takes the destructive second `y` until shell parsing reaches parity with the argv engine. The timeout is seconds, from 1 to 120, and defaults to 30. Output is capped and redacted. The orchestrator does not get `bash`.

## Destructive rules

These are the built-in ids. Remove one from `permissions.yaml` to turn it off. Add an `argv_prefix` or `argv_exact` rule of your own to extend the list.

- `git push` with `--force`, `--force-with-lease`, or a short flag that contains `f`
- `git push` of `main`, `master`, `develop`, `release/*`, or `HEAD` when the current branch is one of those
- `git push` with no refspec when the current branch is one of those
- `git reset --hard` when the branch has an upstream
- `git clean` when the flags include both force and directories (`-fd`, `-fdx`, `-df`)
- `rm` with a recursive flag when any path resolves outside the project
- an argv element of `sudo` or `chown`, including a path that ends in those names
- `chmod` whose argument is exactly `777`
- publish commands: `npm`, `pnpm`, `yarn`, `bun`, or `cargo` with `publish`; `gem push`; `twine upload`; `dotnet nuget push`
- `docker` or `podman` `volume rm`, `volume prune`, `image rm`, `image prune`, `system prune`, or `rmi`

If git cannot be asked whether the current branch is protected, a bare `git push` is treated as destructive.

`rm -rf` inside the project, and `git reset --hard` with no upstream, still ask. They do not take the second `y` step, because they are not on this list. `LocalDev` does not grant them.

## Session grants

`A` stores either the capability id, when a trait rule matched, or the exact argv or path, when nothing matched. The next identical operation in this project, during this dashboard process, does not ask. Quitting deletes those grants.

`p` stores the same kind of key in `project_grants`. That row stays after quit. The next agent in that project treats it like a session grant. A destructive command still asks, and `p` is refused for it.

`b` approves every pending request in the same project that shares the selected rule key, once each. Destructive rows in that project are left pending. `B` does the same and also stores a session grant.

Global grants are described in the product spec and are not saved in this version.

## Permission suggestions

After an effort is built, ctrl84 analyzes the permission requests that were approved during that effort. When the same command or capability was approved multiple times, a suggestion is presented to make that rule permanent in the project's `.ctrl84/permissions.yaml`.

- `cap` suggestions change an existing capability's `confirm` from `ask` to `never`.
- `argv` suggestions create a new exact-argv capability with `confirm: never` and add it to the `LocalDev` trait.
- Destructive, shell, denied, and secret-containing requests are excluded.
- Existing project grants and already-allowed capabilities are not suggested again.

Press `P` from the effort view to review and accept or dismiss suggestions. Accepted rules are written atomically to the project permissions file and are immediately effective for subsequent agents.

## Redaction

Text that is logged, shown in an approval, or sent back to the model is scrubbed first.

- Values of environment variables whose names contain `key`, `token`, `secret`, `password`, `credential`, or `auth`, when the value is at least 8 characters.
- Shapes for common tokens: AWS access-key ids, GitHub tokens, Slack tokens, `sk-` keys, `Bearer` tokens, and PEM private keys.

The replacement text is `[REDACTED]`. The command that actually runs still receives the original argv. The stored approval payload keeps the original argv too, so an approved command can run. That payload is not printed in the UI.

Commands started by the executor get a copy of the process environment with those same secret-named variables removed. The agent process keeps its own environment so it can call the model. A secret under an ordinary name is not stripped.

This is pattern matching. It misses secrets that look like ordinary words, and it can hide a line the agent needed to read.
