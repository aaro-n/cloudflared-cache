# 架构设计

> 需求见 `requirements.md`；决策见 `decisions.md`；配置见 `config-reference.md`。
> 上游接入点最初基于 `phase0-recon.md` 的 2026.3.0 实测；维护基线为 D51 的 `2026.12.0` / commit `735442ba...` / Go `1.27.4`，D59/D61 起 CI/发布固定最新已正式发布 stable（`v0.1.0` 为 `2026.12.2` / Go `1.27.5`），接入点在当前组装验证中保持。
>
> **范围收敛（2026-12-17；状态更新 2026-12-25）：** 本文保留完整目标架构作为历史设计参考；其中未实现的 Grace/Keep/stale serving/后台刷新、PROBE/EDF、Admin/PURGE/BAN/完整指标、Cloudflare 响应头、多架构、ACC-2B-4 等产品功能已 `Abandoned`，不再计划实现；D58 诊断可观测性已实现（`Implemented / VPS Validation Pending`）。真实 GitHub Actions、GHCR 构建/推送/Digest 与 Release 流程历史记录为已于 2026-12-23 完成首次 `v0.1.0` 远程验证（2026-12-25 对账待核实，见 feature-status.md §4.2a；统一 pipeline 于 2026-12-24 验证；2026-12-25 D63→D64 修正正式发布入口与定时更新边界：`release: published` 触发 Candidate 并经 Promote 审批，`schedule` 在正式 Release 与 `latest` 镜像存在且上游 stable 变化且 verify+AI gate 通过后直接发布跟随上游的镜像标签）；仍 `Pending` 的是 T13 最小真实环境验证、D58 VPS 验证、漏洞扫描与 T11 完整 v1 强化/性能（T11 不是 0.1.0 准入条件）。当前实际实现范围、证据与 0.1.0 阻断见 [`feature-status.md`](feature-status.md)。

## 1. 设计约束

- 单进程：缓存内嵌在组装后的 cloudflared 二进制中，不增加旁路容器。
- 默认关闭：`cache.enabled=false` 时，请求路径与上游完全一致。
- 只在 HTTP 源站 `RoundTrip` 层工作：不碰 Tunnel、QUIC、TCP、WebSocket 管道。
- 缓存引擎不依赖 cloudflared 内部包：便于独立测试和上游跟踪。
- 资源有界：Body 落磁盘，容量受 `max_size`/`max_object_size`/`min_free_bytes` 限制；当前没有后台刷新/探测任务。`memory_index_budget` 仅保留解析与显式拒绝（`Abandoned`），尚无运行时索引内存预算实现。

## 2. 进程与部署模型

```text
Cloudflare Edge
      |
      v
cloudflared-cache（单个二进制/容器）
  ├── 原有 Tunnel / QUIC / HTTP2 / TCP / WebSocket 逻辑
  ├── 原有 ingress 路由
  ├── 新增 cache.Engine（进程级单例）
  └── 可选 admin listener（已 Abandoned，当前不启动）
      |
      v
GoToSocial / 其他 Docker 应用
```

- 缓存引擎生命周期由 `cmd/cloudflared/tunnel` 创建和启动，随进程上下文关闭。
- 配置热更新只重建 `httpService`、`transport` 和 `Proxy`，不重建引擎。

缓存引擎是本仓库的自有包，位于仓库根 `cache/`；组装时复制进上游模块，成为 `github.com/cloudflare/cloudflared/cache`（D40）。

```text
cache/                              # 当前实际源码（省略 *_test.go）
  config.go env.go env_apply.go config_field.go config_file.go
  layer.go yaml.go yaml_node.go rules.go size.go setup.go unsupported.go
  key.go host.go matcher.go policy.go
  cachecontrol.go response_admission.go response_headers.go response_snapshot.go
  freshness.go acceptencoding.go vary.go variant_runtime.go pipeline.go
  engine.go engine_store.go engine_revalidate.go hit.go hit_body.go tee.go flight.go revalidate.go
  observability.go close_bounded.go log.go log_redact.go sample_*.go
  store_schema.go store_layout.go store_fs.go store_index.go store_recover.go store_scan.go
  store_lease.go store_reader.go store_capacity.go store_evict.go store_stream.go
  store_staged.go store_lifecycle.go store_disk_linux.go store_disk_other.go
```

历史设计中列出的 `stale.go`、`refresh.go`、`probe.go`、`scheduler.go`、`admin.go`、`metrics.go` 不属于当前实现（对应产品功能已 `Abandoned`）。

依赖规则：

> `probe.go` 和 `scheduler.go` 描述原计划的可选 PROBE 增强；PROBE 已于 2026-12-17 标记 `Abandoned`（原 Deferred from v1），不再实现也不启动周期性探测调度器。

- `cache/` 可以依赖：标准库、`zerolog`、`prometheus/client_golang`、`gopkg.in/yaml.v3`（配置解析）。
- `cache/` 不得依赖：`proxy`、`ingress`、`connection`、`orchestration`、`config`。
- `config/configuration.go` 增加 `Cache *cache.Config` 字段，形成 `config -> cache` 的单向依赖。
- 接入代码只允许出现在 `patches/` 对应的白名单文件，见 `upstream-maintenance.md`。

### 2.1 依赖白名单与候选评估

| 依赖/方案 | 状态 | 用途与约束 |
| --- | --- | --- |
| Go 标准库（`net/http`、`io`、`os`、`filepath`、`container/heap`、`crypto/sha256`、`sync` 等） | 允许 | HTTP、文件存储、哈希、堆、同步等基础能力优先使用标准库 |
| `github.com/rs/zerolog` | 允许 | 沿用 cloudflared 现有结构化日志，不改为另一套日志体系 |
| `github.com/prometheus/client_golang` | 允许 | 沿用现有指标依赖，保持低基数标签 |
| `gopkg.in/yaml.v3` | 允许 | 仅用于已规划的本地 YAML 配置；具体版本须随上游模块核实 |
| `golang.org/x/sync`（`singleflight`/`semaphore`/`errgroup`） | 候选，未纳入 cache 直接依赖白名单 | Phase 0 发现上游模块已有该依赖，但 `cache/` 直接 import 仍需维护者确认并更新本白名单；PROBE 专用并发工具在 PROBE Deferred from v1 期间不引入 |
| `golang.org/x/time/rate` | 未批准 | 当前锁定上游模块未包含；不得仅为限速直接新增依赖。若未来确有必要，先提交 ADR；否则使用受限的内部实现或标准库同步原语 |
| Souin | 源码研究候选，不作为当前依赖 | 可研究 HTTP 语义/存储接口；不得假设其代理产品可直接抽成共享缓存库，须先核验 API、许可证、依赖树和代理缓存语义 |
| `bartventer/httpcache` | 不直接用于共享代理缓存 | 其定位是 private/client-side RoundTripper cache；可参考接口/测试，不得未经共享缓存安全审查直接复用 |
| bbolt、Badger、Pebble、NutsDB、Redis | 当前禁止 | 与 D4 的标准库文件存储决策冲突；变更前必须提出并获批新 ADR |
| `log/slog` | 不替换现有 logger | 虽为标准库，但本项目沿用 cloudflared 的 `zerolog`；迁移需另行评估，不在缓存任务内顺手替换 |

标准库优先使用提示（按职责选用，不要求每个模块都用）：

| 标准库能力 | 用途 | 限制 |
| --- | --- | --- |
| `os.CreateTemp`、`os.Rename`、`filepath`、`io/fs` | T4/T5 临时文件、路径和存储 | 临时文件必须在缓存文件系统内；rename 的同文件系统/平台语义需测试，不假设可覆盖仍打开的文件。 |
| `hash/fnv` | T4 内存索引分片 | 只选择 shard，不得作为对象身份或安全 key；对象身份仍使用 SHA-256。 |
| `sync`、`sync/atomic`、`context` | 锁、独立计数、取消与生命周期 | 复合不变量用锁；atomic 只用于独立计数/简单状态，不拼装跨字段事务。 |
| `crypto/subtle`、`errors` | Admin token 常量时间比较、错误分类 | token 比较使用 `subtle.ConstantTimeCompare`；错误分类用 `errors.Is/As` 保留类型。 |
| `net/url`、`net/http`、`net/textproto`、`mime` | URL/escaped path、HTTP、头字段规范化、Content-Type | 不用简单字符串切分替代 Cache-Control 或 HTTP token 语法解析。 |
| `container/heap` | EDF 优先队列 | 只在 PROBE 获批后用于 T9；v1 不引入/实现该调度器。 |
| `testing`、`net/http/httptest`、`t.TempDir` | 单元/集成/临时存储测试 | 使用可控 `Clock`/`StoreFS`/`fakeOrigin`，不用真实等待和外部 mock 依赖。 |

新增第三方依赖或扩大 `cache/` 直接依赖白名单前，必须说明：具体调用点、是否已在锁定上游模块中、许可证、维护状态、传递依赖、Go 版本、构建体积/资源影响、共享代理缓存语义、安全性、替代方案和测试计划。仅“上游 go.mod 已有”不自动等于 `cache/` 可直接依赖。

PROBE 专用依赖在 PROBE 已 `Abandoned`（2026-12-17）后不进入依赖集合。

## 3. 请求路径与引擎接口

```go
type Origin interface {
    RoundTrip(*http.Request) (*http.Response, error)
}

func (e *Engine) RoundTrip(req *http.Request, origin Origin) (*http.Response, error)
```

接入点：

```go
// proxy/proxy.go, proxyHTTPRequest
resp, err := p.roundTrip(httpService, roundTripReq)

func (p *Proxy) roundTrip(origin ingress.HTTPOriginProxy, req *http.Request) (*http.Response, error) {
    if p.cache == nil {
        return origin.RoundTrip(req)
    }
    return p.cache.RoundTrip(req, origin)
}
```

为什么在这里：

- WebSocket 头已设置，Upgrade 判断可靠；
- `origin` 是未包裹的 `httpService`，刷新任务直接调用它；未来 PROBE 获批实现时也必须绕过缓存调用该 origin；
- 不改变 `ingress` 的 URL 改写逻辑；
- 关闭缓存就是一次 nil 判断，行为完全不变。

enabled 时 `Engine.RoundTrip` 的内部顺序（当前实现，T5/T6/T7 已接入）：

1. sampler 仅在 cache disabled 时挂载并由外层 `RoundTrip` 包裹；
2. `evaluateRequest`（T2）得到 eligible/规则/身份等请求决定，并记录 `cache_request` 调试日志；
3. 为 eligible 且非客户端条件请求复制 ingress `*http.Request`（含 Header clone），并采样 `RequestTime`，因为 origin 会原地改写 URL/Host；
4. `lookupIdentity` 计算对象身份；可缓存请求先走 T6 HIT（新鲜对象直接返回本地 Body，重算 Age），否则走 T7 条件再验证（适用时）；
5. 不可缓存请求直接 `forwardMiss` 回源并标记 `BYPASS`；可缓存但当前无 store 时记 `MISS` 回源；
6. 可缓存 MISS 经 `flightMiss` 合并同 `objectIdentity` 并发请求：leader 调用 `origin.RoundTrip` 并在返回后运行 T2b → T3a → T3b → T3c 管线，再经 `maybeTee` 在客户端读取 Body 时流式写入（完整 EOF 且校验通过才提交）；follower 等待 leader 完成后重新 lookup，未命中则自行回源（不共享 leader Body，超时/超上限直接回源，不返回 503）；
7. 在启用时设置 `X-Cloudflared-Cache` 诊断标头（`HIT`/`MISS`/`BYPASS`，可关闭）；origin 错误、nil 响应、Context 取消等均保持原响应/错误语义。

时钟与管线是内部 seam（`Engine.now`/`Engine.pipeline`），生产分别为 `time.Now` 与 `evaluateResponsePipeline`，测试可注入；不扩展公开配置。管线 panic 由 `safeResponsePipeline` 转为 `internalError`（fail-open，原响应透传）。`maybeTee` 或写入失败不会改变 origin 响应，只放弃缓存写入；`cacheCandidate()` 只表示存储/再验证候选，不是 HIT 谓词；stale/no-cache 保留 T3b 的验证要求。

### 3.1 内部接口

```go
type Origin interface {
    RoundTrip(*http.Request) (*http.Response, error)
}

type Store interface {
    Open(ctx context.Context, key ObjectKey, gen uint64) (io.ReadCloser, error)
    Put(ctx context.Context, key ObjectKey, gen uint64, src io.Reader, limit int64) (StoredBody, error)
    Delete(ctx context.Context, key ObjectKey) error
}

type Policy interface {
    EligibleRequest(*http.Request) Decision
    EligibleResponse(*http.Request, *http.Response) Decision
    Freshness(*http.Request, *http.Response, time.Time) Freshness
}

type Scheduler interface {
    Schedule(key ObjectKey, deadline time.Time, generation uint64)
    Start(ctx context.Context)
    Stop(ctx context.Context) error
}
```

约束：

- 所有 I/O 接受 `context.Context`。
- 返回的 Body 必须有明确的关闭责任。
- 存储接口不向 HTTP 层暴露本地路径。
- 适配层不持有 cloudflared 的 Tunnel 私有状态。

### 3.2 错误分类

| 错误 | 含义 | HTTP 行为 |
| --- | --- | --- |
| `ErrBypass` | 策略拒绝缓存 | 直接回源 |
| `ErrMiss` | 未命中 | 回源 |
| `ErrStorageUnavailable` | 磁盘/索引不可用 | 回源，记录错误，读路径不受影响 |
| `ErrCorruptObject` | 元数据或 Body 损坏 | 删除/隔离对象，回源 |
| `ErrOrigin` | 源站错误 | 按 stale 策略或透传 |
| `ErrLeaseLost` | generation/lease 失效 | 放弃提交，不覆盖新结果 |
| `ErrTooLarge` | 超过对象/探测上限 | 旁路或中止探测 |
| `ErrQueueFull` | 后台队列满 | 延后/丢弃低优先级任务，用户请求仍回源 |
| `ErrUnauthorized` | 管理接口认证失败 | 401/403 |

原则：缓存层错误默认 fail-open（旁路），不得因为缓存内部错误阻断正常代理。

## 5. 缓存键

```text
baseKey = SHA-256(
  "v2\n" +
  lowercase(hostWithoutPort) + "\n" +
  normalizedPort + "\n" +
  keySchemeToken + "\n" +
  escapedPath + "\n" +
  rawQuery
)
```

- `host`：`req.Host`，去掉端口；为空时回退 `req.URL.Host`；IPv6 用 `net.SplitHostPort`。DNS 名去掉末尾根点；IP 使用规范字面量，避免尾点/IPv6 展开形式绕过规则或碎片化 key。
- 默认端口归一化：使用独立命名空间常量 `keyDefaultPort = "443"`，不从请求协议推导；其他显式端口保留。显式端口先规范化为十进制；非法端口或未加方括号的 IPv6 authority 一律旁路。无端口与 `:443` 归一；`:80`/`:8080` 等独立。规则匹配的 `effectivePort` 同样使用 443。
- scheme：D50 使用固定命名空间 token `keySchemeToken = "https"`，不读取 `X-Forwarded-Proto`/`URL.Scheme` 决定身份。`URL.Scheme` 仅做有效性检查：空值允许；非空须大小写不敏感等于 `http`/`https`，否则旁路；不做空白裁剪。XFP 不参与准入/Key/Vary，仍按原代理行为原样转发。
- D50 假设同一 host/path 的 origin 内容不依赖 eyeball 的 http/https；需要 scheme 区分的部署必须禁用该 host 缓存或使用不同 hostname。详见 `docs/decisions.md` D50。
- path：`req.URL.EscapedPath()`，空则 `/`；不以 `/` 开头的目标或 opaque URL 一律旁路；不做 `..` 归并。
- query：原样参与，不排序、不删除、不解析。
- 诊断只保存 `query_hash`，不保存 query 值。

### 5.1 变体

- 解析响应 `Vary`，头名小写。
- 响应侧规则：
  - `Vary` 缺失或仅含 `accept-encoding`：允许进入后续缓存准入/存储判定。
  - `Vary` 含任何非 `accept-encoding` 字段（含 `host`、`accept-language`、`user-agent` 及混合字段）：不缓存该响应（BYPASS）。
  - `Vary: *`：不缓存。
  - 非法或无法解析的 `Vary`：不缓存。
- `Vary: Host` 由“非 AE Vary 不缓存”通用规则覆盖；保留为未来扩大 Vary 支持范围时的专项问题（F-104），不是 AE-only v1 的独立前置条件。
- 无 `Vary` 的响应也使用 canonical `Accept-Encoding` 作为变体维度：这是项目保守的缓存身份策略，不是 HTTP 要求源站必须按 AE 区分表示；可能造成缓存碎片，但不会因忽略 AE 产生跨变体错误命中。
- 不建立完整 Vary 候选索引；不实现非 AE 头的 missing/空值/排序匹配。
- AE 预算沿用现有 P3 早停公式：

  ```text
  L_AE = len("accept-encoding") + 1 + len(normalizedAE) = 15 + 1 + len(normalizedAE)
  ```

  `L_AE > 8192` → BYPASS。该公式是项目编码预算的继承项，不是 HTTP 协议要求。
- 最终对象键：`baseKey || variantHash`。
- `variantHashVersion` 是独立版本空间；D52 冻结为 `v2`。旧完整 Vary 的 `v1` 变体不读取、不迁移，启动时隔离或清理。
- 运行时身份（T2b）：T2 eligible 请求携带已规范化的 `Accept-Encoding`；`variant_runtime.go` 读取响应 `Vary`，若含非 AE 字段、`*`、非法成员或预算超限则返回零 key（不存储）；否则按 canonical AE 生成 `variantDecision`，供 T5 写入、T6 lookup/HIT 与 T7 再验证使用。响应 `Vary` 不得反向改变 T2 的请求准入结论。
- 304 合并后必须重新检查 `Vary`；若新增非 AE 的 `Vary` 或变为超出支持范围，旧对象退出可服务集合（逻辑退休），不创建新 variant，也不立即删除被引用的 Body；Body 清理由 retired-body ledger 与最后 reader 释放协作完成。

## 6. 准入与规则

### 6.1 请求

任一条不满足即 BYPASS：

- 缓存总开关开启；
- 方法 GET/HEAD；非安全方法（非 GET/HEAD/OPTIONS/TRACE，含未知方法）不读写缓存对象，但在源站返回 2xx/3xx 后失效 target URI 下全部 AE 变体并推进各变体 generation fence（PD-06A / RFC 9111 §4.4）；失效在同一临界区内完成 reader 屏障（未处理变体在失效进行中不可新鲜命中），再以原子整体交换把失效意图持久化到单一 journal 文件（损坏即恢复 fail-closed、写失败则 store 降级旁路），随后以互斥的原子 metadata 重写持久化 must-revalidate 标记（沿用既有 storedFreshness.Revalidate 位）后物理删除，因此删除失败或中断时旧对象不得作为普通新鲜 HIT；标记与删除双 I/O 失败时营救删除 body，对象物理不完整、重启后首次使用即失效；三重 I/O 失败加崩溃于重试前时，恢复按 journal 强制匹配 entry 再验证并持久化标记、清除可满足记录；4xx/5xx/网络错误不失效；`Location`/`Content-Location` 不扩展（PD-06B 未实现）；
- URL 不含 userinfo（含凭据的 absolute-form 一律旁路）；
- EscapedPath 不含 dot-segment 或百分号编码的 `.`/`/`/`\`；不做路径重写，直接旁路；
- 无 Upgrade / Connection: upgrade（`Connection: keep-alive` 不旁路）；
- 无 Range / If-Range；
- 默认无 Authorization / Cookie / Signature；
- 请求 `Cache-Control` 可安全解析（AR-06）：不含 `no-store`（含则旁路）；含 `no-cache`（RFC 9111 §5.2.1.4，advisory，F-022）时请求仍 eligible，但新鲜存储响应必须经同步条件再验证后方可复用（无 validator 则无条件 MISS）；其余请求指令（max-age/max-stale/min-fresh/only-if-cached）v1 不支持、忽略并文档化；
- GET/HEAD 不携带 Body（`ContentLength != 0` 或存在 `TransferEncoding`，AR-15）；
- `Accept-Encoding` 非缺失/空，且能按 D42 规范化为完整协商指令（多字段、重复/冲突、非法、超 8192 字节均旁路）；
- 匹配规则且规则 enabled；
- 请求头大小在入口/Transport 限制内；v1 不新增独立数值上限。

### 6.2 响应

必须同时满足：

- 状态码 200/203/204；
- 无 Set-Cookie；
- Cache-Control 不含 no-store/private（任何 `private`，含 `private="f"`，整条不可存储；`no-cache` 可存储但每次使用前必须验证，不等同 no-store）；
- Vary 不含 `*`；
- ContentLength >= 0 且 <= max_object_size（204 例外；`max_object_size <= 0` 视为配置错误，所有响应不可判定）；
- 无 Trailer；
- Content-Type 不是 `text/event-stream`；
- 不是 206；
- 请求不是 HEAD（HEAD 只读）。

T3a 以纯函数 `evaluateResponseAdmission` 实现上述判定，输出 `admissible`/`notAdmissible`/`undecidable` 三态；零值为 `undecidable`，失败关闭。未定事项按保守方向处理：

- `Content-Encoding` 缺失才继续；存在但为空、`identity`、`gzip`/`br`/`deflate`/`zstd`、多字段行或编码链均不可存储（PD-02 已 Accepted 方案 A：当前只允许无 CE，仍保持 fail-closed）。
- T3a 当前将任何非 nil `resp.Trailer`（含空 map）视为 present；HTTP/2 且 `resp.Trailer == nil` 可成为候选但 `trailerPending=true`；存在 `Trailer` 头即不可存储；HTTP/1.1 chunked 或其他无法确认的协议为 `undecidable`。
- T3c 按更细的规则复核：只有 `len(resp.Trailer) > 0` 才算实际条目；空 non-nil map 在 HTTP/2 上只表示“待确认”，T5 必须在 Body 读到 EOF 后再次检查 Trailer。候选资格不是最终写入许可。
- 合法但未知的 Cache-Control directive 忽略；已知 directive 的非法参数、语法错误或重复冲突 delta-seconds 为 `undecidable`；`public`/`s-maxage` 不能覆盖 `no-store`/`private`。
- T3b/T3c 已实现纯函数；T3d 已在 `Engine.roundTrip` 串联 T2b → T3a → T3b → T3c；当前管线结果已被 T5 写入、T6 HIT 与 T7 再验证消费（不再只形成候选并丢弃）。

`response_headers.go` 在存储和回放时剥离固定 hop-by-hop 字段（Connection、Keep-Alive、Proxy-Connection、Transfer-Encoding、TE、Trailer、Upgrade、Proxy-Authenticate、Proxy-Authorization、Proxy-Authentication-Info）及 `Connection`/`Proxy-Connection` 动态声明的字段；这些字段本身不使其他条件合格的响应旁路。若动态点名 `Cache-Control`、`Vary`、`Date`、`Expires`、`ETag`、`Last-Modified`、`Content-Type` 或 `Content-Location`，快照直接 `undecidable`，避免静默改变已做出的准入/新鲜度结论。

`response_snapshot.go` 的 `buildResponseSnapshot` 在过滤前完成安全与帧格式判定：

- `Set-Cookie`、`Content-Encoding`（含空值）和 `resp.Uncompressed` 一律不产生快照；不得通过删除字段“洗白”。
- 检查 `resp.TransferEncoding`、`Transfer-Encoding` 头、HTTP/2/3 连接专属头和未知协议；`Content-Length` 头必须与 `resp.ContentLength` 一致，非法/冲突/溢出一律 `undecidable`。
- 204 要求 `ContentLength=0`，快照删除 CL/TE 且 `bodyLength=0`；HEAD 不产生快照。
- 快照删除 `Age` 与 `Content-Length`；`ageSeconds`/`bodyLength` 单独保存；`freshnessDecision` 原样携带，T3c 不重算，stale 不会变 fresh。
- 快照 Header 是 canonicalize 后的深拷贝；源响应、请求、admission/freshness 不被修改，Body 不被读取/关闭。
- qualified `no-cache="field"` 的字段级剥离暂未实现；T3a 将其当作 unqualified（每次验证），字段只在验证成功后回放。

含 Trailer 的响应仍因 Trailer 语义旁路；101 不在可缓存状态集合内。

### 6.3 静态文件 / 目录语义

- 主匹配维度是 `hosts` + `path_prefixes` / `paths`；未匹配默认 BYPASS。
- 第一条命中生效；`enabled: false` 的命中规则仍终止扫描并 BYPASS，后续规则不得覆盖显式旁路。
- `request_headers` 全部条件命中才算匹配；缺失头不命中；多字段值时所有值必须等于期望值；非法头名/仅大小写不同的重复条件返回错误；集成层按 D55 禁用 Cache 并 Warn。
- 可选 `extensions` 只作为附加过滤，不能单独决定缓存，避免 `/account/private.css` 这类缓存欺骗。
- 只缓存完整、已知长度的响应；SSE、chunked、未知长度、超出 `max_object_size` 一律旁路。
- Range/206 第一版旁路；v2 从已缓存的完整对象提供 Range。
- 旧 `X-Cache`（T10）已 `Abandoned`；现行诊断头为 `X-Cloudflared-Cache: HIT|MISS|BYPASS`（D58，默认开启，`status_header=false` 可关闭且不影响缓存）。
- 与静态缓存模型的完整说明见 `static-cache.md`。
- 规则顺序、TTL 模式、cache key 与 Cloudflare/CloudFront 的对比见 `rule-model.md`。

## 7. 新鲜度与 Age

优先级：

```text
s-maxage > max-age > (Expires - Date) > 规则 TTL 回退
```

- 规则 TTL 只在没有显式新鲜度时使用。
- `no-cache` 允许存储，但每次复用前必须验证。
- 存储/重放响应头使用独立的 `response_headers.go` 过滤层：移除固定 hop-by-hop 字段及 `Connection` 中动态点名的字段；回放和 304 合并前再次过滤，不能假设 Transport 已清理所有来源响应。Cache-Control 在 `cachecontrol.go` 按指令语法解析，不使用逗号简单切分；语法错误、重复值冲突或无法安全解释的指令保守旁路。
- `must-revalidate`/`proxy-revalidate` 过期后不得 stale。
- `immutable` 在新鲜期内不触发验证。

Age（RFC 9111）：

```text
apparent_age          = max(0, response_time - Date)
response_delay        = response_time - request_time
corrected_age_value   = Age + response_delay
corrected_initial_age = max(apparent_age, corrected_age_value)
resident_time         = now - response_time
current_age           = corrected_initial_age + resident_time
```

返回缓存响应时重算 `Age`，不复用存储值。

T3b 以纯函数 `evaluateFreshness` 实现上述规则，输入为显式 `RequestTime`/`ResponseTime`/`Now`，不读取 wall clock：

- Freshness lifetime 首次匹配 `s-maxage > max-age > (Expires - Date) > RuleTTL`；`Date` 缺失时用接收时间参与 freshness/Age 计算，且不自动补 `Date`；显式新鲜度存在时（含 `max-age=0`、非法或过期 `Expires`）不回退 RuleTTL。
- 非法 `Expires`（尤其 `"0"`）视为已过期；多个 `Expires` 相同才采用，不同或混入非法值为 lifetime=0。多个/非法/空 `Date` 为 `undecidable`（PD-17 已 Accepted：这是项目保守选择，不宣称符合 RFC 9111）。
- 不启用启发式 freshness；无显式新鲜度且无 RuleTTL 时为 `undecidable`。
- `Age`：缺失为 0；列表值取第一个成员；首个成员非法或为负则忽略整个字段（按 0 参与计算，不把 freshness 判为 `undecidable`）；溢出饱和到 `2^31`。
- `current_age` 以整秒计算并饱和到 `2^31`，避免整数回绕。
- 复用资格：`no-cache` 只增加 `revalidate`，不变成 no-store；`ignore_origin_no_cache` 只清除该要求；`must-revalidate`/`proxy-revalidate`/`s-maxage` 过期后 `staleAllowed=false`；`immutable` 不延长 lifetime。
- T3b 只收窄 T3a：`admission.candidate()` 是前提，`usableWithoutValidation` 再次校验；零值 `undecidable` fail-closed；T3b 本身不读写缓存、不修改响应头。当前 Engine 已将 freshness 结果用于 T5 写入、T6 HIT 判定、T7 再验证与 D58 日志。

## 8. 存储

### 8.1 布局（D52）

```text
<root>/v1/
  meta/<k0:2>/<k2:4>/<baseHash>/<variantHash>.json
  bodies/<k0:2>/<k2:4>/<baseHash>/<variantHash>/<generation>.body
  tmp/<random>.body
  tmp/<random>.meta
  trash/<random>
```

- 每个 Variant 独立元数据与独立 Body 路径，与对象键 `baseHash || variantHash` 一一对应。
- `baseHash` 使用 D50 的 `baseKeyVersion=v2`；`variantHash` 使用独立版本空间，D52 冻结为 `v2`。旧完整 Vary 的 `v1` 对象不读取、不迁移，启动时隔离或清理。
- 路径只使用经过验证的 hash，不暴露原始 URL、Path 或 Query。
- 元数据使用明确 allowlist：schema/version、base key version/hash、variant hash/version、generation、revision、status、允许持久化的响应头、body length、body SHA-256、Content-Encoding、ETag、Last-Modified、freshness 时间、last access snapshot。禁止原始 URL/Path/Query、Cookie、Authorization、Signature、完整请求头、原始 Accept-Encoding、token。
- 响应头按 allowlist 持久化，不无差别保存所有源站头。
- last access 以内存索引为主；metadata 只在提交/淘汰/优雅关闭等有界时机写快照，不为每次读取改写 metadata。恢复缺失/损坏时回退到 metadata mtime。

### 8.2 原子提交与 durability（D52）

1. 写 Body 临时文件，流式计算大小/SHA-256；超过 `max_object_size` → 中止并删除临时文件。
2. 按 durability 模式决定是否 `fsync` Body 临时文件。
3. rename Body 到最终 generation 路径。
4. 写元数据临时文件；按 durability 模式决定是否 `fsync`。
5. 替换已有元数据前，将有界的旧 metadata 副本保存到 tmp；rename 元数据到最终 `<variantHash>.json`。
6. 校验 Body/metadata 的 generation、长度、SHA-256 配对通过后，才注册索引；成功提交后清理旧 metadata 备份。
7. 旧 generation 的 Body 在引用归零后删除；逻辑退休/刷新替换后的旧 Body 由 retired-body ledger 管理，见 §8.4。

元数据替换失败回滚：

- metadata rename 之后的失败（`sync` 模式目录 fsync 失败、fence 失效、关闭）必须按 generation fence 决定：fence 未改变且 Store 未关闭时恢复旧 metadata 并删除新 Body；fence 已改变（失效/淘汰/退休）时丢弃旧备份并删除新文件，不得复活已失效对象。
- 回滚决策与 metadata 恢复/删除在 `store.mu` 下串行，避免与并发失效交叉；恢复 rename 失败时保留新 metadata 与新 Body 的配对，不留下指向缺失 Body 的 metadata。
- 备份仅在 tmp 中暂存，启动恢复清理 tmp；崩溃只可能留下完整的旧对象或新对象，不产生混合 generation。

Durability 模式：

- `none`（默认）：只保证同一文件系统内 rename 的可见性原子；**不承诺断电后的文件持久性**；启动必须校验配对、长度和 SHA-256。
- `sync`：显式承担文件与父目录 `fsync` 的持久性保证。

崩溃语义：

- Body 已提交、元数据未提交 → 启动清理孤儿 Body。
- 元数据存在、Body 缺失/大小或 hash 不符 → 隔离/删除 metadata，不注册。
- schema/版本不兼容 → 隔离/清理，不崩溃，不做复杂迁移。
- 临时文件永不视为有效对象。
- 崩溃允许丢缓存对象，不允许命中半成品。

### 8.3 索引、租约、恢复与淘汰（D52）

- Store 在 Recover 完成前不 Ready。
- 单进程；多进程共享同一 cache root 不在 v1。
- 写租约按 `baseKey||variantHash`，同一对象同一时刻最多一个提交者。
- 读租约通过打开 fd 保持；淘汰、替换和删除必须等待租约归零。
- 内存索引不是权威数据源，必须可从磁盘重建；分片是实现细节，不作为验收合同。
- 启动扫描清理临时文件、孤儿 Body、缺 Body 的 metadata、损坏 JSON、长度/hash 不符对象；旧对象若已过期，恢复为 stale，不得恢复为 fresh。
- `store.mu` 不持有慢文件 I/O：`invalidate`/`evict` 的 metadata 删除与 `statfs`（容量预留、可写恢复）在锁外执行；锁外期间通过 `metadataRemovals`、generation 与 usage/reserved 重新校验保持索引、账目和 lease 约束一致。metadata 删除失败时对象保持完整可读，且移除阻塞标记后允许重试。
- 恢复失败按 LIFE-002：禁用缓存、记录错误、Tunnel 继续 passthrough。
- 淘汰顺序：先清失效/超 Keep，再 LRU；先移出索引，引用归零后 rename 到 trash 再删除。
- 磁盘剩余低于阈值 → 停止写入，读取不受影响；容量账本必须覆盖临时文件和 trash 占用。

### 8.4 退休对象与 retired-body ledger（T7）

- 统一 retired ledger 以 `(indexKey, generation)` 为唯一身份，阶段为 `retiring` / `retired` / `cleanupPending`；正常索引对象、retiring、retired、cleanupPending、trash、pending body 与 reserved 账目严格互斥，不重复计数。
- Body 物理删除成功前不扣减占用；清理失败保留 ledger 与占用。逻辑退休时索引移除与 retiring ledger 登记在同一 `s.mu` 临界区完成。
- 异步 metadata 重试与 Body 清理共用 claim 机制但以 `claimKind`（`none` / `metadataRetry` / `bodyCleanup`）与单调 `claimToken` 区分；迟到回调必须匹配 `(key, generation, claimKind, claimToken)`，token 溢出 fail-closed，不回绕。
- metadata 删除/复核 I/O 在 `s.mu` 外执行，不在锁内做不可控文件 I/O。删除失败必须复核 metadata 身份/generation/可读性：不存在按退休成功处理；匹配且完整才允许恢复索引；损坏、非法、身份不匹配或状态不确定一律 fail-closed，maintenance 重试前重新证明归属，禁止删除不可读、非法或不匹配文件。
- 退休推进 generation 的时机为 metadata 删除成功或确认不存在之后；退休失败或不确定不提前推进，也不解释为退休成功。
- 刷新使用 expected-generation lease：同一 `s.mu` 临界区检查索引对象存在、generation 匹配、同 Key 无 writer、无 retiring 屏障；lease 不跨源站网络请求持有；提交受现有 lease/fencing 保护。
- 刷新容量预留与提交后整理均排除当前刷新 Key，不允许通过淘汰当前刷新对象制造空间；排除自身后仍不足则刷新失败，不自淘汰当前对象。
- Body 清理复用 `releaseRead` 作为最后 reader 释放触发点；`readRefs` 是唯一 reader 引用计数来源；`pendingBodies` 与 retired ledger 互斥；不复用 `trashBody`。reader 释放只推进本 Key/generation 的清理，不触发全量 maintenance（排队 retry 由下一次写容量预留或退休完成推进），避免慢磁盘阻塞 HIT 或关闭。
- 304 刷新使用双 reader：一个 reader 流式复制并校验长度/SHA-256，另一个独立 reader 保持 pin 供本次客户端响应；最后 reader 释放后才允许清理 Body。旧 reader pin 只保证文件生命周期，不保证服务资格；generation stale 后不得使用旧 generation Body 响应客户端。
- generation fence 按资格回收：仅当 Key 不在索引中，且没有 writer、readRefs、pendingBodies、在途物理删除、retired ledger、bodyRetry 或 trashRetry 引用时才移除 `generations[key]`；活跃 Key 永不被淘汰，避免旧 writer 在失效/替换后提交（无 ABA）。回收按批次触发，不做无条件删除或固定大小/LRU 淘汰。

## 9. MISS singleflight

```text
leader:
  register flight(key, generation)
  origin.RoundTrip
  return tee Body
  on EOF + valid -> commit -> close(done)
  on error/abort -> close(done, failed)

waiter:
  select done -> open committed object
  select ctx.Done -> cancel
```

- 只有通过请求准入的 key 才进入 flight。
- 等待者上限为内部常量 `defaultMaxFlightWaiters=256`；超过上限直接 bypass 回源，**不返回 503**；等待者最多阻塞 `flightWaitCap=30s`，超时同样自行回源。
- leader 响应不可缓存/失败/未提交时，等待者各自回源；不共享身份相关结果、不复用 leader Body。
- 不实现周期 refresh/PROBE（T8/T9 已 `Abandoned`）；当前无后台刷新任务。

## 10. 再验证

- 范围：仅 GET，仅过期或要求再验证的现存 200/203 对象；204 不参与条件再验证；validator 优先 ETag，其次 Last-Modified，都不可用则按普通 MISS 处理。
- 请求构造：从原始 ingress 请求快照重建，不复用被 `RoundTrip` 修改的请求，保留原 Context；无条件回退最多执行一次并清除 `If-None-Match`/`If-Modified-Since`/`If-Match`/`If-Unmodified-Since`/`If-Range`。
- 客户端条件请求（`If-None-Match`、`If-Modified-Since`、`If-Match`、`If-Unmodified-Since`）读写全旁路；`Range`/`If-Range` 沿用请求准入旁路。
- 源站 304 是内部验证响应，不直接返回客户端：保留旧 Body，合并允许字段，重新执行准入/Vary/freshness/完整性/响应头过滤并刷新新鲜度；客户端收到原缓存对象对应的正常 200/203 响应及 Body。
- 304 合并：复制旧 Body 同时计算长度与 SHA-256，必须与旧 metadata 一致，失败按损坏旧对象逻辑退休；`Content-Length` 使用旧 Body 长度，`Age` 重新计算；`Set-Cookie` 仅用于本次最终响应且不进入共享 metadata；hop-by-hop 与 `Connection` 动态声明字段继续过滤；非 AE 的 `Vary` 变化按逻辑退休处理，不创建新 variant。
- 200/203：完整接收并重新准入；符合准入且 Body 完整时以 expected-generation lease 原子替换；HTTP 响应本身不符合准入、Body 不完整或传输不完整时逻辑退休旧对象。
- 404/410：立即逻辑注销旧对象（退出可服务集合），不做负缓存，不采用 D9 两次确认。
- 5xx/超时/连接错误：保留旧对象，不删除、不覆盖；不向客户端提供 stale（stale 属 T8），不得当作内容变化。
- 并发与失败语义见 §8.4 及 `docs/review/t7-implementation-plan.md`；metadata 删除 I/O 独立锁测试已由 `cache/t7_lock_test.go` 关闭；T7 已通过 2026-12-17 最终独立复审（`Accepted`），阶段 7 TDD 红灯证据缺失仅作为过程偏差（P3）留档。

## 11. Grace、Keep、stale-on-error

- Grace：过期后允许返回 stale 的窗口；不延长新鲜度。
- Keep：过期后保留对象用于验证；不代表可返回。
- stale-on-error 仅用于连接错误、超时、502/503/504；500 可配置；401/403/404/410 永不 stale。
- stale 年龄受 `max_stale` 限制。
- 源站错误响应不得写成正常对象。
- 实现状态：同步条件再验证（T7）已实现并 `Accepted`（2026-12-17 最终独立复审）；Grace / Keep / stale-on-error 属 T8，已于 2026-12-17 标记 `Abandoned`（`grace` 仅解析/meta，`keep` 用于保留/淘汰，不提供 stale 响应）。

## 12. 无 Validator 主动探测（Abandoned，2026-12-17；原 Deferred from v1）

> 不实现周期性主动探测、EDF 调度或 15--60 分钟变化发现目标；该能力已 `Abandoned`，不再计划实现。无 Validator 对象在 TTL 过期后由正常请求重新回源；这不能提前发现新鲜期内的同长度内容变化。

- 只用 GET 流式读取 + SHA-256；不依赖 HEAD。
- 下载受 `max_download_bytes` 限制；超限中止，不提交部分结果。
- 相同：更新 `last_probe_at`/`next_probe_at`，不重写 Body。
- 不同：以 Generation CAS 提交新 Body。
- 404/410：确认后失效。
- 5xx/超时/DNS/连接失败：保留旧对象，增加失败计数并退避。

### 12.1 EDF 调度

- 最小堆按 `next_probe_at`；同 deadline 用 key 哈希打散。
- 启动扫描元数据重建堆。
- 全局并发信号量 + 速率令牌桶 + 字节令牌桶。
- 队列有上限；满时延后，由扫描器重新发现。
- 预算：`required_rate = eligible / max_interval`；不足则置 `probe_sla_at_risk=1` 并告警。

### 12.2 Generation CAS

- 任务启动记录 g；提交前校验当前 generation 与 lease。
- 成功提交 g+1。
- PURGE/刷新/新请求使旧 lease 失效。
- 延迟旧探测不得覆盖新结果。

## 13. 配置热更新

- 远程配置更新会重建 `httpService`、`transport`、`Proxy`。
- 引擎不持有旧 origin。
- 若未来实现 PROBE，执行时通过 `Orchestrator.ResolveHTTPOrigin(host, path)` 获取当前 origin（T9 deferred，v1 不接线）。
- 缓存配置只来自本地，不接受远程下发。

## 14. 管理、指标、日志

- Admin/PURGE/BAN、完整 Prometheus 指标与旧 `X-Cache` 已 `Abandoned`：当前不启动 admin listener、不注册缓存指标；显式 `admin.enabled=true` / `metrics=true` / `x_cache_header=true` 会按 D55 禁用 Cache。
- 现行可观测性为 D58：`X-Cloudflared-Cache` 三态诊断头（默认开启）与结构化日志（DEBUG/INFO/WARN）；字段固定，不记录 Body、Cookie、Authorization、完整 query、路径或 token。
- `metrics` 默认 `true` 不触发降级但也不产生指标；不能据此宣称已有指标运行时。

## 15. 关闭与恢复

- 生命周期：`SetupWithSources` 创建 Engine，缓存启用时 `Engine.Open(ctx)` 恢复索引并进入 Ready；当前不启动后台刷新/探测任务或 admin（PROBE/Admin 已 `Abandoned`）。
- `Engine.Close(ctx)`（生产由 orchestrator/启动失败路径以 10s 有界 context 调用；sampler 无 deadline 时有 5s 上限）：停止新请求进入缓存 → 停止接受新的维护工作并等待在途写入/清理排空 → 清理临时文件；recover/maintain/lifecycle 的锁等待使用可取消的 channel 门控并受 ctx deadline 约束，超时返回错误并禁用 Store（下次启动恢复接管）。已进入阻塞文件系统 syscall 的调用无法被 ctx 强制中断，但其退出后被关闭守卫阻止继续修改 Store 状态。
- 退休/清理关闭语义：等待正在执行的 writer、metadata 退休操作与物理清理操作退出；不等待已进入 retry 队列、等待下一轮 maintenance 的任务；shutdown 后不启动新清理，不得将未完成清理记为成功；未完成 ledger、文件与占用由重启后的 orphan recovery 接管。
- 初始化/恢复失败：禁用缓存，记录错误，Tunnel 继续；重启恢复清理 retired/orphan Body 失败时 Store 不 Ready。
- 重启：过期对象恢复为 stale，不直接标 Fresh。

## 16. 上游补丁边界

允许修改（通过 `patches/`，组装时应用）：

- `cache/**`（自有，直接复制进模块）
- `proxy/proxy.go`（一个字段 + 一个调用点）
- `config/configuration.go`（一个字段）
- `orchestration/config.go`、`orchestrator.go`（engine 传递 + resolver）
- `cmd/cloudflared/tunnel/*`（创建/启动/关闭）

不允许修改：

- `connection/**`
- `ingress/**`
- `cfio/**`、`stream/**`、`websocket/**`
- Tunnel/QUIC/TLS 核心

详见 `upstream-maintenance.md`。

## 17. 主要失败模式

| 失败 | 行为 |
| --- | --- |
| origin 超时/连接错误 | 按 stale 策略；否则透传错误 |
| 响应不可缓存 | 原样透传，不写盘 |
| 磁盘满 | 停止写入，读取继续；旧对象不损坏 |
| 元数据损坏 | 隔离/删除该对象，不崩溃 |
| 客户端断开 | tee 中止，不提交 |
| 探测超时（PROBE 未来增强） | lease 释放，退避，不删除旧对象 |
| 配置热更新 | 新请求用新 origin；若未来启用 PROBE，探测通过 resolver 取当前 origin |
| 进程崩溃 | 启动清理临时文件/孤儿 Body，不命中半成品 |
