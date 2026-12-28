# Agent hooks

`guardrailctl-hook` gates local shell commands issued by coding agents. The
local integration is supported on macOS and Linux; install the hook plugin
alongside `guardrailctl` first (see [native installation](native-install.md)).

## Register and remove

```sh
# project scope (default) writes the client config inside the repository
guardrailctl-hook setup --repo . --agent cursor
guardrailctl-hook setup --repo . --agent all --dry-run   # show the plan first

guardrailctl-hook uninstall --repo . --agent cursor
```

`--agent` accepts `claude-code`, `codex`, `cline`, `cursor` or `all`; `all`
means Claude Code and Codex only, so Cline and Cursor stay opt-in via
`--agent cline` / `--agent cursor` and existing setups keep their
configuration. `--scope user`
writes the user-level configuration instead of the project one. Setup edits only
this integration's own handler and preserves unrelated hooks.

After the setup, review and trust the hook inside the client: configuration
alone does not enable it (Codex asks in `/hooks`; Cursor loads
`.cursor/hooks.json` on save).

## Supported clients

| Client | Configuration | Event |
| --- | --- | --- |
| Claude Code | `.claude/settings.json` | `PreToolUse` |
| Codex CLI | `.codex/hooks.json` (`$CODEX_HOME/hooks.json` for user scope) | `PreToolUse` |
| Cline CLI | `.cline/hooks/PreToolUse.sh` (see [Cline CLI hooks](cline-cli.md)) | `PreToolUse` |
| Cursor | `.cursor/hooks.json` | `beforeShellExecution` |

### Cursor specifics

The Cursor entry configures `"matcher": "git"` so non-Git shell commands pass
through with no HTTP overhead, and sets `failClosed: true`: a crash, a
timeout or invalid output blocks the command instead of letting it run. A block
exits with status 2, which Cursor treats like `permission: deny`. Cursor delivers
`{ "command", "cwd", "sandbox" }` on stdin; the checker reads the command and the
working directory from it.

Scope: direct `hook add` Git rules registered with `--agent cursor` are
enforced for Cursor events (for example a `git push` rule); non-Git direct
rules are not matched while `"matcher": "git"` is configured. Built-in
ScenarioPack hook triggers such as `ocr-push-gate` declare only the
`claude-code` and `codex` clients today, so pack-based Git gates do not run
for Cursor events yet.

## Troubleshooting

```sh
guardrailctl-hook doctor --repo . --agent cursor   # service, packs, Cursor configuration
guardrailctl-hook check --command 'git push origin main' --client cursor
```

The hook is a local convenience gate: untrusted hooks, manual terminal pushes,
IDE pushes, script-file contents, helper executables and persistent shell
functions are outside its static inspection coverage.
