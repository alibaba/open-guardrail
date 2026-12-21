# Install the native preview

Moving from alpha.1 to beta.1? Skip the unpublished alpha.2 candidate.
Read the [beta.1 release notes](releases/v0.1.0-beta.1.md) and
[upgrade guide](upgrade-beta.1.md) before switching.

This guide covers **v0.1.0-beta.1** (the current published release). The server,
CLI, and bundled `hook`, `pack`, and `mcp` plugins run directly on Linux or macOS
without Go, Node.js, or Python. Optional Python demos need Python 3.9+.

## Quick install

On macOS or Linux (arm64 or amd64), run this in your terminal:

```sh
curl -fsSL https://alibaba.github.io/open-guardrail/install.sh | sh
```

The [installer](https://alibaba.github.io/open-guardrail/install.sh) defaults to
`v0.1.0-beta.1`, downloads the matching native archive, and verifies its SHA-256
against the same release's `SHA256SUMS`. It keeps the full package under
`~/.local/share/open-guardrail/`, links `open-guardrail`, `guardrailctl`, and
the bundled CLI plugins (`guardrailctl-hook`, `guardrailctl-pack`,
`guardrailctl-mcp`) into `~/.local/bin`, and leaves your shell profile and
existing commands alone. No sudo or background service is required.

If prompted, add the first line to your shell profile and verify the installed
binaries and plugin parity offline:

```sh
export PATH="$HOME/.local/bin:$PATH"
guardrailctl --client-version
for plugin in hook pack mcp; do guardrailctl "$plugin" --client-version; done
```

To review the script and select a specific published version, save it in a
separate working directory before running it:

```sh
(
  cd "$(mktemp -d)" || exit 1
  curl -fsSL https://alibaba.github.io/open-guardrail/install.sh -o install.sh || exit 1
  less install.sh
  sh install.sh v0.1.0-beta.1
)
```

For the demo or service commands below, use the installed directory in place of
the extraction directory. Keep scripts and persistent data outside it.
Reinstallation checks all files in the existing version directory. If you
already have data there, stop the service and back it up before moving it to a
separate data directory, then point `--data-dir` at that directory:

```sh
cd "$HOME/.local/share/open-guardrail/current"
```

For independent [publisher verification](releases.md#verify-release-provenance),
use the manual download below before installing.

## Download for your platform

Open the [v0.1.0-beta.1 release downloads](https://github.com/alibaba/open-guardrail/releases/tag/v0.1.0-beta.1).
Choose the native archive for macOS or Linux and amd64 or arm64, plus `SHA256SUMS`
from the same release. Follow the
[archive verification instructions](releases.md#check-and-try-a-downloaded-archive),
extract the verified archive into an empty directory, and verify CLI and plugin
version parity offline with `./guardrailctl --client-version` and
`for plugin in hook pack mcp; do ./guardrailctl "$plugin" --client-version; done`.

For `pi` or DeepSeek Harness (DSH), also download the matching plugin
installation archive (`openguardrail-agent-plugins-preview-0.1.0-beta.1-install.tar.gz`)
from the same release and follow the [Agent plugin guide](plugin-trial.md).

## Try the cleanup demo

From the installed or extracted directory:

```sh
python3 examples/cleanup-demo/demo.py
```

Open the printed **Demo** and **Console** URLs directly (no console login is
required). The runner uses no model and operates on real disposable files. Press
Ctrl-C to stop the trial and remove its temporary data.

## Start a persistent service

From the installed or extracted directory:

```sh
open-guardrail serve --data-dir "$HOME/.local/state/open-guardrail/beta.1"
```

The console and management API listen on `http://127.0.0.1:8080` using
[direct access](access.md). Keep the service on loopback or protect shared
deployments with access controls.

## Try the first-batch check

Open the installed or extracted directory in your coding agent (such as Claude
Code, Cursor, or Codex CLI) with Python 3.9+ available—no Go or Make is needed:

> Use $open-guardrail-demo to check the first batch and tell me whether the next batch can proceed.

The default simulated order has a captured payment while its status is still
`pending`. Expect `BLOCKED / DENY`. The report under `data/first-batch-reports/`
survives shutdown.
