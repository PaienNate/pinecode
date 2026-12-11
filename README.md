# PineCode

PineCode 是一个基于 **Go + SolidJS** 构建的自托管 Web 编码代理（Web Coding Agent）。它将完整的前端工作台内嵌进单一可执行文件中，开箱即用，帮助你在浏览器中直接管理项目、编排 AI 编码会话与开发工具链。
其设计作为OpenCode的极其简易替代品。

## 核心特性

- **开箱即用的单二进制部署**：前端通过 `//go:embed` 打包进 Go 二进制，默认使用纯 Go SQLite 驱动（无需 CGO），也支持 MySQL / PostgreSQL 与 Docker 部署。
- **多模型供应商与 ACP 协议**：内置 OpenAI、Anthropic、OpenAI Responses 等模型接入、供应商仿真客户端预设与账户余额/配额查询，并支持通过 ACP（Agent Client Protocol）对接外部代理。
- **现代化 Web 编码工作台**：基于 SolidJS 的流式会话界面，支持代码差异审阅、工作区文件与个人文件管理、Canvas 预览、Git Worktree、全局搜索与跨会话跳转高亮。
- **完整代理工具生态**：内置文件编辑（含 hashline 锚定编辑）、Shell、Web 搜索、MCP 服务器管理、LSP 代码智能、Skill、Plan / Prewalk / Goal 执行模式及细粒度权限控制。
- **多端协作与账号体系**：内置工作台用户登录与管理员体系，支持飞书、钉钉、QQ 机器人等 IM 渠道网关接入（支持构建标签按需裁剪），并提供 OpenCode / Coddy Agent 历史会话迁移工具。

## 快速开始

### 环境要求

- **Go** `1.25+`
- **Node.js** `>= 24.14.0`
- **pnpm** `10+`

### 源码构建并运行

```bash
# 1. 安装前端依赖
pnpm -C ui install --frozen-lockfile

# 2. 构建前端、嵌入资源并编译单二进制（产物位于 bin/pinecode）
make build

# 3. 启动服务（默认监听 :4007，首次运行会自动创建 ./data/config.yaml 与 ./data/auth.db）
./bin/pinecode
```

启动后在浏览器访问 `http://127.0.0.1:4007` 即可使用。

### 本地开发模式

前后端分离运行，修改前端可即时 HMR 热更新：

```bash
# 终端 1：启动后端（默认监听 :4007）
go run . --no-auth

# 终端 2：启动前端开发服务器（默认监听 127.0.0.1:3000，/api 自动代理至 :4007）
pnpm -C ui dev
```

### Docker 部署

```bash
docker build -t pinecode .
docker run -d \
  --name pinecode \
  -p 4007:4007 \
  -v pinecode-data:/work/data \
  -e PINECODE_NO_AUTH=false \
  pinecode
```

## 常用命令与参数

| 命令 / 参数 | 说明 |
| --- | --- |
| `./bin/pinecode --no-auth` | 仅在回环地址禁用工作台登录（适合本地调试） |
| `./bin/pinecode user create-admin <用户名>` | 交互式创建管理员账号 |
| `./bin/pinecode --install` / `--uninstall` | 安装或卸载为系统服务 |
| `./bin/pinecode import-opencode [--db <路径>] [--dry-run]` | 从 OpenCode SQLite 数据库导入历史会话 |
| `./bin/pinecode import-coddy [--dir <路径>] [--dry-run]` | 从 Coddy Agent 会话目录导入历史会话 |
| `./bin/pinecode --pprof 127.0.0.1:6060` | 启用仅本机回环的 pprof 诊断端口 |

## 技术栈与结构概览

- **后端**：Go 1.25、Gin + Huma v2（OpenAPI 契约权威）、GORM + SQLite（`ncruces/go-sqlite3`）
- **前端**：SolidJS、TypeScript、Vite、Tailwind CSS、pnpm Workspace、`@hey-api/openapi-ts`
- **目录结构**：
  - `api/`：HTTP 路由、Huma API 契约（`api/contract/`）与实现（`api/contractimpl/`）
  - `internal/`：Agent 循环、LLM/ACP 适配、MCP、LSP、工具集、权限、搜索、IM 网关等核心模块
  - `model/` & `service/`：数据模型与领域服务
  - `ui/`：SolidJS 前端工作区与 `go:embed` 静态资源入口

更详细的构建目标、契约生成链路、目录约定与代码规范请参阅 [`AGENTS.md`](AGENTS.md)。

## 开源致谢

PineCode 的部分架构思路、组件与数据参考了 OpenCode、Coddy Agent、oh-my-pi、dsh-balance-inquiry、models.dev 等优秀开源项目，完整声明与许可证文本见 [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) 与 [`licenses/`](licenses/)。
