# Release notes

[Beta.1 release notes](releases/v0.1.0-beta.1.md) · [Upgrade guide](upgrade-beta.1.md)

## Unreleased

- Hooks no longer probe `127.0.0.1:8080` automatically. To use a manually
  started server on that port, set `OPEN_GUARDRAIL_URL=http://127.0.0.1:8080`.
  Otherwise, commands such as `guardrailctl hook setup` may start a separate
  managed daemon. [Restart older managed daemons](api.md#cli-transport)
  after upgrading so they return the required readiness headers.

- Added [migration-retry-gate](../packs/README.md#migration-retry-gate), a
  manual pre-commit check for database migration retries.

- Added read-only effective policy resolution at
  `POST /runtime/v1alpha1/policies:resolve` (and
  `/runtime/v1alpha1/workspaces/{workspaceId}/policies:resolve`), exposed in
  the Go SDK as `ResolvePolicy`, `ResolvePolicyRequest`, and
  `PolicyResolveResponse`. The SDK rejects inconsistent responses, including
  enabled previews missing a Policy or Revision ID and disabled previews with
  Policy data. During read-only policy resolution,
  `resource.ChangeSetRequest` sets `readOnly: true` (omitted on Run creation
  and `actions:check`).

- The [native installer](native-install.md) and product website now default to
  the published `v0.1.0-beta.2` release.

- The Hook plugin registers a Cursor `beforeShellExecution` adapter
  (`guardrailctl-hook setup --agent cursor`, documented in
  [Agent hooks](agent-hooks.md)). Its entry matches `git` commands only and
  fails closed, so a crashed or timed-out checker blocks instead of allowing
  the command.

## v0.1.0-beta.2 (2026-12-23)

See the [v0.1.0-beta.2 release notes](releases/v0.1.0-beta.2.md) and
[upgrade guide](upgrade-beta.2.md).

- **Enforcement modes (`AUDIT` / `ENFORCE`)**: Scenes, Resource Bindings and
  Runs now support `AUDIT` (observation) and `ENFORCE` (hard-blocking) modes
  via migrations `00019_enforcement.sql` and `00020_scene_enforcement.sql` for
  SQLite and PostgreSQL. **Existing Scenes, Bindings and historical Runs
  initialize to `AUDIT` mode**; switch production `CheckAction` gates to
  `ENFORCE` after upgrading if hard blocking on `DENY` is required.
  `NEED_EVIDENCE` blocks in both modes, and new Runs freeze their mode at
  creation time.
- **Web Console Overview & Run clarity**: Added a read-only Overview landing
  page with scoped Run statistics, clearer expired `ALLOW` display,
  severity-ordered check evidence, and stale submission context cleanup when
  switching Runs.
- **Direct administrator grants**: Exposed HTTP APIs and CLI commands to read
  and replace direct administrator grants at platform, workspace, project and
  Scene levels, added `canManage` / `inherited` fields, and supported
  optimistic concurrency checks via `expectedMaintainers` (HTTP 409 on stale
  writes).
- **Binding-only Scenes & clearing default policy**: Scene initialization now
  supports `--set-as-default=false` and clearing a Scene's default policy with
  expected-ID validation. Unbound resources on a binding-only Scene return
  `NOT_ENABLED` without creating a Run.
- **[Git commit packs](../packs/README.md#what-a-commit-decision-covers)** now
  check `HEAD` and the entire Git index on retry, distinguish Git global
  options, read-only queries and commit commands, and include the built-in
  `python-write-failure-gate` ScenarioPack.
- **Docs, SDK & CLI Skill**: Updated the [Cline CLI guide](cline-cli.md) with
  project-scope setup and two-step `--host-probe` verification, clarified
  electronic CLA signing in [CONTRIBUTING.md](../CONTRIBUTING.md), updated
  [dependency license scope](dependency-licenses.md), added case-sensitive
  `exact` reference rules in packaging scripts, added `Client.BuildAgentPayload`
  in `sdks/go` (`sdks/go/v0.2.0`), and synced `skills/open-guardrail` with the
  latest CLI capabilities.

## v0.1.0-beta.1 (2026-12-19)

See the [v0.1.0-beta.1 release notes](releases/v0.1.0-beta.1.md) and
[upgrade guide](upgrade-beta.1.md). `v0.1.0-beta.1` supersedes the [`v0.1.0-alpha.2` prerelease](https://github.com/alibaba/open-guardrail/releases/tag/v0.1.0-alpha.2).

- The [Cline CLI hook](cline-cli.md) now distinguishes invalid tool input
  from commands without authorization in cancellation messages. Rerun
  setup to update an unedited managed hook.

- [Cline CLI checks](cline-cli.md) now honor an explicit `--cwd` for every
  command in a batch. Without it, checks still use `--repo`.

- The [native installer](native-install.md) checks the archive checksum before
  switching versions on macOS and Linux. Switching back to a version without CLI
  plugins removes only the plugin links managed by the installer.

- The [Kubernetes scale-down example](../integrations/k8s_ops/README.md)
  checks a Deployment's identity, version and desired replica count against
  the approved change before handing it to an application-owned writer.

- `guardrailctl` now uses resource/action commands. Replace `scene apply` with
  `scene create` followed, for existing Scenes, by `policy draft save`,
  `policy draft publish`, and `policy revision activate`; `binding put` with
  `binding set`; `run submit` with `run submission create`; `run revision` with
  `run revision get`; `run submission --submission-id` with `run submission get`;
  `run report` with `run report export`; and `run rotate-credential` with
  `run credential rotate`. Rename `--submission-credential-file` to
  `--credential-file` and `--submission` to `--file`. The default output is now
  `table`; automation must pass `--format json` (or `-f json`). `guardrailctl
  mcp` uses `guardrailctl-mcp`, bundled in beta.1 native archives. The
  `mcp-proxy` compatibility entrypoint remains available.

- Recovery adapters exchange command input and output as UTF-8 so Chinese and
  other non-ASCII evidence remains unchanged under non-UTF-8 system locales.

- `POST /api/v1alpha1/scenes/{key}/policies` (`CreatePolicyRequest`) no longer
  accepts the removed `specKey` field; callers still sending `specKey` will
  receive `400 INVALID_ARGUMENT`. Legacy `specKey` idempotency retry formats
  are also removed.

- SQLite `DATETIME` values use the deployment timezone. PostgreSQL
  `TIMESTAMPTZ` preserves instants and displays them in the database session
  timezone. Follow the [date and time checks](operations/local-datetime-cutover.md)
  for a new database.

- Resource administrators now inherit management rights from platform,
  workspace, project and Scene to Policy. Changing another operator's Policy
  or Scene settings can return 403 unless the caller manages that resource or
  an ancestor. Existing Policy maintainer API fields remain available.
- Policy creation, including creation with an initial resource binding, and
  independent binding writes do not require Scene or Policy administration.
  Integrations must authorize access to external resources before writing
  bindings. Changing the Scene default Policy still requires Scene or ancestor
  administration.
- This first user version starts with a new SQLite or PostgreSQL database.
  Historical development schemas are outside the supported setup path. The
  HTTP API updates direct Policy administrators; ancestor grants are available
  to service integrations but have no HTTP management endpoint.
  Workspace-scoped audit queries do not return platform-level administrator
  events.
- Trusted-operator actor IDs use the supplied `operator` directly;
  `trusted_operator_namespace` does not prefix them.
- Run Submission top-level and Check summaries now accept up to 8192 UTF-16
  code units each; Evidence query/result summaries accept up to 4096 each.
  Per-Evidence 16 KiB, 100-Evidence and 1 MiB request limits still apply. Align
  clients and the receiving service before sending longer summaries.
- The separate `guardrailctl-mcp` plugin, invoked as `guardrailctl mcp`, selectively gates stdio MCP tool calls with
  argument-bound Runs, expiring ALLOW reuse, conservative single-statement SQL
  recognition and downstream `destructiveHint` annotations. Ordinary calls make
  no OpenGuardrail HTTP requests. The integration includes a database-write
  Spec, policy example and [client setup guide](../integrations/mcp-proxy/README.md).
  Only Runs created by the current proxy process are accepted; ambiguous SQL
  syntax and function calls require assessment.
- Standalone deployments open directly in the console and CLI without
  administrator accounts, login sessions or Project API Keys. Per-Run Submission
  Credentials remain required. Run creation, inspection and credential rotation
  enforce the configured Host/Origin and write-header protections in both
  standalone and trusted operator modes.
- Prepared [v0.1.0-alpha.1](releases/v0.1.0-alpha.1.md): four native archives,
  one complete plugin installation archive and one checksum file form the six
  Release downloads. Installation metadata travels with the plugin. SBOM and
  provenance verification remain release gates and are queried through GitHub,
  rather than published as separate download files.
- `guardrailctl binding list|put|delete` manages exact resource bindings directly
  through the API. `run create --resources FILE` supplies trusted resource
  references through the existing API. The bilingual resource-binding walkthrough
  includes a disposable real-service CLI acceptance check.

- Prepared the first preview's versioned notes and draft-release workflow.
  See [v0.1.0-alpha.0](releases/v0.1.0-alpha.0.md). The presence of these notes
  does not mean a Release has been published or its native jobs have passed.
- Resource-to-Policy bindings select a fixed published Revision or follow the
  active Revision. Run detail records optional frozen binding selection evidence;
  idempotent binding writes retain before/after audit records. Resource references
  are trusted caller inputs, not independently verified ownership facts.
- One Agent plugin package serves pi and DeepSeek Harness, sharing the
  `scenarios/file-cleanup/` policy, tools, runtime and Skill. Versioned native/plugin
  bundles support checksum-verified installation and deterministic clean trials.
- Go 1.27.5 is the build baseline. The native server and CLI need no Go runtime.
- The first-use demo now runs a file cleanup task against a real local service
  and a controlled file tool. Its browser page shows actual Runs, accepted
  evidence and file effects. The predefined runner needs no model account.
  Requests and batch limits can be changed and rerun; the original Recovery
  contract self-check remains available separately.
- The optional Recovery demo can keep its temporary service and four synthetic
  Runs available for browser inspection with `--keep-running`. Ctrl-C stops the
  service and removes its temporary data and Run credentials.
- First-use instructions now connect demo results to the Runs page, and the demo
  reports Python/Go requirements, build progress and startup exit codes.
- The optional local demo supports Python 3.9+, including the default Python on
  older macOS installations. Maintainer release scripts still need Python 3.12+.

- Add outbound-message and refund reference Specs and a Python execution-side
  callback gate requiring a current ALLOW bound to the exact Scene and action.

## Development preview

This page describes the current preview. For versioned releases, see
[GitHub Releases](https://github.com/alibaba/open-guardrail/releases).

OpenGuardrail is a development preview with a `v1alpha1` HTTP API.

The canonical source repository is
[alibaba/open-guardrail](https://github.com/alibaba/open-guardrail), and the Go
module path is `github.com/alibaba/open-guardrail`. Source consumers must use
this path instead of the earlier temporary `open-guardrail` module name.

### Included capabilities

- A standalone Go service, the `guardrailctl` HTTP client and an embedded
  management UI.
- Direct console, API and CLI access in the default workspace and project,
  with network or reverse-proxy access controls for shared deployments.
- Scenes, editable Draft Revisions, immutable published Revisions and separate
  activation of a published Revision.
- Runs that freeze the evaluation context, selected policy and deadline;
  complete intermediate and final Submissions; structured evidence; stored
  decisions and expiry.
- Per-Run Submission Credentials that are separate from management access and can be
  replaced while the Run is open.
- SQLite and PostgreSQL storage, with one service instance per database.
- Exact resource bindings and frozen binding selection evidence; the public
  distribution uses caller-supplied references without an external resolver.
- A matched pi/DeepSeek Harness plugin and a reusable file-cleanup scenario.
- A synthetic local Recovery Agent example, a deterministic self-check and
  reference Jenkins and Argo Rollouts demos.

### Distribution scope

The native packaging matrix contains both `open-guardrail` and `guardrailctl`:

| Operating system | Architectures | Archive platform name |
| --- | --- | --- |
| Linux | amd64, arm64 | `linux-amd64`, `linux-arm64` |
| macOS | amd64, arm64 | `darwin-amd64`, `darwin-arm64` |

These binaries require no Go, Node.js or Python runtime. The optional synthetic
self-check requires Python 3.9+. The repository also includes a Docker Compose
example behind HTTPS; an official container registry is not defined yet.
There is no Windows archive in the current packaging matrix.

Builds for another platform are cross-compiled. Each target still needs its
native archive verification before being published; a successful cross-build
does not establish that verification. See [release verification](releases.md).

### Compatibility and security maintenance

The HTTP API is `v1alpha1`. API, CLI, Spec and storage contracts can change during
the preview. Use the server and CLI from the same archive by default, and check
the server's advertised CLI compatibility when mixing versions. No stable public
Go provider or server-composition API is included.

Run Decisions and delivery gate outcomes use `ALLOW` and `DENY`.
`PASS` produces `ALLOW`; `BLOCKED` and `UNKNOWN` produce `DENY`. Delivery gates
also deny execution when their independent evidence validation fails.

Fixes target the default branch and subsequent preview builds. There are no
maintenance branches, backported security fixes or fixed security-response times.
Report vulnerabilities using [SECURITY.md](../SECURITY.md).

For the first user version, start with a new SQLite or PostgreSQL database.
`auto` applies the bundled schema before opening the listener. Historical
development schemas are outside the supported setup path; see
[storage configuration](configuration.md#schema-migration-mode).

### Known limitations

- The server validates evidence structure and completeness, but does not prove
  that submitted observations are true. Integrations verify observations and
  control their own actions.
- Evaluator registration and attestation, Execution Claims, ActionResults,
  multi-instance operation and replaceable identity/provider APIs remain planned.
- Delivery examples use synthetic observations. The GitHub Actions deployment
  recipe and Argo CD sync hooks are not implemented.
- Remote deployments require HTTPS through a trusted reverse proxy and the
  documented deployment protections.
