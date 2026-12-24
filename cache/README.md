# cache

本项目的缓存引擎源码，是仓库的核心自有代码。

## 位置与组装

- 位于仓库根 `cache/`，**不保存上游代码**。
- 发布/CI 时由 `scripts/assemble.sh` 复制到上游模块内 `<upstream>/cache/`，成为 `github.com/cloudflare/cloudflared/cache`。
- 因此 `cache/` 没有独立 `go.mod`，依赖上游模块的 `go.mod`。

## 边界

- 依赖白名单见 `docs/architecture.md` §2.1：标准库、`zerolog`、`prometheus/client_golang`、`gopkg.in/yaml.v3`；未批准的 KV/限速/HTTP 缓存依赖不得自行加入。当前运行时不使用 `prometheus` 指标（指标能力已 `Abandoned`）。
- 不 import `proxy`、`ingress`、`connection`、`orchestration`、`config`。
- 默认关闭；关闭时请求完全走原路径。
- 只缓存显式配置的静态文件/目录；未匹配默认旁路。
- 对上游的接入只通过 `patches/`，不在本目录写接入逻辑。

## 文件布局（当前实现）

- 配置与来源：`config.go`、`env.go`、`env_apply.go`、`config_field.go`、`config_file.go`、`layer.go`、`yaml.go`、`yaml_node.go`、`rules.go`、`size.go`、`setup.go`、`unsupported.go`。
- 请求/响应策略：`key.go`、`host.go`、`matcher.go`、`policy.go`、`cachecontrol.go`、`response_admission.go`、`response_headers.go`、`response_snapshot.go`、`freshness.go`、`acceptencoding.go`、`vary.go`、`variant_runtime.go`、`pipeline.go`。
- 运行时：`engine.go`、`engine_store.go`、`engine_revalidate.go`、`hit.go`、`hit_body.go`、`tee.go`、`flight.go`、`revalidate.go`、`observability.go`、`close_bounded.go`、`log.go`、`log_redact.go`、`sample_*.go`。
- 存储：`store_schema.go`、`store_layout.go`、`store_fs.go`、`store_index.go`、`store_recover.go`、`store_scan.go`、`store_lease.go`、`store_reader.go`、`store_capacity.go`、`store_evict.go`、`store_stream.go`、`store_staged.go`、`store_lifecycle.go`、`store_disk_linux.go`、`store_disk_other.go`。
- 历史设计中的 `stale.go`、`refresh.go`、`probe.go`、`scheduler.go`、`admin.go`、`metrics.go` 不在当前实现中（对应产品功能已 `Abandoned`）。

## 状态

已实现并接入：

- 配置/引擎骨架与默认关闭：`config.go`、`env.go`、`rules.go`、`yaml.go`、`size.go`、`engine.go`、`log.go`；主配置 `cache:`、独立文件、环境变量与 `--cache-config` 文件选择均经 `SetupWithSources` 接线（CFG-006 `Accepted`）。
- 请求准入与规则匹配：`key.go`（D50 固定 scheme 身份，`baseKeyVersion=v2`）、`matcher.go`、`policy.go`；第一条匹配生效，身份头/Range/Upgrade/客户端条件请求等旁路。
- 响应准入、表示与快照：`response_admission.go`、`cachecontrol.go`、`response_headers.go`、`response_snapshot.go`、`vary.go`、`variant_runtime.go`（AE-only 变体身份）、`freshness.go`（RFC 9111 lifetime/Age）、`pipeline.go`。当前只允许无 `Content-Encoding` 的完整响应（PD-02 方案 A）。
- 存储 T4a–T4f：schema/layout、临时文件与原子发布（`none`/`meta`/`full` durability）、启动恢复/索引、写租约/generation fencing、读引用、容量/淘汰/trash、`MinFreeBytes`、磁盘故障分类与崩溃注入测试。
- T5 单请求 MISS 流式写入（`tee.go`、`store_stream.go`、`store_staged.go`）；`Engine.Open`/`Close`/`StoreReady` 生命周期集成（T5b `Accepted`）。
- T6 HIT + MISS singleflight（`hit.go`、`hit_body.go`、`flight.go`）：只服务新鲜对象、HEAD 不读缓存、按完整 `objectIdentity` 合并、HIT 重算 Age；等待者上限为内部常量 `defaultMaxFlightWaiters=256`，超限直接回源且不返回 503，等待上限 `flightWaitCap=30s`。
- T7 条件再验证（`revalidate.go`、`engine_revalidate.go`）：ETag/Last-Modified、内部 304 合并与重新准入、200/203 expected-generation 替换、404/410 立即逻辑注销、5xx/超时保留旧对象不 stale；统一 retired-body ledger。T7 `Accepted`（阶段 7 TDD 红灯证据缺失保留为 P3 过程偏差）。
- F8 损坏缓存检测与安全失效；D55/F1 Best-Effort 降级（Cache 专属配置/规则/Engine/Store 初始化错误禁用 Cache + Warn，Tunnel 继续）。
- D58 诊断可观测性（`Impl / VPS Validation Pending`）：默认开启 `X-Cloudflared-Cache: HIT|MISS|BYPASS`（`status_header` 可独立关闭并清理源站伪造同名头）、关键 INFO/WARN 与 DEBUG 结构化日志；不恢复旧 `X-Cache`。

当前不提供（已 `Abandoned`，显式配置相关能力会按 D55 触发 `config_unsupported` 并禁用整个 Cache）：

- T8 Grace/Keep/stale serving/后台刷新：`grace` 字段仍可解析但不提供 stale 响应；`keep` 仅用于存储保留/淘汰。显式 `stale.serve_on_origin_error=true`、`stale.max_stale`、`stale.allow_500=true` 禁用缓存。
- T9 PROBE/EDF 主动探测：`probe.enabled=true` 禁用缓存。
- T10 Admin/PURGE/BAN/完整 metrics/旧 `X-Cache`：`admin.enabled=true`、`metrics=true`（显式）、`x_cache_header=true` 禁用缓存；当前没有 admin listener 或 Prometheus 指标运行时。
- T14 `Cloudflare-CDN-Cache-Control`：非空 `cloudflare_ttl` 禁用缓存。
- T15/D34–D36 TTL 模式、cache key 白名单、Admin 规则接口；D30 Range/206 v2（Range 请求保持旁路）。
- `memory_index_budget` 仅解析/显式拒绝（当前无索引内存预算运行时）；`allow_cookie_public=true`、`assume_public_media=true`、`anonymous_only=false` 均禁用缓存。

完整状态、验收证据与 0.1.0 阻断见 `docs/feature-status.md`；设计见 `docs/architecture.md`，任务与测试见 `docs/implementation-plan.md`、`docs/testing.md`。

单文件规模门禁覆盖 `cache/`，见 `docs/file-size-gate.md`。
