---
name: conventional-commits
description: Use when writing commit messages. Covers allowed types, scope naming, breaking changes, and the project's commit conventions. Also covers the git hooks and how to install them.
---

# Conventional Commits

## Allowed types

`build`, `chore`, `ci`, `docs`, `feat`, `fix`, `perf`, `refactor`, `revert`, `style`, `test`

## Format

```
type(optional-scope)!: description
```

- Description must be non-empty.
- Scope: lowercase alphanumeric with `.`, `_`, `-`, `/`. Common scopes: `agent`, `tui`, `store`, `executor`, `model`, `project`, `effort`, `plan`, `task`, `permissions`, `redact`, `diff`, `paths`, `docs`.
- Breaking changes: add `!` before the colon (e.g., `feat(store)!: drop legacy fields`).
- Keep the subject line under 72 characters. Use a blank line between subject and body for multi-line messages.

## Examples

```
fix(agent): retry stalled workers
feat(tui)!: replace effort navigation keys
docs: explain hook setup
refactor(store): extract migration helper
test(executor): add process group kill test
```

## Merge commits and reverts

Git-generated merge and revert messages are automatically allowed.

## Hooks

The repository enforces Conventional Commits via `.githooks/commit-msg`.
Install once: `make setup-hooks`. The hook blocks non-compliant messages.
Do not use `git commit --no-verify` routinely.
