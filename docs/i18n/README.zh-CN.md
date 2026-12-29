<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../images/logo-wordmark-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="../images/logo-wordmark-light.png">
  <img src="../images/logo-wordmark-light.png" width="260" alt="OpenGuardrail">
</picture>

[English](../../README.md) | 简体中文

### AI Agent 动手前，先查证、再放行

**场景无关的通用门禁核心，配合可复用通道插件与声明式场景包（Scenario Packs）——覆盖静态规则管不住的高危 AI 操作。**

[![Go 1.27+](https://img.shields.io/badge/Go-1.27%2B-00ADD8?logo=go&logoColor=white)](../../go.mod)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](../../LICENSE)

[1 分钟演示](#1-分钟看懂-openguardrail以模拟发布门禁为例) · [架构与场景包](#架构与场景包) · [快速上手](#快速上手) · [通道与集成](#通道与集成) · [工作原理](#工作原理) · [文档](../README.md)

</div>

---

## 为什么需要 OpenGuardrail？

别再只靠系统提示词祈祷 AI Agent 不出事故——**拿不出合规证据，就拒绝放行**。当 AI Agent 操作真实系统——推送代码、调用 MCP 工具、晋级产物或推进生产发布——大量关键风险**无法靠静态规则枚举**。判断一次操作是否违背业务不变量、遗漏关键上下文或引入隐性副作用，需要结合多源证据对照自然语言标准做综合判断。

| 方案 | 擅长什么 | 核心盲区 |
| --- | --- | --- |
| **系统提示词 / 权限弹窗** | 临时提醒 | 容易被绕过或习惯性放行，无结构化证据与审计留痕 |
| **静态规则（正则、Linter、`pre-push`、黑名单）** | 固定语法/模式检查 | 无法理解业务语义、跨源上下文与隐性逻辑风险 |
| **OpenGuardrail** | **自然语言 Spec，支持独立评估或手动举证** | Agent 自行举证时，可能再次遗漏原有问题 |

*Agent 提出操作，门禁核验证据并决定是否放行。*
*当前状态：`v1alpha1` 预览版，详见[边界与当前状态](#边界与当前状态)。*

### 1 分钟看懂 OpenGuardrail（以模拟发布门禁为例）

这段 1 分钟演示基于模拟订单数据，展示 OpenGuardrail 的核心工作机制：证据不完整时禁止推进第二批；发布流程不变即可用自然语言升级规则（`v1 → v2`）；即使监控与告警全绿，业务一致性检查也能拦下“已扣款但状态仍为 `pending`”的潜在风险（`BLOCKED / DENY`），并在 Web Console 留存完整依据。

https://github.com/user-attachments/assets/917ff03c-3c23-43cd-b443-223a0642900b

[观看 1 分钟演示视频](https://github.com/user-attachments/assets/917ff03c-3c23-43cd-b443-223a0642900b) · [离线动图预览](../media/first-batch-run.gif) · [本地试跑该演示](../../examples/agent-demo/README.md) · [无需模型体验文件清理](../../examples/cleanup-demo/README.md)

---

## 架构与场景包

OpenGuardrail 将**场景无关的门禁核心**、**可复用通道插件**与**声明式场景包**（Scenario Packs）解耦：作者无需修改 Go 代码即可声明式定义新场景，使用者按需安装、启停并组合多个场景。

[![OpenGuardrail 三层架构：声明式场景包、可复用通道插件与场景无关的门禁核心。](../images/scenario-packs-architecture.zh-CN.png)](../images/scenario-packs-architecture.zh-CN.svg)

- **拦与审分工清晰**：通道规则（Hook / MCP Proxy）只决定**拦什么**，命中后交由对应的 `GuardrailSpec` 定义**必须提交哪些证据才放行**。
- **声明式优先**：场景包仅包含 `pack.yaml` 与 `spec.yaml`，项目内自然语言规则写在 `.guardrail/specs/<pack>.yaml`，零可执行代码。
- **进程外评估器**：Go 核心保持轻量且不绑定任何模型，各场景可插拔独立只读评估器（如 CI 任务、独立评审 CLI 或自定义验证脚本）。
- **多包组合与直接规则**：同一通道启用多个场景包时采用严格 `AND`（一票否决）语义；也可以只用一份本地 `GuardrailSpec` YAML，直接通过 `guardrailctl hook add` 保护任意项目命令，或用 `guardrailctl mcp --tool ... --spec ...` 保护单个 MCP 工具。

详见[本地 ScenarioPack 指南](scenario-packs.zh-CN.md)。

---

## 快速上手

### 1. 安装或构建

在 macOS 或 Linux（arm64 / amd64）上，可通过一行命令安装最新发布的原生版本：

```sh
curl -fsSL https://alibaba.github.io/open-guardrail/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
spec="$HOME/.local/share/open-guardrail/current/packs/test-integrity-gate/spec.yaml"
mcp_spec="$HOME/.local/share/open-guardrail/current/examples/policies/artifact-check.yaml"
```

校验方式、`PATH` 配置以及 [GitHub Releases](https://github.com/alibaba/open-guardrail/releases) 手动归档下载详见[下载安装](native-install.zh-CN.md)（安装后可用 `guardrailctl --client-version` 离线核对插件版本一致性）。也可以直接用 Go（版本见 [go.mod](../../go.mod)）从源码构建全套二进制：

```sh
git clone https://github.com/alibaba/open-guardrail.git
cd open-guardrail && make build
export PATH="$PWD/bin:$PATH"
spec="$PWD/packs/test-integrity-gate/spec.yaml"
mcp_spec="$PWD/examples/policies/artifact-check.yaml"
```

### 2. 保护你的第一条高危操作（无需模型或外部评估器）

在同一终端进入要试用的 Git 项目。下面的命令用 [test-integrity-gate 策略](../../packs/test-integrity-gate/spec.yaml) 为 `git commit` 直接注册一条 Hook 规则。你或你的 Agent 需要检查暂存区的改动，提交证据说明测试是否被删除、跳过或弱化。

```sh
guardrailctl hook add --command 'git commit' --spec "$spec"
guardrailctl hook check --command 'git commit -m "demo"'
```

首次检查返回退出码 2，列出检查项 `test-integrity` 和两项证据要求（`staged-change`、`test-preservation`），并打印 `guardrailctl hook prepare` 命令。此时还没有创建 Run，也没有产生提交。在原目录执行打印的命令，才会创建 Run 并返回凭据和提交草稿的文件路径。

这条直接注册的规则在 HEAD 或暂存内容变化后需要重新评估。试用结束后，在同一项目运行 `guardrailctl hook remove test-integrity-gate` 即可单独移除示例规则。

如果想零模型体验一次完整闭环（冻结 Run → 提交证据 → `ALLOW`），可运行[无模型文件清理示例](../../examples/cleanup-demo/README.md)或参考[手动完成一次评估](run-walkthrough.zh-CN.md)。

### 3. 按场景接入通道与评估器

- **包裹 MCP Server（`guardrailctl mcp`）** — 为 Cursor / Claude Code / Cline 中的高危 stdio MCP 工具加上参数绑定 `ALLOW` 门禁：
  ```sh
  guardrailctl mcp --tool promote_artifact --spec "$mcp_spec" \
    -- /absolute/path/to/artifact-mcp
  ```
  多工具策略与远端服务配置见 [MCP 代理指南](../../integrations/mcp-proxy/README.md)。

- **安装内置场景包（`guardrailctl pack`）** — 面向 Coding Agent（Claude Code 与 Codex CLI；以及可选的 [Cline CLI](../cline-cli.md)）一键启用可复用场景包。例如，`ocr-push-gate` 以 [open-code-review（`ocr`）](https://github.com/alibaba/open-code-review) 作为独立只读评估器，在 `git push` 前执行语义审查：
  ```sh
  guardrailctl pack install ocr-push-gate --agent all --scope project
  guardrailctl hook doctor --agent all --scope project
  ```
  定制 `spec.instructions`、用 `guardrailctl hook eval` 评估推送、卸载钩子（`guardrailctl hook uninstall --agent all`）或接入任意自定义评估器，详见[本地 ScenarioPack 指南](scenario-packs.zh-CN.md)。

- **接入 Agent 插件、CI/CD 与生产发布门禁** — 加载 [pi 与 DeepSeek Harness（DSH）原生插件](../../integrations/agent-plugins/README.zh-CN.md)，或在 [GitHub Actions](../../integrations/github-actions/README.md)、[Jenkins](../../integrations/jenkins/README.md)、[Argo Rollouts](../../integrations/argo/README.md)、[Kubernetes 实态操作](../../integrations/k8s_ops/README.md) 与[生产首批发布复核示例](../../examples/agent-demo/README.md)中核验绑定提交与环境的 `ALLOW` 决策。

---

## 通道与集成

同一套场景无关的策略、证据与裁决契约，可同时支撑本地 Coding Agent、MCP 工具与生产交付流水线：

| 通道 / 集成 | 保护对象 | 接入指南 |
| --- | --- | --- |
| **CLI Hook（`guardrailctl hook`）** | 面向 Claude Code / Codex CLI 的 `PreToolUse` 门禁（直接项目命令护栏或场景包），以及可选的 Cline CLI 命令钩子 | [本地场景包](scenario-packs.zh-CN.md) · [Cline CLI](../cline-cli.md) |
| **Agent 插件（`pi` / `DSH`）** | 面向 `pi`（`pi.mjs`）与 DeepSeek Harness / DSH（`dsh.mjs`）的宿主原生插件，自动将真实工具观测附作证据 | [Agent 插件](../../integrations/agent-plugins/README.zh-CN.md) · [插件试用指南](../plugin-trial.zh-CN.md) |
| **MCP 代理（`guardrailctl mcp`）** | 包裹 stdio MCP Server（Cursor / Claude Code / Cline）；只读直通，受控调用需参数绑定 `ALLOW`，支持单工具懒解析本地 Spec | [MCP 代理](../../integrations/mcp-proxy/README.md) |
| **生产首批发布复核** | 结合监控指标、错误日志、代码 Diff 与模拟订单状态，判断是否继续下一批发布 | [Agent 示例](../../examples/agent-demo/README.md) |
| **Kubernetes 实态操作** | 在执行 Deployment 缩容前结合集群实时状态核验是否放行 | [Kubernetes 实态门禁](../../integrations/k8s_ops/README.md) |
| **GitHub Actions** | 在独立部署任务中核验绑定提交与环境的未过期 `ALLOW` | [GitHub Actions](../../integrations/github-actions/README.md) |
| **Jenkins / Argo Rollouts** | 用模拟数据体验交付流水线门禁 | [Jenkins](../../integrations/jenkins/README.md) · [Argo Rollouts](../../integrations/argo/README.md) |
| **接入自有应用** | 通过 Go SDK、HTTP 接口或 CLI 集成 | [Go SDK](../../sdks/go/README.md) · [HTTP API](api.zh-CN.md) · [OpenAPI](../../api/openapi/openapi.yaml) · [CLI](cli.zh-CN.md) |

在[场景包清单](../../packs/registry.json)和[场景包指南](../../packs/README.md)中查看测试完整性、单分支推送评审和制品晋级示例。

各集成的适用范围和准备工作见[集成指南](integrations.zh-CN.md)。

---

## 工作原理

1. **定义检查项**：为同一类操作建立场景（Scene），用 [GuardrailSpec](guardrailspec-reference.zh-CN.md) 定义检查项与证据要求。
2. **冻结 Run**：服务端固化本次选用的不可变策略版本与精确操作上下文（`changeSet`）。
3. **收集证据**。`ocr-push-gate` 由 Hook 调用独立评估器并直接提交结果。手动举证门禁记录操作者或 Agent 提交的结构化证据。被拦截的 Agent 自行举证属于自查。所有检查项均通过才会得到 `ALLOW`。详见[各场景包的信任边界](../../packs/README.md#evaluator-trust-boundary)。
4. **执行前复核与审计**：执行工具读取权威 Run（`PASS → ALLOW`；`BLOCKED` / `UNKNOWN → DENY`），核对操作目标与有效期，完整记录留存于内嵌控制台（`open-guardrail serve` → `http://127.0.0.1:8080`）。

[![Agent 提交检查结果和证据，OpenGuardrail 记录决策，执行工具在操作前核验。](../images/readme-hero.zh-CN.png)](../images/readme-hero.zh-CN.svg)

[手动完成一次评估](run-walkthrough.zh-CN.md) · [核心概念](concepts.zh-CN.md)

---

## 边界与当前状态

- **本地个人模式边界**：用于拦截 LLM 认知偏差、偷懒自证清白与非恶意误操作，**不作为**对抗同 OS 用户下恶意 Shell/PTY 进程的操作系统级沙箱。
- **覆盖范围**：每个通道仅作用于经过该通道的调用（例如 Hook 不拦截外部终端命令或 IDE 按钮，`guardrailctl hook doctor` 会如实汇报覆盖范围）。`ALLOW` 不授予业务权限。
- **预览状态与访问边界**：`v1alpha1` 支持 SQLite 与 PostgreSQL 单实例部署，预览期间 API 与存储契约可能调整。默认部署下能访问服务的调用方即可使用控制台和管理 API，共享部署请限制在可信网络内或配合带认证的反向代理，详见[访问方式与 Run 凭据](access.zh-CN.md)。

[下载安装](native-install.zh-CN.md) · [配置与存储](configuration.zh-CN.md) · [Docker 部署](docker.zh-CN.md)

## 文档与社区

- [文档目录](../README.md) · [Run 与提交](runs.zh-CN.md) · [运行时架构](architecture.zh-CN.md) · [扩展边界](../extensions.md) · [开发路线图](development-roadmap.zh-CN.md) · [版本说明](../release-notes.md)
- [贡献指南](../../CONTRIBUTING.md) · [问题反馈](https://github.com/alibaba/open-guardrail/issues) · [行为准则](../../CODE_OF_CONDUCT.md) · [安全策略](../../SECURITY.md)
- [Apache License 2.0](../../LICENSE) · [第三方声明](../../third_party/README.md)
