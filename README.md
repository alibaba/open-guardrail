<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/logo-wordmark-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/logo-wordmark-light.png">
  <img src="docs/images/logo-wordmark-light.png" width="260" alt="OpenGuardrail">
</picture>

English | [简体中文](docs/i18n/README.zh-CN.md)

### Verify evidence before AI agents act

**A scenario-agnostic guardrail core with reusable channel plugins and declarative Scenario Packs for high-impact AI actions where static rules are not enough.**

[![Go 1.27+](https://img.shields.io/badge/Go-1.27%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

[1-Minute Demo](#1-minute-demo-simulated-rollout-example) · [Architecture & Scenario Packs](#architecture--scenario-packs) · [Quickstart](#quickstart) · [Channels & Integrations](#channels--integrations) · [How It Works](#how-it-works) · [Docs](docs/README.md)

</div>

---

## Why OpenGuardrail?

Stop relying on system prompts alone and hoping AI agents won't break production—**no valid evidence, no execution**. When AI agents act on real systems—pushing code, calling MCP tools, promoting artifacts, or advancing production rollouts—many critical risks **cannot be enumerated by static rules**. Judging whether an action violates business invariants, omits key context, or introduces subtle side effects requires evaluating multi-source evidence against natural-language criteria.

| Approach | What it handles | Where it falls short |
| --- | --- | --- |
| **System prompts / approval popups** | Ad-hoc reminders | Easy to bypass or rubber-stamp; no structured evidence or audit trail |
| **Static rules (regex, linters, `pre-push`, blacklists)** | Fixed syntactic checks | Blind to semantic intent, cross-source context, and business invariants |
| **OpenGuardrail** | **Natural-language specs with independent review or manual attestation** | An agent submitting its own evidence can repeat its original oversight |

*The agent proposes an action. The gate checks the evidence and decides whether the action can proceed.*
*Status: `v1alpha1` preview — see [boundaries and current status](#boundaries--current-status).*

### 1-Minute Demo (Simulated Rollout Example)

This 1-minute animation uses simulated checkout/order data to illustrate the core loop: incomplete evidence keeps batch 2 on hold, a plain-language rule update (`v1 → v2`) takes effect without changing the delivery workflow, and a payment/order consistency check catches a paid-but-still-`pending` order (`BLOCKED / DENY`) even when metrics and alerts look green.

https://github.com/user-attachments/assets/b026bad5-45d4-481a-a1e2-819803215a91

[Watch 1-min video](https://github.com/user-attachments/assets/b026bad5-45d4-481a-a1e2-819803215a91) · [Offline GIF replay](docs/media/first-batch-run.en.gif) · [Try the local demo](examples/agent-demo/README.md) · [Try file cleanup without a model](examples/cleanup-demo/README.md)

---

## Architecture & Scenario Packs

OpenGuardrail decouples the **scenario-agnostic guardrail core**, **reusable channel plugins**, and **declarative Scenario Packs**: authors publish new scenarios declaratively without modifying Go code, and users install, toggle, and compose only the scenarios they need.

[![OpenGuardrail three-layer architecture: Scenario Packs, Channel Plugins, and Core.](docs/images/scenario-packs-architecture.png)](docs/images/scenario-packs-architecture.svg)

- **Clear separation of concerns**: Channel rules (Hook / MCP Proxy) only decide **what to intercept**; once matched, the linked `GuardrailSpec` defines **what evidence is required before allowing execution**.
- **Declarative first**: Packs ship `pack.yaml` and `spec.yaml` with user-editable natural-language instructions in `.guardrail/specs/<pack>.yaml`—zero executable code.
- **Process-external evaluators**: The Go core stays model-agnostic; a scenario can use an independent read-only evaluator (e.g., a CI job, an independent review CLI, or a custom verifier).
- **Multi-pack & direct-rule support**: Multiple enabled packs on the same channel compose with strict `AND` semantics. You can also register direct project command guards (`guardrailctl hook add`) or wrap a single MCP tool (`guardrailctl mcp --tool ... --spec ...`) with just a local `GuardrailSpec` YAML.

See the [Scenario Packs guide](docs/scenario-packs.md) to install, configure, or author your own pack.

---

## Quickstart

### 1. Install or build

On macOS or Linux (arm64 or amd64), install the latest published native release with:

```sh
curl -fsSL https://alibaba.github.io/open-guardrail/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
spec="$HOME/.local/share/open-guardrail/current/packs/test-integrity-gate/spec.yaml"
mcp_spec="$HOME/.local/share/open-guardrail/current/examples/policies/artifact-check.yaml"
```

See [Native installation](docs/native-install.md) for checksum verification, `PATH` setup, and manual archives from [GitHub Releases](https://github.com/alibaba/open-guardrail/releases) (verify offline plugin parity with `guardrailctl --client-version`). Or build all binaries from source with Go (version in [go.mod](go.mod)):

```sh
git clone https://github.com/alibaba/open-guardrail.git
cd open-guardrail && make build
export PATH="$PWD/bin:$PATH"
spec="$PWD/packs/test-integrity-gate/spec.yaml"
mcp_spec="$PWD/examples/policies/artifact-check.yaml"
```

### 2. Guard your first action (no model or external evaluator required)

In the same shell, enter a Git project where you want to try the hook. These commands register the [test-integrity-gate policy](packs/test-integrity-gate/spec.yaml) as a direct rule for `git commit`. The rule requires evidence about deleted, skipped or weakened tests. You or your agent inspect the staged changes and submit the evidence.

```sh
guardrailctl hook add --command 'git commit' --spec "$spec"
guardrailctl hook check --command 'git commit -m "demo"'
```

The first check exits with code 2, lists the `test-integrity` check and its evidence requirements (`staged-change` and `test-preservation`), and prints a `guardrailctl hook prepare` command. It creates no Run or commit. Run the printed command in the same directory to create a Run and get paths to its credential and submission draft.

Reassess this direct rule after any change to HEAD or the staged content. To remove just the example rule, run `guardrailctl hook remove test-integrity-gate` in the same project.

To walk through a complete Run (freeze → submit evidence → `ALLOW`) with zero LLM setup, try the [no-model file cleanup demo](examples/cleanup-demo/README.md) or [Walk through a Run](docs/run-walkthrough.md).

### 3. Connect your channel & evaluator

- **Wrap an MCP server (`guardrailctl mcp`)** — Guard high-impact stdio MCP tools in Cursor, Claude Code, or Cline with argument-bound `ALLOW`:
  ```sh
  guardrailctl mcp --tool promote_artifact --spec "$mcp_spec" \
    -- /absolute/path/to/artifact-mcp
  ```
  See [MCP Proxy](integrations/mcp-proxy/README.md) for multi-tool policies and remote servers.

- **Enable a built-in Scenario Pack (`guardrailctl pack`)** — Install reusable packs for Coding Agents (Claude Code & Codex CLI; opt-in [Cline CLI](docs/cline-cli.md)). For example, `ocr-push-gate` plugs in [open-code-review (`ocr`)](https://github.com/alibaba/open-code-review) as an independent read-only evaluator before `git push`:
  ```sh
  guardrailctl pack install ocr-push-gate --agent all --scope project
  guardrailctl hook doctor --agent all --scope project
  ```
  See [Scenario Packs](docs/scenario-packs.md) to customize `spec.instructions`, evaluate pushes with `guardrailctl hook eval`, uninstall hooks (`guardrailctl hook uninstall --agent all`), or author your own pack with any evaluator.

- **Gate CI/CD, Agent plugins & production rollouts** — Load native plugins for [pi and DeepSeek Harness (DSH)](integrations/agent-plugins/README.md), verify commit- and environment-bound `ALLOW` decisions in [GitHub Actions](integrations/github-actions/README.md), [Jenkins](integrations/jenkins/README.md), [Argo Rollouts](integrations/argo/README.md), [Kubernetes](integrations/k8s_ops/README.md), or try the [first-batch production rollout demo](examples/agent-demo/README.md).

---

## Channels & Integrations

The same scenario-agnostic policy, evidence, and decision contract powers local coding agents, MCP servers, and production delivery pipelines:

| Channel / Integration | What it protects | Guide |
| --- | --- | --- |
| **CLI Hooks (`guardrailctl hook`)** | `PreToolUse` gates for Claude Code and Codex CLI via direct project command rules or Scenario Packs, plus opt-in Cline CLI command hooks | [Local ScenarioPacks](docs/scenario-packs.md) · [Cline CLI](docs/cline-cli.md) |
| **Agent Plugins (`pi` / `DSH`)** | Native host plugins for `pi` (`pi.mjs`) and DeepSeek Harness / DSH (`dsh.mjs`) attaching real tool observations as evidence | [Agent Plugins](integrations/agent-plugins/README.md) · [Plugin Trial](docs/plugin-trial.md) |
| **MCP Proxy (`guardrailctl mcp`)** | Wraps stdio MCP servers (Cursor, Claude Code, Cline); read-only calls pass through, guarded calls require argument-bound `ALLOW` and support lazy per-tool local Spec resolution | [MCP Proxy](integrations/mcp-proxy/README.md) |
| **Production First-Batch Rollout** | Correlate metrics, error logs, code changes, and simulated order states to decide whether to proceed with the next batch | [Agent demo](examples/agent-demo/README.md) |
| **Kubernetes Live-State Ops** | Verify Deployment scale-downs against live cluster state before applying changes | [Kubernetes Ops](integrations/k8s_ops/README.md) |
| **GitHub Actions** | Verifies an unexpired commit- and environment-bound `ALLOW` before deployment | [GitHub Actions](integrations/github-actions/README.md) |
| **Jenkins / Argo Rollouts** | Simulated delivery pipeline gates | [Jenkins](integrations/jenkins/README.md) · [Argo Rollouts](integrations/argo/README.md) |
| **Custom Applications** | Integrate directly with the Go SDK, HTTP API, or CLI | [Go SDK](sdks/go/README.md) · [HTTP API](docs/api.md) · [OpenAPI](api/openapi/openapi.yaml) · [CLI](cmd/guardrailctl/README.md) |

Explore test integrity, single-branch push review and artifact promotion in the [ScenarioPack registry](packs/registry.json) and [pack guide](packs/README.md).

See [all integrations](integrations/README.md) for prerequisites and examples.

---

## How It Works

1. **Define the checks.** Publish a [GuardrailSpec](docs/guardrailspec-reference.md) for a class of actions (a Scene).
2. **Freeze a Run.** The server captures the selected immutable policy revision and the exact operation context (`changeSet`).
3. **Collect evidence.** For `ocr-push-gate`, the Hook runs an independent evaluator and submits its findings. Manual gates record structured evidence from an operator or agent. If the intercepted agent supplies its own evidence, the result is a self-check. [Who evaluates each pack?](packs/README.md#evaluator-trust-boundary) All checks must pass for `ALLOW`.
4. **Enforce and audit.** The execution tool verifies the authoritative Run (`PASS → ALLOW`; `BLOCKED` or `UNKNOWN → DENY`), target match, and validity window, with full history in the embedded Web Console (`open-guardrail serve` → `http://127.0.0.1:8080`).

[![An agent submits evidence, OpenGuardrail records a decision, and the execution tool checks it before acting.](docs/images/readme-hero.png)](docs/images/readme-hero.svg)

[Walk through a Run](docs/run-walkthrough.md) · [Core concepts](docs/concepts.md)

---

## Boundaries & Current Status

- **Local personal mode**: Designed to catch LLM blind spots, self-rationalization, and accidental actions. It is **not** an OS-level sandbox against malicious shell/PTY processes running as the same OS user.
- **Channel coverage**: Each channel only enforces actions routed through it (e.g., hooks do not intercept manual terminal commands or IDE buttons; `guardrailctl hook doctor` reports coverage). `ALLOW` does not grant business permissions.
- **Preview & access model**: `v1alpha1` supports single-instance SQLite and PostgreSQL deployments; API and storage contracts may change during preview. The default console and management API are accessible to anyone who can reach the service—restrict shared deployments to a trusted network or authenticating proxy. See [access and Run credentials](docs/access.md).

[Native installation](docs/native-install.md) · [Configuration](docs/configuration.md) · [Docker behind HTTPS](docs/docker.md)

## Documentation & Community

- [Documentation index](docs/README.md) · [Runs and submissions](docs/runs.md) · [Runtime architecture](docs/architecture.md) · [Extension boundaries](docs/extensions.md) · [Roadmap](docs/development-roadmap.md) · [Release notes](docs/release-notes.md)
- [Contributing](CONTRIBUTING.md) · [GitHub Issues](https://github.com/alibaba/open-guardrail/issues) · [Code of Conduct](CODE_OF_CONDUCT.md) · [SECURITY.md](SECURITY.md)
- [Apache License 2.0](LICENSE) · [Third-party notices](third_party/README.md)
