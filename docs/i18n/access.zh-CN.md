# 访问方式与 Run 提交凭据

OpenGuardrail 启动后即可使用。直接打开控制台，或通过 API、CLI 操作，
无需管理员账号、密码、登录、会话文件和 Project API Key。
服务自动准备默认 workspace 和 project。

能够访问服务的调用方可以管理 Scene、Spec、绑定、Run 和审计记录，也可以轮换
未结束 Run 的提交凭据。默认监听 `127.0.0.1:8080`；共享部署应使用可信网络或
具有认证能力的反向代理。远程部署仍要求配置 HTTPS 源、可信 TLS 代理及精确的
Host/Origin 校验。页面和 CLI 自动携带写请求所需的 `X-Guardrail-CSRF: 1`。

## Run 提交凭据

创建 Run 时仍会签发绑定该 Run 的提交凭据。提交中间或最终评估必须使用该凭据，
并继续校验有效期、Run 状态、证据和裁决一致性。凭据文件需为权限 `0600` 的普通文件，
保存在源码目录之外。Run 凭据只用于对应的 Submission 接口。

```sh
umask 077
guardrail_credentials_dir=$(mktemp -d)
guardrailctl scene apply --key recovery --name Recovery   --spec ./examples/policies/recovery.yaml --publish
guardrailctl run create --scene recovery --change-set ./change-set.json   --submission-credential-file "$guardrail_credentials_dir/run.json"
guardrailctl run get run_EXAMPLE
guardrailctl run submit run_EXAMPLE --submission ./submission.json   --submission-credential-file "$guardrail_credentials_dir/run.json"
```

重试与轮换规则见 [Run 指南](runs.zh-CN.md)。

## 可信操作者模式

`trusted_operator_namespace` 启用纯 API 操作者模式。服务直接使用传入的
`operator` 作为身份标识；配置值不添加前缀，也不验证身份。接入方应在传入
操作者 ID 前完成身份验证。资源管理员权限从平台、workspace、project、
Scene 向 Policy 继承。Policy 的 `maintainers` 仅列出直接管理员。创建
Policy（包括附带初始资源绑定）和独立修改绑定均不要求 Scene 或 Policy
管理员权限；接入方调用绑定写接口前须核验外部资源的访问权限，以及选择或
移除其保护 Policy 的权限。修改 Scene 默认 Policy 等 Scene 级管理操作仍
要求 Scene 或祖先资源的管理员权限。
