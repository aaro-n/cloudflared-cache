# cache

本项目的缓存引擎源码，是仓库的核心自有代码。

## 位置与组装

- 位于仓库根 `cache/`，**不保存上游代码**。
- 发布/CI 时由 `scripts/assemble.sh` 复制到上游模块内 `<upstream>/cache/`，成为 `github.com/cloudflare/cloudflared/cache`。
- 因此 `cache/` 没有独立 `go.mod`，依赖上游模块的 `go.mod`。

## 边界

- 依赖白名单见 `docs/architecture.md` §2.1：标准库、`zerolog`、`prometheus/client_golang`、`gopkg.in/yaml.v3`；未批准的 KV/限速/HTTP 缓存依赖不得自行加入。
- 不 import `proxy`、`ingress`、`connection`、`orchestration`、`config`。
- 默认关闭；关闭时请求完全走原路径。
- 只缓存显式配置的静态文件/目录；未匹配默认旁路。
- 对上游的接入只通过 `patches/`，不在本目录写接入逻辑。

## 状态

已实现：

- 配置/引擎骨架：`config.go`、`env.go`、`rules.go`、`yaml.go`、`size.go`、`engine.go`、`log.go`；默认关闭。
- T2 请求阶段：`key.go`（Base Key 规范化）、`matcher.go`（第一条匹配、host/path/extension/method/request_headers）、`policy.go`（安全准入 reason）。enabled 时 `Engine.RoundTrip` 计算并记录决定，但仍透传 origin；没有 lookup/store/HIT。
- T2b 运行时身份：`variant_runtime.go` 使用 T2 eligible 请求、P3 规范化 AE 与响应 `Vary` 计算 `variantDecision`；复用 `vary.go` 的预算/Hash；不新增生产日志，结果暂不消费，Engine 仍透传。
- T3a 响应准入：`response_admission.go` 对 eligible 请求的响应做 `admissible`/`notAdmissible`/`undecidable` 三态判定（状态码、Set-Cookie、Cache-Control、Vary、Content-Encoding、Content-Length、Content-Type、Trailer、HEAD）；`cachecontrol.go` 新增严格策略解析 `parseCacheControlPolicy`。纯函数，不接 Engine、不读写缓存、不开放 HIT；`resp.Trailer == nil` 的 HTTP/2 候选带 `trailerPending`，T5 须在 EOF 复查。
- T3b Freshness/Age：`freshness.go` 以显式时间输入计算 RFC 9111 lifetime/current age；优先级 `s-maxage > max-age > Expires-Date > RuleTTL`，禁用启发式；Age 列表取首、非法/负数忽略、溢出饱和 `2^31`；输出 `revalidate`/`staleAllowed`/`immutable` 与 `ageSeconds`。要求 `admission.candidate()`，不接 Engine、不发/改 Header。
- T3c 响应头过滤与快照：`response_headers.go` 删除固定/动态 hop-by-hop 与代理专属头，保留未知端到端字段；`response_snapshot.go` 校验 `resp.TransferEncoding`/协议/CL、区分 Trailer 声明/条目/pending，并在过滤前拒绝 Set-Cookie/CE/Uncompressed。快照深拷贝 Header、删除 Age/CL、原样携带 freshness；不接 Engine、不读 Body、不开放 HIT。
- T3d Engine 响应管线：`pipeline.go` 串联 T2b→T3a→T3b→T3c（仅 eligible），`engine.go` 注入时钟采样（生产 `time.Now`）并丢弃候选结果；origin error/nil resp/resp+err/panic 均原样透传，不读 Body、不落盘、无 HIT、无新日志。
- D43 配置层机制（`layer.go`，已 Accepted）：`Optional[T]`、`ConfigLayer`、反射合并（rules 整体替换）、严格 YAML 层解析（小写键/null/重复键/别名拒绝，限定 `cache:` 子树）与 ConfigLayer↔Config 反射同步测试。尚未接线：env/CLI/主配置来源改走层合并；`TUNNEL_CACHE_RULES` JSON 的重复键/大小写严格化。
- T4a 存储身份/schema/布局：`store_schema.go`（`diskSchemaVersion=v1`、`metadataFormatVersion=v1`、`objectIdentity`、`storedMetadata` allowlist、`storageEligibilityFor`）、`store_layout.go`（每 Variant 独立 meta/body 路径、hash 分片、tmp/trash）；`variantHashVersion=v2`，生产 `Vary` 解析收敛为 AE-only（`parseVaryNamesAEOnly`）。不写盘、不恢复、无 HIT/MISS。
- T4b 原子发布：`store_fs.go` 提供可注错的 `storeFS` seam 与 `publishObject`：Body 临时文件 → 可选 fsync → Body rename → Metadata 临时文件 → 可选 fsync → Metadata rename；`none` 仅保证同文件系统 rename 可见性，`sync` 额外对文件与父目录 fsync；运行期错误回滚本次创建的文件，进程崩溃遗留的孤儿 Body 留给 T4c 恢复处理；`copyBody` 流式 SHA-256 并受 `maxObjectSize` 限制。不注册索引、不开放 HIT/MISS。
- T4c 启动恢复/索引：`store_index.go`（单 map 索引、`serviceable`）、`store_recover.go`（`store`、`recover`、Ready/失败状态）、`store_scan.go`（目录扫描、metadata/Body 配对、长度与 SHA-256、孤儿/临时/旧 generation 清理、写探针、深度限制、符号链接拒绝、0700 目录）。恢复完成前不 Ready；扫描或清理失败会清空索引并保持未 Ready，调用方据此禁用缓存；不接 Engine、无 HIT/MISS。
- T4d 租约/generation：`store_lease.go` 写租约与 `commitObject` 前后 fence 校验、`invalidate`/`evict`、单调 generation；`store_reader.go` 按 generation 的读引用、`objectReader`、Double Close 安全；恢复串行化并在活跃租约时拒绝重扫。旧提交只能回滚，不能覆盖新对象；引用归零后才删除 Body。T4d 直接删除 Body，trash/淘汰策略与重试归 T4e；不接 Engine、无 HIT/MISS。
- T4e 容量/淘汰/trash：`store_capacity.go`（`storeLimits`、usage/reserved、MinFreeBytes、writable、maintain）、`store_evict.go`（Keep 到期优先、LRU、trash rename/删除/重试、body 删除重试）、`store_disk_*.go`（Statfs 与 ENOSPC/EDQUOT/EMFILE 分类）。`MinFreeBytes` 默认 0，正数启用主动阈值；ENOSPC 按空间/阈值恢复，EDQUOT 必须临时写探测且清理成功；EMFILE 只失败当前操作。不接 Engine、无 HIT/MISS。
- 上游接入：代码树中有 4 个补丁文件；只有在 `.build/` 组装并验证后才能称为“已应用”。

未实现：T4f 崩溃注入/综合验证、MISS 写入、HIT/singleflight、再验证、stale、探测、Admin、指标。

设计见 `docs/architecture.md`，任务见 `docs/implementation-plan.md`。

单文件规模门禁覆盖 `cache/`，见 `docs/file-size-gate.md`。
