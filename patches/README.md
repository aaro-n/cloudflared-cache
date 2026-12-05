# patches

接入 cloudflared 上游的最小补丁。

本仓库不保存上游代码。`scripts/assemble.sh` 会按 `upstream.lock` 的 tag + commit 拉取上游到 `.build/<tag>/`，复制仓库根 `cache/`，然后按顺序应用本目录补丁。

## 文件

| 补丁 | 目标上游文件 | 允许的修改 | v1 状态 |
| :-- | :-- | :-- | :-- |
| `0001-proxy.patch` | `proxy/proxy.go` | 缓存字段 + 一个 RoundTrip 调用点 | 已应用 |
| `0002-config.patch` | `config/configuration.go` | 增加 `Cache *cache.Config` 字段 | 预留（CLI/主配置接线时启用） |
| `0003-orchestration-config.patch` | `orchestration/config.go` | 增加 `Cache *cache.Engine` 字段 | 已应用 |
| `0004-orchestrator.patch` | `orchestration/orchestrator.go` | engine 传递 + `SetCache` | 已应用 |
| `0005-tunnel-config.patch` | `cmd/cloudflared/tunnel/configuration.go` | 加载配置、创建 engine；非法配置启动失败，存储类初始化错误按 LIFE-002 降级 | 本轮已组装并验证 |

仓库当前有 4 个补丁文件（0001、0003、0004、0005）；本轮已对锁定的 `2026.3.0` 完成组装和补丁边界验证。`0002-config.patch` 在接入 CLI `--cache-config` 或主配置 `cache:` 段时再生成。

## 约束

- 补丁只做“字段 + 调用点”，缓存逻辑一律在 `cache/`。
- 不得触碰 `connection/**`、`ingress/**`、`cfio/**`、`stream/**`、`websocket/**` 或 Tunnel/QUIC/TLS 核心。
- 补丁应用失败即停止；更新补丁后必须重新跑组装、构建、测试、白名单检查。
- 非法缓存配置应启动失败（CFG-005）；只有存储类故障才降级（LIFE-002，随存储实现落地）。当前 `Engine.New` 尚未初始化存储，因此这一降级路径还没有实际实现。

## 生成/更新

```sh
./scripts/assemble.sh 2026.3.0
# 在 .build/2026.3.0/ 中编辑目标文件
./scripts/make-patches.sh 2026.3.0
./scripts/check-patch-boundary.sh 2026.3.0
```

详见 `docs/upstream-maintenance.md`。
