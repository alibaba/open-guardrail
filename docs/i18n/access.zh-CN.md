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
guardrailctl scene create --key recovery --name Recovery   --spec ./examples/policies/recovery.yaml
guardrailctl run create --scene recovery --change-set ./change-set.json   --credential-file "$guardrail_credentials_dir/run.json"
guardrailctl run get run_EXAMPLE
guardrailctl run submission create run_EXAMPLE --file ./submission.json   --credential-file "$guardrail_credentials_dir/run.json"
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

## 管理直接授权

可信操作者模式下，在 `/api/v1alpha1/workspaces/{workspaceId}/` 后拼接资源路径，并通过
`?projectId={projectId}` 指定项目。平台、空间和项目的路径分别为
`resource-admins/platform`、`resource-admins/workspace`、`resource-admins/project`。
场景使用 `scenes/{key}/maintainers`。GET 查询直接管理员，PUT 整体替换，
例如 `{"maintainers":["alice","bob"]}`。策略通过 GET 策略详情查询，
通过 PUT `policies/{policyId}/maintainers` 更新。列表须含 1 到 100 个不重复的操作者。
首位平台或空间管理员须通过可信初始化流程配置。管理员接口校验有效管理权限，变更会写入审计。

空间、场景和策略响应中的 `canManage` 表示当前用户的有效管理权限。
场景和策略的 `inherited` 为真表示仅通过上级授权。调整授权后应重新查询。
写入事务会重新校验权限。管理权限不能代替提交凭证，也不能绕过仓库源码管理流程。

CLI 支持 `scene resource-admins workspace`、`scene set-resource-admins workspace alice bob`、
`scene admins recovery`、`scene set-admins recovery bob` 和 `policy set-admins pol_example alice`。
可信模式应通过已认证的网关访问，并明确指定空间和项目。场景和策略都支持 `rename`。
删除场景使用 `scene delete`，归档策略使用 `policy archive`。
`scene set-default-policy` 依次传入场景标识、新策略 ID、旧策略 ID，原来没有默认策略时最后一项传 `-`。

首次授权前直接名单可以为空。PUT 时可通过 `expectedMaintainers` 按 GET 原顺序传入旧名单，CLI 使用 `--expected-maintainers=alice,bob`。若名单已变更，服务返回 HTTP 409。省略该参数会直接替换名单。
