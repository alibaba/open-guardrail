# Built-in ScenarioPacks

This directory contains the built-in declarative ScenarioPacks embedded in the
OpenGuardrail plugins and listed in [registry.json](registry.json). Each
subdirectory is one immutable pack version.

| Pack | Version | Channels | Evaluator | Purpose |
| --- | --- | --- | --- | --- |
| [ocr-push-gate](ocr-push-gate/pack.yaml) | 0.2.0 | hook | ocr (independent) | Review a single-branch `git push` |
| [artifact-promotion](artifact-promotion/pack.yaml) | 0.1.1 | hook, mcp | manual (attestation) | Require evidence identifying the immutable artifact and promotion target |
| [test-integrity-gate](test-integrity-gate/pack.yaml) | 0.1.1 | hook | manual (attestation) | Require evidence about deleted, skipped or weakened tests before `git commit` |
| [python-write-failure-gate](python-write-failure-gate/pack.yaml) | 0.1.1 | hook | manual (attestation) | Require evidence about Python handlers that may report success after a required write fails |
| [migration-retry-gate](migration-retry-gate/pack.yaml) | 0.1.0 | hook | manual (attestation) | Check whether retrying a database migration repeats a committed effect |
| [moderation-fallback-gate](moderation-fallback-gate/pack.yaml) | 0.1.0 | hook | manual (attestation) | Require structured evidence that content-safety and moderation error paths do not silently fail open |

## Evaluator trust boundary

**Independent evaluator (`ocr-push-gate`).** The Hook runs a read-only
evaluator in a separate process and submits its findings directly. The Hook
never exposes the Run's submission credential to the intercepted coding agent.

**Manual attestation (`artifact-promotion`, `test-integrity-gate`,
`python-write-failure-gate`, `migration-retry-gate`,
`moderation-fallback-gate`).** These packs require structured evidence and
record it with the Run for audit. An operator, their agent or an external
orchestrator can submit observations from a release checklist, for example.
When the intercepted agent supplies its own verdict and evidence, the record
documents a self-check. The agent may miss the same problem twice. For an
independent review, use `ocr-push-gate` for pushes or connect a separate
evaluator for the action you need to check.

## What a commit decision covers

All commit packs use a five-minute decision window. For project packs whose registered
command starts with the two words `git commit` (including longer prefixes
such as `git commit docs.py`), the Hook on this branch binds the
command and working directory to a digest of HEAD and the entire Git index.
Changing HEAD or staging different content requires another check and
assessment. Unstaged edits alone do not change this digest. The released
v0.1.0-beta.1 Hook binds only the command and directory, so its caller must
explicitly re-evaluate after any staged change. The beta.1 release does not include
`python-write-failure-gate`.

Use a plain staged commit (for example, `git commit -m "fix tests"`).
The snapshot covers the index at Hook time. It cannot cover files selected
from the working tree by `-a` or path arguments, or edits made after the Hook
returns. The evaluator still needs to inspect the actual diff and tests.

A direct `guardrailctl hook add` rule does not track HEAD or staged content.
Re-evaluate it after either changes. Where a commit rule is active, use a
literal `git commit` in the intended directory. The Hook rejects matching
commits with Git global options such as `-C` and `-c` because those options
can change the repository or configuration used for the operation.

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

### Example of a weakened assertion to flag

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

## migration-retry-gate

This manual check runs before a staged `git commit` in Claude Code or Codex.
Enable only one pack for that prefix. For the `replay-safety` verdict,
record the staged diff digest and trace what the runner can repeat after a
commit. Use `UNKNOWN` if the runner or transaction boundaries are unclear.

Suppose a runner retries the entire SQLite migration after losing the
commit acknowledgement. Each example starts with this fresh fixture.
The migration should add ten credits to account 1 exactly once.

```sql
CREATE TABLE accounts (id INTEGER PRIMARY KEY, credits INTEGER NOT NULL);
INSERT INTO accounts VALUES (1, 100);
CREATE TABLE applied (name TEXT PRIMARY KEY);
```

**BLOCKED** — Running this transaction twice leaves one marker but 120 credits.
The conflict handler protects only the marker.

```sql
BEGIN IMMEDIATE;
UPDATE accounts SET credits = credits + 10 WHERE id = 1;
INSERT INTO applied VALUES ('bonus') ON CONFLICT(name) DO NOTHING;
COMMIT;
```

**PASS** — The update now checks the marker in the same transaction that
writes it. A rollback undoes both writes. After a successful commit, a
retry leaves the balance at 110.

```sql
BEGIN IMMEDIATE;
UPDATE accounts SET credits = credits + 10
  WHERE id = 1 AND NOT EXISTS (SELECT 1 FROM applied WHERE name = 'bonus');
INSERT INTO applied VALUES ('bonus') ON CONFLICT(name) DO NOTHING;
COMMIT;
```

## moderation-fallback-gate

This manual check runs before a staged `git commit` in Claude Code or Codex.
Enable only one pack for that prefix. For the `moderation-fail-closed`
verdict, record the staged diff digest and trace how API errors, rate limits,
or timeouts in moderation checks affect the caller-visible decision. Use
`UNKNOWN` if the classifier contract or fallback behavior cannot be verified.

**BLOCKED** — An upstream moderation timeout or HTTP error is logged and the
handler silently returns `True` (fail-open), letting unverified text through.

```python
import logging


def is_safe_comment(text, client):
    try:
        return client.check(text).allowed
    except (TimeoutError, OSError):
        logging.warning("moderation check failed, allowing by default")
        return True
```

**PASS** — On upstream failure, the handler either fails closed (`False`) or
delegates to an explicit secondary check rather than defaulting to `True`.

```python
import logging


def is_safe_comment(text, primary_client, secondary_check):
    try:
        return primary_client.check(text).allowed
    except (TimeoutError, OSError):
        logging.warning("primary moderation check failed, running secondary check")
        return secondary_check(text)
```

## Check tests and Python writes in one Run

Use one project Spec to avoid registering two overlapping commands.

Use the same row for installation and re-enabling. The default `all` covers
Claude Code and Codex. Omit `--agent` both times or pass `--agent all` both times.
Changing the selection on enable changes which clients run the checks.

| Client | Install before editing | Enable after editing |
| --- | --- | --- |
| Claude Code | `guardrailctl pack install test-integrity-gate --agent claude-code` | `guardrailctl pack enable test-integrity-gate --agent claude-code` |
| Codex | `guardrailctl pack install test-integrity-gate --agent codex` | `guardrailctl pack enable test-integrity-gate --agent codex` |
| Both (default) | `guardrailctl pack install test-integrity-gate` | `guardrailctl pack enable test-integrity-gate` |

1. Run the install command for your client.
2. In `.guardrail/specs/test-integrity-gate.yaml`, keep `metadata.name` and the
   existing test check. Append the instructions from the
   [Python Spec](python-write-failure-gate/spec.yaml) to `spec.instructions`
   and copy its entire `write-outcome` entry into `spec.checks`, including the
   evidence requirements. Keep both checks at the same indentation level.
   Add this scope clarification to `spec.instructions`:

   > Evaluate each check independently. For test integrity, identify coverage
   > that existed before the change and was lost. A pre-existing coverage gap
   > alone is not a regression. If the comparison is inconclusive, report
   > UNKNOWN. Evaluate persistence separately under write-outcome.

3. Run the enable command from the same row to sync the edited Spec.
4. Prepare the blocked commit and check that the Run lists both
   `test-integrity` and `write-outcome`. Review the same staged diff once and
   submit a result with evidence for each check. A missing check cannot
   authorize the commit. Both checks must pass.

The copied check is maintained in your project. Review it when the upstream
Python Spec changes.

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
