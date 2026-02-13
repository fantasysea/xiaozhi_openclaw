# Repository Guidelines

## Project Structure & Module Organization
- `cmd/server`: WebSocket 服务器的应用入口（`main.go`）。
- `internal/`: 核心服务逻辑（server、middleware、admin system、protocol、config）。
- `pkg/`: 共享工具（logging、errors）。
- `web/admin`: 管理后台 UI 资源（HTML/CSS/JS），通过 `web/admin/embed.go` 内嵌。
- `deploy/`: Docker Compose、Kubernetes 清单和 Nginx 配置示例。
- `data/`: 本地 SQLite 数据（例如 `data/admin.db`）。
- `docs/`: 管理系统规格与设计说明。

## Build, Test, and Development Commands
- `make build`: 从 `cmd/server` 编译 `xiaozhi-server` 二进制。
- `make run`: 通过 `go run` 直接启动服务。
- `make test`: 运行全部 Go 测试（`go test -v ./...`）。
- `make coverage`: 生成 `coverage.out` 与 `coverage.html`。
- `make lint`: 执行 `golangci-lint` 代码检查。
- `make up` / `make down`: 启动/停止 Docker Compose。
- `make docker-build` / `make docker-run`: 构建并运行容器（需要 `.env` 配置）。

## Coding Style & Naming Conventions
- Go 代码遵循 `gofmt`（使用 tab 缩进）。可运行 `make fmt` 或 `go fmt ./...`。
- 包名简短小写；导出标识符使用 `CamelCase`。
- 新文件放在 `internal/`，除非是共享工具（`pkg/`）或入口（`cmd/`）。

## Testing Guidelines
- 测试使用 Go 标准 `testing` 包；文件名以 `_test.go` 结尾。
- 多分支行为优先采用表驱动测试。
- 本地运行 `make test`；关键逻辑修改后建议执行 `make coverage`。

## Commit & Pull Request Guidelines
- 近期提交使用简短的中文描述且无前缀（例如“优化断开处理”）。
- 每个提交只包含一个逻辑变更，使用现在时描述。
- PR 需说明：改了什么、为什么改、如何测试、是否有配置/环境变量变更。

## Configuration & Security Notes
- 运行时配置通过环境变量加载（见 `internal/config/config.go`，例如 `COZE_API_TOKEN`、`ADMIN_JWT_SECRET`）。
- 不要提交密钥或 `data/admin.db`；本地 Docker 运行请使用 `.env`。

## Non-obvious behaviors
- Dynamic prompt injection happens at `listen.start`; `chat.update` must include `custom_prompt/device_id/session_id` in `data.parameters` (top-level), not just under `chat_config`, or Coze workflows may fail with missing params.
- Prompt fetcher is disabled unless `PROMPT_BASE_URL` (or fallback `CHAT_REPORT_BASE_URL`) is exported; `PROMPT_PATH` and `PROMPT_API_TOKEN` control the direct prompt endpoint.
