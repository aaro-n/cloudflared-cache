# patches

接入 cloudflared 上游的最小补丁。

本仓库不保存上游代码。`scripts/assemble.sh` 会按显式 tag + `EXPECTED_UPSTREAM_COMMIT`（由 `detect-upstream.sh` 固定）拉取上游到 `.build/<tag>/`，复制仓库根 `cache/`，然后按顺序应用本目录补丁；`upstream.lock` 仅作维护基线。

## 文件

| 补丁 | 目标上游文件 | 允许的修改 | v1 状态 |
| :-- | :-- | :-- | :-- |
| `0001-proxy.patch` | `proxy/proxy.go` | 缓存字段 + 一个 RoundTrip 调用点 | 已应用 |
| `0002-config.patch` | `config/configuration.go` | 增加 `Cache yaml.Node` 字段（捕获主配置 `cache:` 子树） | 已应用 |
| `0003-orchestration-config.patch` | `orchestration/config.go` | 增加 `Cache *cache.Engine` 字段 | 已应用 |
| `0004-orchestrator.patch` | `orchestration/orchestrator.go` | engine 传递、`SetCache`、关闭时 `Engine.Close` 有界排空、`WaitForShutdown` | 已应用 |
| `0005-tunnel-config.patch` | `cmd/cloudflared/tunnel/configuration.go` | 加载配置、日志脱敏、创建 engine、`SetupWithSources`/`Engine.Open`；Cache 专属配置错误按 D55/D56 禁用 Cache + Warn，Cloudflared 自身配置错误仍 fail-fast；存储类初始化错误按 LIFE-002 降级 | 已应用 |
| `0006-tunnel-cmd.patch` | `cmd/cloudflared/tunnel/cmd.go`、`cmd/cloudflared/tunnel/subcommands.go` | 将 `--cache-config` 注册到 `tunnel` 父命令与 `run` 子命令（`tunnel --cache-config <file> run ...` 与 `tunnel run --cache-config <file> ...` 均可用）；用一个 goroutine 将 `orchestrator.WaitForShutdown()` 加入进程 `wg`，保证关闭排空在退出前完成 | 已应用 |

仓库当前有 6 个补丁文件（0001–0006，按 `patches/series` 顺序应用）；维护基线（`upstream.lock`，D51）为 `2026.12.0`，CI/发布按 D59/D61 固定最新已正式发布 stable（`2026.12.2`），当前补丁对 `2026.12.2` 完成组装、构建、测试和补丁边界验证，并保持对 `2026.12.0` 的直接应用兼容。

## 约束

- 补丁只做“字段 + 调用点”，缓存逻辑一律在 `cache/`。
- 不得触碰 `connection/**`、`ingress/**`、`cfio/**`、`stream/**`、`websocket/**` 或 Tunnel/QUIC/TLS 核心。
- 补丁应用失败即停止；更新补丁后必须重新跑组装、构建、测试、白名单检查。
- Cache 专属配置/规则/Engine/Store 初始化错误按 D55/D56 处理：禁用 Cache + WARN，Tunnel 继续；Cloudflared 自身配置错误仍按原契约 fail-fast。`Engine.Open` 在启动时初始化并 Recover；存储类失败仅禁用缓存，Engine 保持 passthrough（LIFE-002）。
- 存储的补丁文件（`patches/*.patch`）在 `.gitattributes` 中排除 whitespace 检查：统一 diff 的上下文行天然是 `space + tab`，不是源码缩进。

## 生成/更新

```sh
EXPECTED_UPSTREAM_COMMIT=735442ba3f83806cb7e9c350d94b1b3904de1638 ./scripts/assemble.sh 2026.12.0
# 在 .build/2026.12.0/ 中编辑目标文件
./scripts/make-patches.sh 2026.12.0
./scripts/check-patch-boundary.sh 2026.12.0
```

`make-patches.sh` 对 `0006-tunnel-cmd` 使用 `-U2`（两行尾随上下文），以保持对维护基线 `2026.12.0` 与当前 stable `2026.12.2` 的直接应用兼容；不要用 3 行上下文重新生成后覆盖该补丁。

详见 `docs/upstream-maintenance.md`。
