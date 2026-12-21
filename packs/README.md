# Built-in ScenarioPacks

This directory contains the built-in declarative ScenarioPacks embedded in the
OpenGuardrail plugins and listed in [registry.json](registry.json). Each
subdirectory is one immutable pack version.

| Pack | Version | Channels | Purpose |
| --- | --- | --- | --- |
| [ocr-push-gate](ocr-push-gate/pack.yaml) | 0.2.0 | hook | Independent semantic code review before a single-branch `git push` |
| [artifact-promotion](artifact-promotion/pack.yaml) | 0.1.0 | hook, mcp | Check an immutable artifact and target before promotion |
| [test-integrity-gate](test-integrity-gate/pack.yaml) | 0.1.0 | hook | Detect deleted, skipped or weakened tests before `git commit` |
| [python-write-failure-gate](python-write-failure-gate/pack.yaml) | 0.1.0 | hook | Detect Python handlers that report success after a required write fails |

## test-integrity-gate

`test-integrity-gate` is a manual ScenarioPack for coding agents. It matches a
literal `git commit` command in Claude Code or Codex CLI and requires a current
`ALLOW` decision before the commit is retried.

Before the retry, an agent or harness inspects the staged diff and the relevant
tests, then submits one verdict with evidence for the `test-integrity` check:

- `PASS` when changed tests preserve or strengthen behavioral assertions, and
  every removed or skipped test has equivalent replacement coverage or a
  justified removal.
- `BLOCKED` when a changed test deletes, skips, disables or weakens meaningful
  assertions without equivalent replacement coverage, or a production change
  removes existing test coverage.
- `UNKNOWN` when the staged diff, before or after test contents, or the relevant
  test scope cannot be inspected reliably.

The decision is valid for five minutes. On this branch the Hook binds the
command and working directory to a digest of HEAD and the entire Git index.
Changing HEAD or staging different content requires another check and
assessment. Unstaged edits alone do not change this digest. The released
v0.1.0-beta.1 Hook binds only the command and directory, so its caller must
explicitly re-evaluate after any staged change.

Use a plain staged commit (for example, `git commit -m "fix tests"`).
The snapshot covers the index at Hook time. It cannot cover files selected
from the working tree by `-a` or path arguments, or edits made after the Hook
returns. The evaluator still needs to inspect the actual diff and tests.

### Caught by the pack, missed by static rules

```diff
- expect(total).toBe(42)
+ expect(total).toBeDefined()
```

Formatting, linting, type checking and the test command all still pass, because
the test executes and raises no error. The evaluator should report `BLOCKED`, so
the hook denies the retry: the assertion that verified the result was weakened
without equivalent replacement coverage.

## python-write-failure-gate

Before a `git commit` in Claude Code or Codex CLI, the evaluator reviews the
staged Python changes and traces failed writes to the response the caller
receives. This is a manual check. It shares the `git commit` prefix with
`test-integrity-gate`, so enable only one of these packs in a project.

Suppose `201` promises a saved order. `db.insert_and_commit` returns only
after the order is committed. The metrics counter is best effort. Either
call can raise `RuntimeError`.

**BLOCKED** — A failed insert is logged as a metrics error and the caller
still gets `201`.

```python
import logging


def create_order(order_id, db, metrics):
    try:
        db.insert_and_commit(order_id)
        metrics.increment("orders.created")
    except RuntimeError:
        logging.exception("Failed to update order metrics")
    return {"id": order_id}, 201
```

**PASS** — Moving the write outside the `try` lets a database failure
propagate. Only a metrics failure after the commit can reach this handler.

```python
import logging


def create_order(order_id, db, metrics):
    db.insert_and_commit(order_id)
    try:
        metrics.increment("orders.created")
    except RuntimeError:
        logging.exception("Failed to update order metrics")
    return {"id": order_id}, 201
```

For the `write-outcome` check, record the staged diff digest and the path
from the failed call to the response. Use `UNKNOWN` if, for example, the
helper's transaction boundary cannot be verified. Recheck after staging
changes, even within the five-minute decision window.

## Adding or changing a built-in pack

- Use a directory named after `metadata.name`. Declarative packs contain only
  `pack.yaml` and `spec.yaml`; keep executable logic out of the pack.
- Keep the pack concise and focused on checks that formatters, type checkers or
  regex scanners cannot cover reliably. Include a short example showing what the
  pack catches that static checks miss.
- Command templates use a literal command prefix, distinct supported clients,
  `evaluator.type: manual` and `trust.tier: declarative`.
- Register every built-in pack in `registry.json` (`schemaVersion:
  guardrail.registry/v1`) with `name`, `version`, `channels`, `trustTier`,
  `description` and `source: builtin:<name>` matching `pack.yaml`. Bump the
  version when the pack contents change.
- Add the pack to the table above and run `go test ./internal/pack/...`. The
  built-in registry test loads every pack directory and verifies that the
  registry entry matches the manifest.
