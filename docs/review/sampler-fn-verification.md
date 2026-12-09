# 采样器功能验证小结（非正式证据）

> **性质：功能验证记录。** 本文只证明采样器在测试 Tunnel 上的部署与观测链路可用。
> **不是** E-002/E-003 正式证据，**不关闭 Gate 0**，**不改变 PD-01 状态**，不授权进入 T2b。

## 1. 基本信息

| 项 | 值 |
| --- | --- |
| 验证日期 | 2026-12-09 |
| 环境 | 部署主机 `www@gotosocial:~/app`，Docker Compose `2.26.1-4` |
| 测试隧道 | `测试隧道(gts-test)`，Public Hostname `test.8w.ee` → `http://gotosocial:8080` |
| 测试服务 | `tunnel-test`（容器名 `cloudflared_tunnel_test`，compose 项目 `gts-test`） |
| 结果 | **PASS（仅功能验证）** |

## 2. 镜像与源码身份（实测）

| 项 | 值 |
| --- | --- |
| 镜像 | `ghcr.io/aaro-n/cloudflared-cache:test` |
| 镜像 digest | `sha256:009af610013731795867add3f0019aa23c7d073e5519f5e4af8aad7c43f51e54` |
| 容器内版本 | `cloudflared version 2026.12.0 (built 2026-12-09-12:49 UTC cf.735442ba3f83 cache.test.e40f43441b19)` |
| CF 上游版本 / commit | `2026.12.0` / `735442ba3f83806cb7e9c350d94b1b3904de1638` |
| 本项目 commit | `e40f43441b1908991ee75fdc4d95d429987072a8` |
| Go 版本 | `go1.27.4`（来自同 digest 镜像的容器启动日志 `GOVersion: go1.27.4`，与 `upstream.lock` 一致） |

> 说明：`test-image` 工作流动态解析最新 stable，`:test` 标签可变；本节以实测 digest 为准，不用标签代替 digest。

## 3. 采样配置

| 环境变量 | 值 |
| --- | --- |
| `TUNNEL_CACHE_RULES_FILE` | `/etc/cloudflared/cache-rules.json` |
| `TUNNEL_CACHE_SAMPLE` | `both` |
| `TUNNEL_CACHE_SAMPLE_OUT` | `/var/lib/cloudflared/pd01-sample.json` |
| `TUNNEL_CACHE_SAMPLE_INTERVAL` | `1m`（仅功能验证；正式窗口应为 `5m`） |
| `TUNNEL_CACHE_ENABLED` | 未设置（Engine 存在，`Enabled=false`，采样器才能挂载） |

规则文件内容：`/assets/` 与 `/fileserver/` 两条 `path_prefix`。

## 4. 关键 PASS 数据

最终成功运行的快照 `run_id`：`ba0ef5c8e5f51cfc88f6aa026e0779d6`

| 相位 | snapshot_seq | requests.total | e003.paths["/assets"] |
| --- | --- | --- | --- |
| 相位一（基线） | 1 | 3 | 2 |
| 相位二（追加 3 个 `/assets`） | 2 | 6 | 5 |

快照元数据：`mode=both`、`engine_enabled=false`、`interval_seconds=60`、`gaps.missing_intervals=0`、`salt_ok=true`。

计数：`total=6`、`presence_sum=6`（E-002 一致）、`responses_200=6`、`paths={"/assets":5,"other":1}`。

判定全部满足：`mode=both`、`engine_enabled=false`、`interval_seconds=60`、`salt_ok=true`、`gaps=0`、`presence_sum==total`、`responses_200>=1`、`snapshot_seq` 递增、`total` 增量 `3==K`、`paths["/assets"]` 增量 `3==K`。

## 5. 测试过程中的发现（对正式采样有影响）

首次运行失败，`other_status={"304":5}`、`responses_200=1`、`paths={"other":1}`。

- 原因：测试资源 `/assets/dist/_colors.css` 被 **Cloudflare 边缘缓存**；客户端拿到 edge 的 `200`，但到达源站（采样器所观察的位置）的是条件请求的 **`304`**。
- 影响：E-003 只统计**源站 200**，因此 `/assets` 全部被排除。
- 处理：对测试请求追加 cache-busting query（`?cb=...`）强制回源 200；`pathClass` 使用 `URL.Path`（不含 query），仍归 `/assets`。修正后 PASS。
- **对正式采样的含义**：真实流量中若目标路径被 CF 边缘缓存，采样器看到的是源站 `304` 而非 `200`。分析 E-003 时必须把 `other_status["304"]` 与 `paths` 一并解读，不能只看 `responses_200`。

## 6. `/tmp/tunnel-fn.log` 权限问题及影响

- 现象：脚本 `docker compose logs > /tmp/tunnel-fn.log` 报 `权限不够`（遗留文件属主冲突），被 `|| true` 吞掉。
- 影响判断：**不影响本轮结论**。步骤 [4] 的 "engine 是否 disabled" 由本次**新 `run_id`** 快照的 `engine_enabled=false` 独立确认，不依赖该日志文件。
- 复跑建议：先 `sudo rm -f /tmp/tunnel-fn.log`。

## 7. 声明与状态

- 本记录为**功能验证**，**不是** E-002/E-003 正式证据。
- Gateway/状态不变：E-002 / E-003 = `planned`；PD-01 = `proposed / needed / n/a`；Gate 0 未关闭；T2b = `not-started`。
- 未触碰生产 connector；未启动正式 24h 窗口。
- 安全：测试期间使用临时 Tunnel Token，**验证结束后必须轮换该 token** 并清理脚本/终端中的明文副本。

## 8. 后续顺序（建议）

1. 清理测试 Tunnel 与 Token 轮换。
2. 归档本小结（本文）。
3. 决定生产取证方案 A/B/C。
4. 方案确定后，以 `5m` 和全新 `run_id` 启动正式采样；正式首批快照另按 §7.4 审查。
