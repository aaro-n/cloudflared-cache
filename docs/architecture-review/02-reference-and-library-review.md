# 02 参考实现、标准库与最小实现审查

> 参考源码为本地浅克隆（仅最新版）。未本地检出 ATS、Squid、Envoy、HAProxy，因此不据此下需要源码证据的结论。
> 目的：判断项目是否重复造轮子、是否应采用成熟库、是否存在超过 v1 需求的复杂度。

## 1. 参考实现对照

| 主题 | Nginx | Varnish | Caddy | Souin | 对本项目的结论 |
| --- | --- | --- | --- | --- | --- |
| 缓存键 | `proxy_cache_key`，默认含 scheme/host/URI | 默认 `vcl_hash` 只哈希 URL + Host | 无核心缓存（插件实现） | base key + Vary 分隔符 | 项目 key 与 nginx/CloudFront 方向一致；不要照搬 Vary 处理 |
| `Vary` | 主键 + 二次变体键；只规范化 3 个头 | 独立 Vary 匹配；gzip 开启时忽略 AE | `encode` 负责补 `Vary: Accept-Encoding` | `GetVariedCacheKey` + 存储扫描 | 项目必须补变体查找算法和按头规范化 |
| `Accept-Encoding` | gzip 模块负责 `Vary` | gzip 支持时“不按 AE 变体”，由 Varnish gunzip | `encode` 只处理编码 | 作为普通 Vary 头 | 项目存储 wire 表示，不能照搬 Varnish 的“gunzip 后共享” |
| 请求合并 | `proxy_cache_lock` | request coalescing / hit-for-miss | 无核心 | singleflight 类机制 | 项目的 tee-to-disk leader 语义不能直接用 `x/sync/singleflight` |
| 存储 | 文件缓存 + 共享内存索引 | storage backend | 无核心 | 多种后端 | 项目 stdlib 文件 + 内存索引符合 D4 |
| 配置继承 | 指令级继承规则不统一 | VCL | JSON/Caddyfile 模块 | 多框架适配 | 项目 ConfigLayer 方向合理；不要照搬 nginx 嵌套模型 |
| 失效 | 需 `ngx_cache_purge` | PURGE/BAN | 无核心 | PURGE | 项目 Admin/PURGE 方向合理；但缺少 RFC 9111 §4.4 的自动失效 |

### 1.1 Nginx（已核对源码）

- `src/http/ngx_http_upstream.c` 的 `ngx_http_upstream_process_vary()`：`Vary: *` 直接把响应标记为不可缓存；Vary 总长度超过 `NGX_HTTP_CACHE_VARY_LEN`（128）也不可缓存。
- `src/http/ngx_http_file_cache.c` 的 `ngx_http_file_cache_vary_header()`：只对 `Accept-Charset`、`Accept-Encoding`、`Accept-Language` 做规范化，其他头按原值参与哈希。
- 同文件 `ngx_http_file_cache_reopen()`：先按主键找，再按二次键（variant）打开，说明变体查找是独立索引步骤。

**可借鉴**：S1 的按头规范化、S2 的候选变体查找、Vary 长度上限。
**不照搬**：`proxy_cache_key` 的 nginx 变量语法、`proxy_ignore_headers`、worker 模型。

### 1.2 Varnish（已核对源码）

- `bin/varnishd/builtin.vcl` 的 `vcl_builtin_hash()` 只哈希 `req.url` 和 `req.http.host`；Vary 由独立机制处理。
- `bin/varnishd/cache/cache_vary.c` 的 `vry_cmp()`：当启用 gzip 支持时，故意忽略 `Accept-Encoding` 的 Vary 差异，因为 Varnish 会按需 gunzip。
- `bin/varnishd/cache/cache_rfc2616.c` 的 `RFC2616_Vary_AE()`：在 gzip 处理时补 `Vary: Accept-Encoding`。

**可借鉴**：Grace/Keep、请求合并、PURGE/BAN 的运维语义。
**不照搬**：Varnish 的“编码由代理统一处理”模型。项目 D42 存储 Transport 交付的 wire 表示，不能假设可以 gunzip 后共享。

### 1.3 Caddy（已核对源码）

- `modules/caddyhttp/encode/encode.go`：在编码/304 路径补 `Vary: Accept-Encoding`，处理 `304 Not Modified` 的 Vary 记账。
- Caddy 核心没有通用 HTTP 缓存；缓存通常由 Souin 等插件实现。

**可借鉴**：响应头记账、304 的 Vary 处理、Go 模块化写法。
**不照搬**：Caddy 的 handler 链和配置模型；项目接入点在 cloudflared 的 `RoundTrip`。

### 1.4 Souin（已核对源码）

- `pkg/rfc/vary.go` 的 `GetVariedCacheKey()`：`VarySeparator + name:value`，只做 `TrimSpace` 和特殊字符转义，不做通用小写。
- 存储层的 `varyVoter()`（`plugins/*/override/storage/abstractProvider.go`）按 base key 前缀扫描候选键，再比较 Vary 值。
- Souin 是完整缓存系统，包含中间件、存储后端、多种框架适配；不适合作为本项目的库依赖。

**可借鉴**：S2 的“base key + 候选扫描”实现思路、Vary 值转义。
**不照搬**：整个 Souin 依赖、其存储抽象和框架适配。

### 1.5 ATS / Squid / Envoy / HAProxy

未本地检出，仅作背景：

- ATS：对象存储、索引、容量管理值得参考，但项目 D4 已选择 stdlib 文件存储，v1 不需要其架构。
- Squid：完整 HTTP 缓存策略和 freshness 值得参考，但项目范围更窄。
- Envoy/HAProxy：适合参考 filter/事务生命周期；项目已确定在 `RoundTrip` 层接入，不需要引入其模型。

## 2. Go 标准库与库审计

### 2.1 标准库（优先使用，已合理）

| 能力 | 标准库 | 用途 | 结论 |
| --- | --- | --- | --- |
| HTTP 请求/响应/Transport | `net/http` | RoundTripper、Header、Body | 必须使用，不重写协议栈 |
| 流复制/Reader | `io`、`io/fs` | tee、文件读写、`io.ReadCloser` | 足够，不需要流处理框架 |
| 文件/临时文件/rename | `os`、`os.CreateTemp`、`os.Rename`、`filepath` | 原子提交 | 足够；需补目录 fsync 语义 |
| 取消/生命周期 | `context` | 请求/后台任务 | 足够 |
| 并发/同步 | `sync`、`sync/atomic` | 锁、计数 | 足够；不要自建调度系统 |
| 哈希 | `crypto/sha256`、`hash/fnv` | 对象身份、shard | 足够 |
| 头字段 | `net/textproto`、`http.Header` | 规范化/枚举 | 足够；不要手写 HTTP 头解析器 |
| URL | `net/url` | `RequestURI`/`EscapedPath` | 足够 |
| Content-Type | `mime.ParseMediaType` | SSE 判定 | 足够 |
| 常量时间比较 | `crypto/subtle` | Admin token | 足够 |
| 错误分类 | `errors.Is/As` | 错误类型 | 足够 |
| 测试 | `testing`、`httptest`、`t.TempDir` | 单元/集成 | 足够 |
| 堆 | `container/heap` | EDF（PROBE 未来） | v1 不使用 |

### 2.2 已有依赖

| 依赖 | 状态 | 结论 |
| --- | --- | --- |
| `github.com/rs/zerolog` | 上游已有，白名单允许 | 继续使用，不替换为 `log/slog` |
| `github.com/prometheus/client_golang` | 上游已有，白名单允许 | 低基数指标，v1 只注册必要项 |
| `gopkg.in/yaml.v3` | 上游已有，白名单允许 | 继续使用；但避免两套 YAML 解析 |
| `golang.org/x/sync` | 上游 `go.mod` 已有 `v0.14.0`，但 `cache/` 直接 import 未获批 | 见下 |

### 2.3 候选库评估

| 库 | 定位 | 结论 |
| --- | --- | --- |
| `golang.org/x/sync/singleflight` | 通用请求合并 | **不直接适用**：它共享一个函数结果，不能表达“leader 边转发边落盘、等待者提交后读文件”的流式语义。自定义 FlightGroup 有明确必要性；不要为了少写代码替换掉 tee 语义。 |
| `golang.org/x/sync/semaphore`/`errgroup` | 并发控制 | 可用但非必要；v1 的等待者上限/后台任务用简单信号量即可。若引入，需更新白名单和 ADR。 |
| `github.com/pquerna/cachecontrol` | Cache-Control 解析/新鲜度 | 值得评估，但**不要直接引入**。需先核对其对 RFC 9111 的覆盖（尤其 `s-maxage`、`must-revalidate`、qualified `no-cache`、非法值/重复值、`stale-*`）；项目的 D42 严格解析和“解析失败保守旁路”可能需要自定义行为。建议先写 20–30 个表驱动用例，再决定是否替换 `cachecontrol.go`。 |
| `github.com/bartventer/httpcache` | 客户端私有 RoundTripper 缓存 | **不适用**：私有缓存语义，不是共享反向代理缓存。 |
| Souin | 完整缓存系统 | **不适用**：功能范围、存储抽象、框架适配与项目重复；只作参考。 |
| `golang.org/x/time/rate` | 限速 | 上游未包含；不要仅为限速新增依赖。 |
| bbolt/Badger/Redis | KV/存储 | 与 D4 冲突；不引入。 |

### 2.4 结论

- **不需要新增第三方依赖**即可完成 v1；标准库 + 已有 `zerolog`/`yaml.v3`/`prometheus` 足够。
- `x/sync/singleflight` 不能替代自定义 FlightGroup；如果只是为了“看起来少写代码”而引入，会牺牲流式语义。
- `pquerna/cachecontrol` 只建议作为“减少解析代码”的候选，必须先做覆盖评估；默认保持自定义严格解析。

## 3. 最小实现与过度实现审查

### 3.1 已发现的重复/漂移风险

| 问题 | 证据 | 建议 |
| --- | --- | --- |
| 两套 YAML 解析 | `cache/yaml.go` 的 `ParseYAMLConfig` 与 `cache/layer.go` 的 `ParseYAMLLayer` 都定义了 `yaml*` 结构 | D43 接线后保留 `ConfigLayer` 作为唯一解析/合并路径，`ParseYAMLConfig` 改为薄 adapter 或删除 |
| 两套合并逻辑 | `cache/env.go` 先解析 YAML，再逐字段用 env 覆盖；D43 要求各来源先解析为 `ConfigLayer` 再合并 | T1 接线时把 `FromEnv` 改为产出 `ConfigLayer`，删除手写覆盖逻辑 |
| PROBE 配置已暴露但未实现 | `cache/config.go` 的 `ProbeConfig`、`cache/env.go` 的 `TUNNEL_CACHE_PROBE_*`、`cache/rules.go` 的 `probe` 字段；PROBE Deferred | 二选一：v1 明确拒绝 `probe.enabled=true` 并提示未实现；或保留字段但启动时 warning，且不校验未启用字段 |
| `Scheduler` 接口属于未来功能 | `architecture.md` §3.1 | v1 代码不要引入 `Scheduler`；PROBE 获批后再加 |
| 模块数量偏多 | `architecture.md` §2 列出 19 个文件 | 不强制合并；但 `freshness.go`+`cachecontrol.go`、`store.go`+`index.go`+`lease.go`、`flight.go`+`tee.go`、`stale.go`+`refresh.go` 可在不超文件门禁的前提下合并，减少接口/状态数量 |
| JSON/YAML 字段不一致 | `cache/rules.go` 的 `jsonRule` 没有 `allow_cookie_public`；`cache/yaml.go` 有 | v1 不实现该字段，但应保持“解析/拒绝”一致：JSON 也应识别并拒绝或接受后忽略 |

### 3.2 合理的自定义

- **FlightGroup**：tee-to-disk + 等待者读已提交文件，标准库没有等价物；自定义合理。
- **文件 Store**：D4 已决策；`os.CreateTemp`/`Rename`/`fsync` 足够，不需要嵌入式 KV。
- **Cache Key**：项目特定的 scheme/host/path/query/AE 组合；标准库 `net/url` 足够，不需要序列化框架。
- **配置层**：D43 已批准 `Optional[T]` + `ConfigLayer` + 反射合并；保留。
- **Host 校验/大小解析**：小型纯函数，测试充分即可；不需要额外库。

### 3.3 不应做的事情

- 不要自写 HTTP 头解析器或 HTTP 代理；使用 `net/http`。
- 不要引入通用文件存储/数据库框架。
- 不要为 v1 建通用 Worker Pool/调度器；PROBE 的 EDF 延后。
- 不要为了“和 nginx 一致”引入 nginx 配置模型。
- 不要把 Cloudflare CDN 的缓存行为当作 cloudflared Tunnel 的行为。

## 4. 待维护者确认

1. 是否在 T1 把 `FromEnv`/`ParseYAMLConfig` 统一到 `ConfigLayer`（建议是）。
2. v1 对 `probe.enabled=true` 是拒绝还是 warning（建议拒绝或明确 warning）。
3. 是否评估 `pquerna/cachecontrol`（建议先做覆盖矩阵，不急于引入）。
4. 是否批准 `x/sync` 直接 import（建议不批准；FlightGroup 自实现）。
