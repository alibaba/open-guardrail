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

`--agent` accepts `claude-code`, `codex`, `cursor` or `all`; `--scope user`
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
| Cursor | `.cursor/hooks.json` | `beforeShellExecution` |

### Cursor specifics

The Cursor entry matches shell commands starting with `git`, so other commands
pass through with no HTTP overhead, and it sets `failClosed: true`: a crash, a
timeout or invalid output blocks the command instead of letting it run. A block
exits with status 2, which Cursor treats like `permission: deny`. Cursor delivers
`{ "command", "cwd", "sandbox" }` on stdin; the checker reads the command and the
working directory from it.

## Troubleshooting

```sh
guardrailctl-hook doctor --repo .     # service, packs, client configuration
guardrailctl-hook check --command 'git push origin main' --client cursor
```

The hook is a local convenience gate: untrusted hooks, manual terminal pushes,
IDE pushes, script-file contents, helper executables and persistent shell
functions are outside its static inspection coverage.
