# 本地 / 局域网运行

系统由两个独立进程组成，前端是纯客户端，后端提供 `/api/*` 契约接口。

```
Web UI (Vite)  :3000  ──HTTP──▶  Go 服务 (fiber + huma)  :4007
```

## 启动

两个服务都是常驻进程，用 `setsid nohup` 脱离当前 shell 启动；否则会被启动它的工具
回收（Coddy 的后台任务池硬上限 1 小时）。

后端（默认 `:4007`，配置在 `data/config.yaml` 的 `serveAt`）：

```bash
make build            # 前端 dist → 内嵌 → bin/pinecode；只改 Go 用 make backend
cd /tmp/pinecode-run && setsid nohup /home/pinenut/GolandProjects/pinecode/bin/pinecode >> server.log 2>&1 < /dev/null &
```

二进制内嵌前端（`//go:embed all:dist all:pages`），所以生产部署只需要 `bin/pinecode` 一个文件；
`make ui` / `make embed` 可以分开跑，`UI_DIST` 与 `UI_EMBED_DIR` 都能改道。

`./data/` 会生成在**当前工作目录**下（`config.yaml`、`auth.db`），所以用独立目录启动可以避免污染仓库。

前端：

```bash
cd ui && pnpm install        # 首次
cd ui/packages/app && pnpm dev
```

### 关键：后端地址必须是局域网 IP

`VITE_OPENCODE_SERVER_HOST` / `VITE_OPENCODE_SERVER_PORT` 会被**编译进前端 bundle**。如果写成 `localhost`，别的机器打开页面后会去请求**它自己**的 4007 端口，界面会白屏或一直报连接失败。

用本机的局域网地址启动，本机和局域网访问都正确：

```bash
cd ui/packages/app && \
  VITE_OPENCODE_SERVER_HOST=172.21.4.31 \
  VITE_OPENCODE_SERVER_PORT=4007 \
  setsid nohup pnpm dev > /tmp/vite-dev.log 2>&1 < /dev/null &
```

### 停止

```bash
pkill -f './pinecode'      # 后端
pkill -f 'vite'            # 前端
```

## 访问

| 用途 | 地址 |
|---|---|
| Web UI | http://172.21.4.31:3000 |
| API 直连 | http://172.21.4.31:4007/api/info |

两个端口都监听在 `0.0.0.0`，局域网可直接访问。CORS 默认 `corsAllowOrigins: "*"`，跨源调用不需要额外配置。

## 契约代码生成

改了 `ui/openapi.json` 或 Go 里的契约实现后，一条命令重生成全链路：

```bash
cd ui && pnpm generate
```

依次执行：

1. `generate:contract` — `go run . --dump-openapi`：Go 服务实际注册的操作 → `ui/openapi.huma.json`
2. `generate:api` — heyapi：`ui/openapi.huma.json` → `packages/client/src/heyapi/`
3. `generate:adapter` — `go run . --gen-adapter`：从 operationId 派生命名 + 文档参数 → `packages/client/src/heyapi-adapter/routes.gen.ts`

Go 侧的契约类型（`api/contract/`）是权威，不再由代码生成：改它就是改契约。只有 `routes.gen.ts` 和 heyapi 的输出标了 `DO NOT EDIT`，手写代码在 `api/contract/contract.go`、`api/contractimpl/`、`heyapi-adapter/{call,index}.ts`。

## 注意

- `node` / `pnpm` 装在 nvm 下，只有登录 shell 才有。脚本里调用请用 `zsh -lic '...'`，非交互 bash 拿到的是系统自带的旧 node。
- `go` 在 `/usr/local/go/bin`，非交互 shell 需要显式加进 `PATH`。
