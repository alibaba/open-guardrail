# Moving to v0.1.0-beta.2

[中文](i18n/upgrade-beta.2.zh-CN.md) · [Release notes](releases/v0.1.0-beta.2.md)

Beta.2 builds on `v0.1.0-beta.1` with enforcement modes (`AUDIT` / `ENFORCE`),
read-only Console Overview, direct administrator grant APIs, binding-only
Scenes, staged-snapshot Git commit packs, and `sdks/go/v0.2.0`. Use the
[versioned notes](releases/v0.1.0-beta.2.md) for the beta.2 download and
installation command. Keep binaries, plugins and documentation together.

## Before switching

1. **Stop writes and back up first.** Back up the SQLite or PostgreSQL
   database, configuration, credentials and previous bundle together, and test
   restoration in isolation.
2. **Review the `AUDIT` enforcement default (breaking behavior change for
   server-side `CheckAction`).** Migrations `00019_enforcement.sql` and
   `00020_scene_enforcement.sql` add `enforcement` / `default_enforcement`
   columns with `DEFAULT 'AUDIT'` on `policy_binding`, `guardrail_run` and
   `scene`:
   - Existing Scenes, existing Bindings and historical Runs are initialized to
     `AUDIT` (observation mode).
   - In `AUDIT` mode, `DENY` verdicts are still recorded and visible in Runs
     and reports, but `CheckAction` does not hard-block execution.
     `NEED_EVIDENCE` still blocks in both `AUDIT` and `ENFORCE` modes.
   - New Runs freeze the active enforcement mode at creation time.
   - **Action required if you enforce blocks via `CheckAction`**: after
     migrations complete, explicitly set `ENFORCE` on each Scene default and
     Resource Binding that must hard-block `DENY`.
3. **Apply schema migrations `00019` and `00020`.**
   - In `auto` mode, the server applies `00019_enforcement.sql` and
     `00020_scene_enforcement.sql` at startup before opening the HTTP listener.
   - In `external` mode, apply both migrations for your driver (SQLite or
     PostgreSQL) before starting the beta.2 binary. Readiness alone cannot
     confirm an external schema. See
     [database migration mode](configuration.md#schema-migration-mode).
4. **Rollback plan.** Stop beta.2 writes, restore the beta.1 binaries,
   configuration and matching pre-upgrade database backup together, and
   reconcile any Runs created during the window separately.

## Check enforcement modes after upgrading

Inspect existing Bindings with the CLI, then switch any production Scene
default or Resource Binding that requires hard blocking from `AUDIT` to
`ENFORCE` through the HTTP API (the public `guardrailctl binding set` command
does not yet expose `--enforcement`):

```sh
guardrailctl binding list --scene <scene-key> --format json

# Switch a Resource Binding to ENFORCE (URL-encode resourceId if it contains '/')
curl -fsS -X PUT \
  "http://127.0.0.1:8080/api/v1alpha1/scenes/<scene-key>/bindings/<kind>/<resource-id>" \
  -H 'Content-Type: application/json' \
  -H 'X-Guardrail-CSRF: 1' \
  -d '{"policyId":"<policy-id>","enforcement":"ENFORCE"}'

# Switch a Scene's default policy to ENFORCE
curl -fsS -X PUT \
  "http://127.0.0.1:8080/api/v1alpha1/scenes/<scene-key>/default-policy" \
  -H 'Content-Type: application/json' \
  -H 'X-Guardrail-CSRF: 1' \
  -d '{"policyId":"<policy-id>","expectedDefaultPolicyId":"<policy-id>","defaultEnforcement":"ENFORCE"}'
```

Update calls that omit `enforcement` / `defaultEnforcement` preserve the
existing mode rather than resetting it. See [CheckAction](action-checks.md) for
full enforcement semantics.

## Try a verified native archive

Follow [release verification](releases.md#verify-release-provenance) with
version `0.1.0-beta.2` and the tag's full commit. From a fresh extraction
directory or, after installing this version with the installer, from
`~/.local/share/open-guardrail/current`:

```sh
export PATH="$PWD:$PATH"
guardrailctl --client-version
for plugin in hook pack mcp; do guardrailctl "$plugin" --client-version; done
guardrailctl pack search --channel mcp
python3 -B examples/agent-demo/smoke.py
python3 -B examples/business-id/smoke.py --binaries .
```

All four versions should match. The optional smoke tests require Python 3.9+.
For Git commit packs, verify that modifying the staged index after an approval
triggers re-evaluation rather than reusing the prior decision.

## Release checklist

- [ ] Confirm the exact `main` commit passed CI and includes these versioned
      notes and upgrade guides.
- [ ] Verify SQLite and PostgreSQL upgrade and rollback with migrations
      `00019_enforcement.sql` and `00020_scene_enforcement.sql`, confirming
      existing Scenes/Bindings initialize to `AUDIT` and switching to `ENFORCE`
      hard-blocks `DENY`.
- [ ] Verify native builds, checksums, provenance and installation on Linux and
      macOS for `amd64` and `arm64`.
- [ ] Recheck downloaded draft assets without source or Go. Verify plugin
      discovery, Console Overview rendering, direct-grant checks and
      `python-write-failure-gate` pack dry-run in a disposable project.
- [ ] Check the published downloads before updating the website, installer
      default and `README.md` to `v0.1.0-beta.2` (and keeping
      `sdks/go/README.md` aligned with the corresponding Go SDK tag, e.g.
      `v0.2.0`).
