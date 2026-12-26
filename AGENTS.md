# AGENTS.md — cloudflared-cache

本文件约束在本仓库工作的 AI 代理。完整方法见 `docs/ai-development.md`。

## 必读顺序

1. `docs/ai-development.md`：工作方法与完成定义。
2. `docs/requirements.md`：需求编号与验收条件。
3. `docs/decisions.md`：Accepted 决策不得绕过；Proposed 需用户确认。
4. `docs/architecture.md` + `docs/upstream-maintenance.md`：接入点与补丁边界。
5. `docs/config-reference.md`、`docs/security.md`、`docs/testing.md`：配置、安全、测试基线。

## 工作方式

- **文档/验收先行**：先写清目标、边界、配置与验收，再写代码。
- **TDD**：先写失败测试，再实现；核心包覆盖率 > 70%。
- **详细日志**：默认输出可排错的结构化日志；禁止 Body、Cookie、Authorization、Signature、完整 query、token、源站内部路径。
- **小步迭代**：一次一个可验证增量；大任务先拆 plan。
- **独立 review**：实现完成后做只读 review，处理 High 项。
- **不越界**：不删测试、不降安全规则、不改白名单外的上游文件。
- **验证后再声称完成**：没跑过的检查不能说通过。

## 常用命令

当前验证基线（D59/D61）：cloudflared `2026.12.2` / commit `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df` / Go `1.27.5`（见 `docs/verification.md`、`docs/decisions.md` D59）。`upstream.lock`（2026.12.0 / `735442ba`）仅为人工维护参考，不决定运行时构建版本。本机默认 Go 1.24.4，命令使用 `GOTOOLCHAIN=go1.27.5`。

组装上游 + cache + 补丁：

```sh
GOTOOLCHAIN=go1.27.5 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct EXPECTED_UPSTREAM_COMMIT=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df ./scripts/assemble.sh 2026.12.2
```

构建与测试（在 `.build/2026.12.2/` 内）：

```sh
GOTOOLCHAIN=go1.27.5 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go build ./...
GOTOOLCHAIN=go1.27.5 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test ./cache/...
GOTOOLCHAIN=go1.27.5 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race ./cache/...
GOTOOLCHAIN=go1.27.5 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
```

门禁与补丁：

```sh
go run ./scripts/filesize/main.go
./scripts/check-patch-boundary.sh 2026.12.2
./scripts/make-patches.sh 2026.12.2
```

已知环境问题：`ingress` 的 `TestConcurrentRequestsToSameDst` 在本机因 ICMPv6 不可用而失败；**未修改的上游同样失败**。验证时用 `-skip TestConcurrentRequestsToSameDst` 排除，不要为此改上游代码。

## 仓库边界

- 仓库**不保存上游代码**；`cache/` 是自有包，组装时复制进模块，路径变为 `github.com/cloudflare/cloudflared/cache`。
- 上游只通过 `patches/` 修改；`cache/` 不得 import `proxy`、`ingress`、`connection`、`orchestration`、`config`。
- 发布形态：GitHub Releases + 可选容器镜像（官方镜像固定 digest + COPY 二进制），见 D41。
- Cache 专属配置/规则/Engine/Store 初始化错误按 D55 禁用 Cache + WARN，Tunnel 继续（解析器仍严格报错）；Cloudflared 自身配置错误仍 fail-fast；存储类故障按 LIFE-002 降级为 passthrough。

## 完成定义

见 `docs/ai-development.md` 第 12 节。至少包括：文档更新、测试通过、覆盖率达标、race/vet、门禁、补丁边界、日志无敏感字段。
