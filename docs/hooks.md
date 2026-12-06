# 操作员钩子（Hooks）

钩子让你用自己的脚本接管回合里的若干时机，不必改这个仓库的 Go 代码。

典型用法：审计团队跑了哪些 shell 命令、拦截对某条路径的写入、编辑后自动格式化、
把分支名注进第一次提示、有未提交改动时不让回合结束。

## 配置

写在 `agent.hooks` 下（一份配置一串钩子）：

```yaml
agent:
  hooks:
    - event: PreToolUse          # 必填，见下方事件表
      matcher: "shell"           # 可选，缺省匹配全部
      command: "/usr/local/bin/guard-shell"   # 必填，不经过 shell，无需转义
      args: ["--strict"]         # 可选
      timeout_seconds: 5         # 可选，默认 10
      env:                       # 可选，只能追加，基础环境始终继承
        PINECODE_HOOK_ID: "guard"
```

配置在**加载时**校验：事件名拼错、matcher 写坏、`command` 为空都会当场报错。
一个永远不触发的钩子和一个跑了却放行的钩子无法区分，对审计场景等于没有，
所以宁可加载失败也不静默缺席。

## 事件

| 事件 | 时机 | 可阻断 |
|---|---|---|
| `SessionStart` | 会话第一回合开始前 | 否（观测型） |
| `UserPromptSubmit` | 提示入队之前 | 是（返回 403，提示从不入队） |
| `PreToolUse` | 工具调用之前 | 是 |
| `PostToolUse` | 工具产生结果之后 | 否（只能附加上下文） |
| `PreCompact` | 会话被压缩之前 | 是（拒绝则不折叠、不写条目） |
| `Stop` | 回合即将结束时 | 是（强制再跑一回合，**每回合最多一次**） |
| `SessionEnd` | 会话删除之后 | 否（观测型） |

`PreToolUse` 的拒绝**排在读者授权之前**：部署写在配置文件里的规则不能被点掉。
`Stop` 有次数上限，否则条件永不满足的钩子会把会话一直拖住。

## 协议

与 Claude Code、pigo 一致，已有脚本通常可直接复用。

**stdin**：一个 JSON 对象，字段只包含可观测状态，**绝不包含凭证**。

```json
{
  "event": "PreToolUse",
  "session_id": "ses_...",
  "project_dir": "/work/repo",
  "tool_name": "shell",
  "tool_input": {"command": "go test ./..."}
}
```

**退出码**：

| 码 | 含义 |
|---|---|
| `0` | 放行 |
| `2` | 阻断，stderr 作为原因交给模型 |
| 其他非 0 | 执行失败：记录一行日志后**放行** |

跑不起来的钩子放行是刻意的：让审计脚本崩掉就停掉工作，第一次坏掉就等于第一次停工，
操作员的第一反应会是整个关掉钩子。反过来「静默放行本该拦下的东西」才是不允许的，
所以退出码 2 优先于其他一切判断。

**stdout**（仅退出码 0 时读取，可选）：

```json
{
  "decision": "block",              // "block" 等同于退出码 2
  "reason": "为什么阻断，会交给模型",
  "additionalContext": "附加上下文",
  "continue": false                 // 写成 false 也等于阻断
}
```

`additionalContext` 的去向按事件不同：`PostToolUse` 追加在工具结果之后，
`PreToolUse`/`PreCompact`/`Stop` 只用于阻断与原因，
`UserPromptSubmit` 不使用它（此刻还没有请求可附着，改写读者输入不是这件事的职责）。

## 安全边界

- 钩子以 agent 自身权限运行，**配置钩子等同于配置 agent**。
- 子进程环境会剔除形似凭证的变量：名称含 `API_KEY`、`TOKEN`、`SECRET`、
  `PASSWORD`、`CREDENTIAL`、`PRIVATE_KEY` 等一律移除。需要时用 `env` 显式补回。
  这样「钩子把自己的环境打印出来写日志」这个很普通的排障动作不会泄露密钥。
- payload 是纯观测数据，不含任何从钥匙串读出的密钥。

## 实现位置

- `internal/hooks/` — 协议、matcher、执行器、调度（纯标准库，可单测）
- `api/contractimpl/hooks.go` — 回合级装配与事件载荷
- 各事件的派发点见 `api/contractimpl/{prompt,admission,compaction,session}.go`
