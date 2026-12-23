# 升级到 v0.1.0-beta.2

[English](../upgrade-beta.2.md) · [版本说明](../releases/v0.1.0-beta.2.md)

beta.2 在 `v0.1.0-beta.1` 基础上新增执行模式（`AUDIT` / `ENFORCE`）、只读控制台总览、直接管理员授权接口、仅绑定场景、绑定暂存区快照的 Git 提交场景包以及 `sdks/go/v0.2.0`。下载和安装命令以 [beta.2 版本说明](../releases/v0.1.0-beta.2.md)为准。服务、CLI、插件和文档应使用同一版本。

## 切换前

1. **先停写并完成备份。** 将 SQLite 或 PostgreSQL 数据库、配置、凭据与旧版安装包一起备份，并在隔离环境验证可恢复。
2. **重点确认 `AUDIT` 默认值（服务端 `CheckAction` 行为变化）。** 迁移脚本 `00019_enforcement.sql` 与 `00020_scene_enforcement.sql` 为 `policy_binding`、`guardrail_run` 和 `scene` 新增 `enforcement` / `default_enforcement` 列，默认值均为 `AUDIT`：
   - 所有存量 Scene、存量 Binding 和历史 Run 在迁移后都会初始化为 `AUDIT`（观察模式）。
   - 在 `AUDIT` 模式下，`DENY` 仍会如实记录在 Run 与报告中，但 `CheckAction` 不会硬阻断执行；`NEED_EVIDENCE` 在两种模式下均仍阻塞。
   - 新建 Run 会在创建时冻结当时的执行模式。
   - **如你依赖 `CheckAction` 做硬拦截**：迁移完成后，请立即将需要硬阻断的 Scene 默认策略与 Resource Binding 显式切换为 `ENFORCE`。
3. **执行数据库迁移 `00019` 与 `00020`。**
   - `auto` 模式下，服务会在启动监听前自动执行 `00019_enforcement.sql` 和 `00020_scene_enforcement.sql`。
   - `external` 模式下，请先按所用数据库驱动（SQLite 或 PostgreSQL）手工执行两份迁移再启动 beta.2。服务就绪不能证明外部表结构完整，详见[存储配置](../configuration.md#schema-migration-mode)。
4. **回滚方案。** 停止 beta.2 写入，将 beta.1 二进制、配置与升级前配套数据库备份一起恢复，并单独核对切换窗口内新产生的评估记录。

## 升级后核对并切换执行模式

先用 CLI 查询现有绑定，再通过 HTTP API 将需要硬阻断的 Scene 默认策略或 Resource Binding 从 `AUDIT` 切换为 `ENFORCE`（当前公共 `guardrailctl binding set` 尚未提供 `--enforcement` 参数）：

```sh
guardrailctl binding list --scene <scene-key> --format json

# 将 Resource Binding 切换为 ENFORCE（若 resourceId 含 '/' 请先 URL 编码）
curl -fsS -X PUT \
  "http://127.0.0.1:8080/api/v1alpha1/scenes/<scene-key>/bindings/<kind>/<resource-id>" \
  -H 'Content-Type: application/json' \
  -H 'X-Guardrail-CSRF: 1' \
  -d '{"policyId":"<policy-id>","enforcement":"ENFORCE"}'

# 将 Scene 默认策略切换为 ENFORCE
curl -fsS -X PUT \
  "http://127.0.0.1:8080/api/v1alpha1/scenes/<scene-key>/default-policy" \
  -H 'Content-Type: application/json' \
  -H 'X-Guardrail-CSRF: 1' \
  -d '{"policyId":"<policy-id>","expectedDefaultPolicyId":"<policy-id>","defaultEnforcement":"ENFORCE"}'
```

更新请求中省略 `enforcement` / `defaultEnforcement` 字段时会保留原值，不会意外重置。完整执行模式语义见 [CheckAction](../action-checks.md)。

## 验证原生包

按[来源验证指南](../releases.md#verify-release-provenance)使用 `0.1.0-beta.2` 和标签对应的完整提交号核验下载文件。在新建的解压目录中执行以下命令；如已使用安装脚本安装本版本，请先进入 `~/.local/share/open-guardrail/current`：

```sh
export PATH="$PWD:$PATH"
guardrailctl --client-version
for plugin in hook pack mcp; do guardrailctl "$plugin" --client-version; done
guardrailctl pack search --channel mcp
python3 -B examples/agent-demo/smoke.py
python3 -B examples/business-id/smoke.py --binaries .
```

四次版本输出应一致。可选的演示自检需要 Python 3.9+。对 Git 提交场景包，请确认在审批后改动暂存区会触发重新评估，而不是复用旧裁决。

## 发行验收清单

- [ ] 确认拟打标的主干提交已通过 CI，并包含同版本发行说明与双语升级指南。
- [ ] 完成 SQLite 与 PostgreSQL 迁移 `00019_enforcement.sql`、`00020_scene_enforcement.sql` 的升级与回滚演练，确认存量 Scene/Binding 初始化为 `AUDIT`，切换 `ENFORCE` 后 `DENY` 正常硬阻断。
- [ ] Linux 和 macOS 的 `amd64`、`arm64` 四个平台分别完成原生构建、哈希与来源验证及安装验收。
- [ ] 重新下载草稿附件，在无源码、无 Go 环境验证插件发现、控制台 Overview 展示、直接授权校验及 `python-write-failure-gate` 场景包干跑。
- [ ] 公开发布并验证下载链接后，再切换官网、安装脚本默认版本与 `README.md` 到 `v0.1.0-beta.2`（`sdks/go/README.md` 保持与对应 Go SDK 标签版本一致，如 `v0.2.0`）。
