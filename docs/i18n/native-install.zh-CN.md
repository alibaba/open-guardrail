# 安装原生预览版

从 alpha.1 切换到 beta.1 时，跳过未公开的 alpha.2 候选包。
请先阅读 [beta.1 版本说明](../releases/v0.1.0-beta.1.md)和[升级与验收指南](upgrade-beta.1.zh-CN.md)。

本页介绍当前已发布的 **v0.1.0-beta.1**。服务端、CLI 及随包附带的 `hook`、`pack`、`mcp` 插件可直接在 Linux 或 macOS 运行，无需 Go、Node.js 或 Python；可选 Python 示例需要 Python 3.9+。

## 一键安装

在 macOS 或 Linux（arm64 或 amd64）终端执行：

```sh
curl -fsSL https://alibaba.github.io/open-guardrail/install.sh | sh
```

[安装脚本](https://alibaba.github.io/open-guardrail/install.sh)默认安装 `v0.1.0-beta.1`，会自动选择对应平台的原生归档并按同一版本的 `SHA256SUMS` 校验 SHA-256。完整包保存在 `~/.local/share/open-guardrail/`，服务端、CLI 及随包附带的插件（`guardrailctl-hook`、`guardrailctl-pack`、`guardrailctl-mcp`）通过符号链接放入 `~/.local/bin`。脚本无需 sudo，不修改 Shell 配置、不覆盖已有命令，也不会自动启动服务。

如有 PATH 提示，请将第一行加入 Shell 配置，并离线核对客户端与插件版本一致性：

```sh
export PATH="$HOME/.local/bin:$PATH"
guardrailctl --client-version
for plugin in hook pack mcp; do guardrailctl "$plugin" --client-version; done
```

也可以在独立临时目录下载并审阅脚本，再指定已公开的版本安装：

```sh
(
  cd "$(mktemp -d)" || exit 1
  curl -fsSL https://alibaba.github.io/open-guardrail/install.sh -o install.sh || exit 1
  less install.sh
  sh install.sh v0.1.0-beta.1
)
```

运行下文的 Demo 或服务时，用安装目录代替解压目录。重装会比对原版本目录中的所有文件，请将脚本和持久数据放在目录外。已有数据请先停服并备份，移到独立目录后用 `--data-dir` 指向该目录：

```sh
cd "$HOME/.local/share/open-guardrail/current"
```

如需独立[验证发布者身份](../releases.md#verify-release-provenance)，请按下文手动下载并核验后再安装。

## 选择平台下载

打开 [v0.1.0-beta.1 发行下载页](https://github.com/alibaba/open-guardrail/releases/tag/v0.1.0-beta.1)，选择对应 macOS / Linux 和 amd64 / arm64 的原生归档，以及同一版本的 `SHA256SUMS`。按[归档校验说明](../releases.md#check-and-try-a-downloaded-archive)核对后解压到空目录，并执行 `./guardrailctl --client-version` 与 `for plugin in hook pack mcp; do ./guardrailctl "$plugin" --client-version; done` 核对 CLI 与三个插件齐备且版本一致。

在 `pi` 或 DeepSeek Harness（DSH）中使用时，再下载同版本的插件安装包（`openguardrail-agent-plugins-preview-0.1.0-beta.1-install.tar.gz`），按[插件试用指南](../plugin-trial.zh-CN.md)操作。

## 体验文件清理 Demo

在安装或解压目录中运行：

```sh
python3 examples/cleanup-demo/demo.py
```

直接打开输出的 **Demo** 与 **Console** 地址即可体验（无需登录）。示例不调用模型，会实际操作临时文件。按 Ctrl-C 停止服务并清理临时数据。

## 启动持久服务

在安装或解压目录中运行：

```sh
open-guardrail serve --data-dir "$HOME/.local/state/open-guardrail/beta.1"
```

控制台与管理 API 默认在 `http://127.0.0.1:8080` 提供[直连访问](access.zh-CN.md)。请保持服务仅监听本机回环地址，或在共享部署前加上访问控制。

## 体验首批发布检查

准备好 Python 3.9+，在编程助手（如 Claude Code、Cursor 或 Codex CLI）中打开安装或解压目录即可运行，无需 Go 或 Make：

> 用 $open-guardrail-demo 跑一遍首批检查，告诉我下一批能不能发。

默认模拟订单已扣款但状态仍为 `pending`，预期结果为 `BLOCKED / DENY`。服务停止后仍可在 `data/first-batch-reports/` 查看报告。
