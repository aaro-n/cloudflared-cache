# 实现计划：cloudflared-cache

> 本文是任务/阶段计划。需求基线、决策、架构、配置、测试、运维、上游维护的权威细节分别在 `requirements.md`、`decisions.md`、`architecture.md`、`config-reference.md`、`testing.md`、`operations.md`、`upstream-maintenance.md`；第 23 节是执行准备手册，独立排期和 MVP 范围见 [`schedule.md`](schedule.md)。
> 核心定位：**静态文件 / 指定目录缓存**。参考 nginx `proxy_cache`、Varnish、ATS、Souin、Trickster 等实现，以 cloudflared 的 RoundTripper、ingress、配置和生命周期为准，不追求 nginx 兼容。未匹配规则默认旁路；无 Validator 探测（PROBE）已标记 `Abandoned`，不再计划实现。详见 `static-cache.md`。
> 上游勘察见 `phase0-recon.md`。
> 原则：缓存默认关闭；关闭时完全走原路径；所有缓存代码放在独立 `cache/` 包；对上游只做最小接线。
> 路径约定：本文中 `cache/...` 指本仓库根的自有包；组装时复制进上游模块，成为 `github.com/cloudflare/cloudflared/cache`。上游文件路径相对 `.build/<tag>/` 组装目录，只能通过 `patches/` 修改（D40）。
>
> **范围收敛（2026-12-17；状态更新 2026-12-25）：** 当前功能状态、证据与 0.1.0 阻断以 `docs/feature-status.md` 为准。本文中尚未实现的计划产品功能（T8/T9/T10/T14/T15、D30、ACC-2B-4、ACC-2C/ACC-2D、SBOM/cosign/SLSA、多架构等）已标记 **Abandoned**，不再计划实施；真实 GitHub Actions、GHCR 镜像构建/推送/Digest、Candidate → Promote → Immutable Release 已于 2026-12-23 完成首次 `v0.1.0` 远程验证，统一 pipeline 于 2026-12-24 完成远程验证（D63 于 2026-12-25 修正 latest 仅经审批 Release 流程更新，移除 `publish-latest`/`mode=latest`）；仍为 **Pending** 的是 T11 完整 v1 强化/性能、T13 最小真实环境验证、D58 VPS 验证与漏洞扫描（不标 Abandoned）。E-002/E-003 外部采样执行不在 0.1.0 范围且非交付阻断；PD-02/PD-04 保持 `Accepted + evidence_status=needed` 历史事实。相关章节仅保留历史设计参考。

## 1. 总体架构

```text
Edge
  |
  v
connection/http2.go / quic_connection.go
  |
  v
proxy.Proxy.ProxyHTTP
  |
  v
proxy.proxyHTTPRequest
  |  (设置 websocket / Connection / UA)
  v
cache.Engine.RoundTrip(req, origin)   <-- 新增：唯一缓存接入点
  |         |
  |         +-- BYPASS -------------------------> origin.RoundTrip(req)
  |         |
  |         +-- HIT / STALE --------------------> 返回磁盘 Body + 元数据
  |         |
  |         +-- MISS / REVALIDATE --------------> origin.RoundTrip(req)
  |                                                |
  |                                                +-- 可缓存 -> tee 落盘 + 原子提交
  |                                                +-- 不可缓存 -> 原样透传
  v
ingress.httpService.RoundTrip
  |
  v
http.Transport -> GoToSocial
```

关键点：

- `cache.Engine` 是进程级单例，生命周期独立于 `Proxy` 和 `Ingress`。
- 缓存层拿到的 `origin` 是未包裹的 `ingress.HTTPOriginProxy`，后台探测/刷新直接调用它，不会递归进入缓存。
- 只有 `proxyHTTPRequest` 里那一行 `httpService.RoundTrip(...)` 改为调用 `Engine.RoundTrip`。
- WebSocket 头在进入引擎前已经设置，因此引擎可以可靠地判断 Upgrade 并旁路。

## 2. 内部接口

```go
package cache

type Origin interface {
    RoundTrip(*http.Request) (*http.Response, error)
}

type Engine struct {
    cfg      Config
    store    *Store
    index    *Index
    flights  *FlightGroup
    scheduler *ProbeScheduler
    resolve  func(host, path string) (Origin, bool) // 由 Orchestrator 注入
    metrics  *Metrics
    log      zerolog.Logger
}

// 唯一入口。origin 永远是不带缓存的原始 RoundTripper。
func (e *Engine) RoundTrip(req *http.Request, origin Origin) (*http.Response, error)
```

`resolve` 只在后台任务中使用，用于在配置热更新后取得当前 origin：

```go
func (o *Orchestrator) ResolveHTTPOrigin(host, path string) (ingress.HTTPOriginProxy, bool) {
    o.lock.RLock()
    defer o.lock.RUnlock()
    if o.config == nil || o.config.Ingress == nil {
        return nil, false
    }
    rule, _ := o.config.Ingress.FindMatchingRule(host, path)
    p, ok := rule.Service.(ingress.HTTPOriginProxy)
    return p, ok
}
```

## 3. 配置

### 3.1 载体

对话中明确要求 Docker 单容器、环境变量驱动，因此最终支持三种来源：

1. **环境变量 + JSON 规则**（Docker 默认，推荐）
   - `TUNNEL_CACHE_ENABLED`
   - `TUNNEL_CACHE_DISK_PATH`
   - `TUNNEL_CACHE_MAX_SIZE`
   - `TUNNEL_CACHE_RULES`（JSON 数组，见第 18 节）
2. **独立缓存配置文件** `--cache-config <path>` 或 `CLOUDFLARED_CACHE_CONFIG`（便于复杂规则和版本管理）
3. **主配置顶层 `cache:` 段**（兼容已有 cloudflared config.yml）

来源语义分两层（D56 / CFG-006）：

- **文件选择**（只决定独立文件路径，不提供字段值）：`--cache-config`（非空）> `CLOUDFLARED_CACHE_CONFIG`（非空）> 不加载独立缓存文件。`--cache-config ""` 视为未设置；选中文件读取/解析失败按 D55 降级，不回退另一选择器。
- **字段合并**（低到高）：内置默认值 → 主配置 `cache:` 段 → 独立缓存文件 → `TUNNEL_CACHE_*`。

D43 的 CLI 字段层保留（CLI → env → 独立文件 → 主配置 → 默认），但当前没有逐字段 cache CLI flag，该层为空；`--cache-config` 不是字段层。rules 整体替换，显式空列表清空。

注意：纯 token 运行的部署通常没有 config.yml，所以环境变量/独立文件是主路径，不能只依赖主配置。

缓存配置只来自本地，**绝不接受远程配置下发**，避免云端配置改变本地缓存安全策略。

### 3.2 Go 结构（`cache` 包内定义）

```go
package cache
type Config struct {
    Enabled           bool       `yaml:"enabled"`
    Directory         string     `yaml:"directory"`
    MaxSize           ByteSize   `yaml:"max_size"`
    MaxObjectSize     ByteSize   `yaml:"max_object_size"`
    MemoryIndexBudget ByteSize   `yaml:"memory_index_budget"`

    Durability string `yaml:"durability"` // none|meta|full，默认 meta

    Defaults CacheDefaults `yaml:"defaults"`
    Rules    []CacheRule   `yaml:"rules"`
    Probe    ProbeConfig   `yaml:"probe"`
    Stale    StaleConfig   `yaml:"stale"`
    Admin    AdminConfig   `yaml:"admin"`

    Observability ObservabilityConfig `yaml:"observability"`
}

type CacheDefaults struct {
    TTL   Duration `yaml:"ttl"`
    Grace Duration `yaml:"grace"`
    Keep  Duration `yaml:"keep"`
}

type CacheRule struct {
    Name  string      `yaml:"name"`
    Match MatchConfig `yaml:"match"`
    Cache RulePolicy  `yaml:"cache"`
}

type MatchConfig struct {
    Hosts          []string          `yaml:"hosts"`
    PathPrefixes   []string          `yaml:"path_prefixes"`
    Paths          []string          `yaml:"paths"`
    Methods        []string          `yaml:"methods"`
    RequestHeaders map[string]string `yaml:"request_headers"`
}

type RulePolicy struct {
    Enabled     *bool    `yaml:"enabled"`
    TTL         Duration `yaml:"ttl"`
    Grace       Duration `yaml:"grace"`
    Keep        Duration `yaml:"keep"`
    AllowCookie bool     `yaml:"allow_cookie_public"` // 默认 false；见决策 D12
    Probe       ProbeRule `yaml:"probe"`
}

type ProbeConfig struct {
    Enabled            bool     `yaml:"enabled"`
    Scheduler          string   `yaml:"scheduler"` // edf
    ScanInterval       Duration `yaml:"scan_interval"`
    MinInterval        Duration `yaml:"min_interval"`
    MaxInterval        Duration `yaml:"max_interval"`
    Concurrency        int      `yaml:"concurrency"`
    RatePerMinute      int      `yaml:"rate"` // 解析 "2/min" 或整数
    Timeout            Duration `yaml:"timeout"`
    MaxDownloadBytes   ByteSize `yaml:"max_download_bytes"`
    FailureBackoffMin  Duration `yaml:"failure_backoff_min"`
    FailureBackoffMax  Duration `yaml:"failure_backoff_max"`
}
```

自定义类型：

- `Duration`：支持 YAML 字符串 `1h`/`30m`，零值有明确语义。
- `ByteSize`：支持 `2GiB`/`64MiB`/`1024`（字节）。

### 3.3 校验规则（启动时）

| 条件 | 行为 |
| --- | --- |
| `enabled=false` | **保留 Engine 以支持 sampler**；不缓存；不注册指标；不启动 admin/scheduler |
| `probe.enabled=true` 且 `cache.enabled=false` | 校验错误优先（D1）：Warn `reason=config_invalid`；禁用 Cache（D55） |
| `min_interval > max_interval` | Warn `reason=config_invalid`；禁用 Cache（D55） |
| `max_object_size > max_size` | Warn `reason=config_invalid`；禁用 Cache（D55） |
| 负数/不允许的零值 | Warn `reason=config_invalid`；禁用 Cache，指出字段名（D55） |
| `admin.listen` 非 loopback 且无 token | Warn `reason=config_invalid/config_unsupported`；禁用 Cache（D55） |
| 缓存目录不可写/恢复失败 | 记录错误，**禁用缓存**，Tunnel 继续运行（LIFE-002） |
| 未知 YAML 字段 | 解析器仍严格报错；集成层 Warn `reason=config_invalid`；禁用 Cache（D55） |

## 4. 缓存键与变体

### 4.1 基础键

```text
baseKey = SHA-256(
  "v2\n" +
  lowercaseHost + "\n" +
  normalizedPort + "\n" +
  keySchemeToken + "\n" +
  escapedPath + "\n" +
  rawQuery
)
```

规则：

- `host` 取 `req.Host`（去掉端口），统一小写；`req.Host` 为空（常见于客户端形态 / absolute-form URL）时回退 `req.URL.Host`；IPv6 用 `net.SplitHostPort` 正确处理。DNS 名去掉末尾根点；IP 字面量使用 `net.ParseIP(...).String()` 的规范形式，避免尾点或 IPv6 展开形式绕过规则或碎片化 key。
- 端口：D50 使用独立命名空间常量 `keyDefaultPort = "443"`，不从请求协议推导；无端口与 `:443` 归一，`:80`/`:8080` 等保留。显式端口先按十进制规范化（例如 `080` → `80`）；非法端口、空端口、未加方括号的 IPv6 authority 一律 BYPASS。规则匹配的 `effectivePort` 同样使用 443。
- scheme（D50）：
  - Base Key 使用固定命名空间 token `keySchemeToken = "https"`，不读取 `X-Forwarded-Proto` 或 `req.URL.Scheme` 决定身份；
  - `URL.Scheme` 仅做有效性检查：空值允许（QUIC 相对目标）；非空须大小写不敏感等于 `http`/`https`；其他非空值（含前后空白）一律 BYPASS；不做空白裁剪；
  - `X-Forwarded-Proto` 不参与准入/Key/Vary，任何值都不再触发旁路；仍按原代理行为原样转发；
  - 假设同一 host/path 的 origin 内容不依赖 eyeball http/https；需要 scheme 区分的部署禁用该 host 缓存或使用不同 hostname。
- `escapedPath` 取 `req.URL.EscapedPath()`；为空时用 `/`；不以 `/` 开头的目标（如 `OPTIONS *`）或 opaque URL 一律 BYPASS。
- `rawQuery` 保持原样，不排序、不删除、不解析。
- Fragment 不参与（本来也不会出现在 HTTP 请求中）。
- 诊断信息中保存 `host`、`path`、`query_hash`，**不保存原始 query 值**。日志中的 `cache_key_hash` 使用规范化 base key，而不是 method|host|path 诊断式哈希。

### 4.2 隐式变体

即使 origin 没有声明，也要把以下请求头纳入变体：

- `Accept-Encoding` 按 D13 隐式参与 variant；具体使用客户端值、Transport 自动补入的值还是安全旁路，由 Proposed D42 的行为测试和维护者确认决定。

不要假设原始请求头直接等于源站实际收到的头，也不要假设所有无该头响应都会变成 `ContentLength=-1`。锁定上游 Transport 的配置和透明解压语义见 D42/`phase0-recon.md`；仅把入口头加入 key 尚不足以证明表示一致。

### 4.3 `Vary`

- 解析响应 `Vary`，头名大小写不敏感。
- `Vary: *` → 不缓存。
- 变体值：

```text
variantHash = SHA-256(
  sort(varyNames) 中每个 name + "=" +
  规范化后的请求头值（多值用 "," 连接，缺失用空标记）
)
```

- 变体预算（8 KiB，维护者 2026-12-08 冻结）：

  ```text
  variant_size = sum(
    len(lowercase_header_name)
    + 1
    + len(normalized_value)
  )
  ```

  单位为 UTF-8 字节：隐式 `Accept-Encoding` 与显式 `Vary` 请求头都计入；header name、`=`、多值之间的 `,` 计入；缺失字段按 `name=` 空值计入；重复的 `Accept-Encoding` 维度只计一次；值使用实际参与变体 Key 的规范化表示，不使用原始头值；不计 HTTP framing 字节。

  超过 8192 字节 → 不缓存（BYPASS），且不影响原始请求转发。

  实现时机：P3 按 `L_AE = len("accept-encoding") + 1 + len(normalizedAE) = 15 + 1 + len(normalizedAE)` 计算，`L_AE > 8192` 时提前 BYPASS，不把原始输入字节数当作规范化长度；完整 Vary 预算（去重、排序、隐式 AE 合并）在 T2 统一实现。

- 元数据保存实际参与变体的名称和值，便于诊断；日志中不输出值。

最终对象键：`baseKey || variantHash`。

## 5. 请求/响应准入

### 5.1 请求

按顺序检查，任一不满足即 BYPASS：

1. `cache.enabled`。
2. 方法为 `GET` 或 `HEAD`。
3. URL 不含 userinfo（`req.URL.User == nil`）；含凭据的 absolute-form 一律 BYPASS。
4. EscapedPath 不含 dot-segment（`.`/`..`）或百分号编码的 `.`/`/`/`\`（`%2e`/`%2f`/`%5c`）；这些形状可能被源站按不同规则归一化，一律 BYPASS 而不重写路径。
5. 没有 `Upgrade`/`Connection: upgrade`（`Connection: keep-alive` 不旁路）。
6. 没有 `Range`、`If-Range`。
7. 默认没有 `Authorization`。
8. 默认没有 `Cookie`（`allow_cookie_public` 规则的例外见 D12；v1 未实现，身份头始终旁路）。
9. 默认没有 `Signature` 请求头。
10. 请求 `Cache-Control` 不含 `no-store`；字段语法无法安全解析时也 BYPASS（AR-06）。
11. GET/HEAD 不携带 Body：`ContentLength != 0`（含 `-1` 未知长度）或存在 `TransferEncoding` 即 BYPASS（AR-15）。不得通过读取 `req.Body` 判断，HTTP/2 服务端始终安装非 `NoBody` 的 body wrapper。
12. `Accept-Encoding` 按 D42：缺失或空值 BYPASS；必须恰好一个字段值且能由 P3 解析器规范化；多值、重复/冲突 token、非法语法或超出 8192 字节预算一律 BYPASS。解析结果保留给 T2b/T3 的变体 Key。
13. 匹配到缓存规则（第一条命中生效），且规则 `enabled`。
14. 请求大小/头大小在入口/Transport 限制内；v1 不新增独立数值上限（尚未有获批的配置字段）。

规则匹配语义（T2 实现，D44）：

- Host：大小写不敏感；规则带端口时与请求的有效端口比较：无端口请求的有效端口为固定 `keyDefaultPort = "443"`（D50，不由请求协议推导）；规则 `host:80` 只匹配显式 `:80`，无端口规则只比较 host。
- 路径：使用 `EscapedPath`；`path_prefixes` 按边界匹配（`/media` 不匹配 `/mediator`），`paths` 精确匹配。
- `extensions` 只能作为附加过滤；规则没有路径条件时永远不匹配（配置层也拒绝该形状）。
- `request_headers`：所有条件必须命中；缺失头不命中；值按 OWS 裁剪后做大小写不敏感精确比较；同一头有多个字段值时，所有值都必须等于期望值，否则不命中。非法头名或大小写不敏感的重复条件在启动时失败（CFG-005）。
- 被禁用（`enabled: false`）的第一条匹配规则仍然终止扫描并 BYPASS，防止后续规则静默覆盖显式旁路。

### 5.2 响应

只有同时满足才允许写入：

- 状态码在 `{200, 203, 204}`（第一版；见 D10）。
- 没有 `Set-Cookie`。
- `Cache-Control` 不含 `no-store`、`private`。
- `Vary` 不含 `*`。
- `ContentLength >= 0` 且 `<= max_object_size`（204 除外，长度 0）。
- 没有 `Trailer` 头或非空 `resp.Trailer`。
- `Content-Type` 不是 `text/event-stream`。
- 不是 `206`。
- 请求不是 HEAD（HEAD 只读不写）。

`no-cache` 允许存储，但每次复用前必须验证。

## 6. 新鲜度

### 6.1 生命周期优先级

```text
s-maxage > max-age > (Expires - Date) > 规则 TTL 回退
```

- `no-store`/`private`：绝对不存储。
- `no-cache`：存储但每次使用前验证。
- `must-revalidate`/`proxy-revalidate`：过期后不得无条件返回 stale。
- `immutable`：在新鲜期内不触发任何验证/刷新。
- 规则 TTL 只在 origin 没有明确新鲜度信息时作为回退，不能覆盖 `no-store`/`private`/`no-cache`。

### 6.2 Age 计算（RFC 9111）

```text
apparent_age          = max(0, response_time - Date)
response_delay        = response_time - request_time
corrected_age_value   = Age + response_delay
corrected_initial_age = max(apparent_age, corrected_age_value)
resident_time         = now - response_time
current_age           = corrected_initial_age + resident_time
```

- 元数据必须保存 `request_time`、`response_time`、origin 的 `Date`/`Age`。
- 返回缓存响应时重新计算 `Age` 并覆盖/设置该头；不得直接复用存储的 `Age`。

### 6.3 状态判定

| 条件 | 行为 |
| --- | --- |
| `current_age < lifetime` 且非 `no-cache` | FRESH，直接返回 |
| 过期，在 Grace 内，且没有 `must-revalidate`/`no-cache` | 返回 stale + 后台刷新 |
| 过期，需要验证 | 同步条件验证 |
| 超出 Keep | 不得返回；可淘汰 |
| `no-cache` | 每次使用前同步验证 |
| `must-revalidate`/`proxy-revalidate` | 过期后不得返回 stale |

## 7. 已确认决策摘要

> 完整决策记录和当前状态见 `decisions.md`。本节只保留执行相关摘要。

| 编号 | 决策 | 当前状态 |
| --- | --- | --- |
| D8 | 探测 SLA：预算允许时尽力覆盖，不承诺故障期间保证 | Accepted |
| D9 | 404/410 连续 2 次确认，间隔至少 `not_found_recheck`（默认 1m） | Accepted |
| D10 | 第一版不缓存 301/308 | Accepted |
| D20 | `/fileserver` 默认关闭；显式 opt-in 后仅匿名请求读写 | Accepted |
| D21 | `Cloudflare-CDN-Cache-Control` 默认关闭，仅显式规则注入 | Accepted |
| D24 | 仅允许规则显式覆盖 GoToSocial `/assets` 的 `no-cache` | Accepted |

其他决策的 Accepted、Proposed、Deferred、Superseded 状态均以 `decisions.md` 为准；当前待确认项为 D34-D36、D42、D43；D44（规则匹配仅限请求阶段）已于 2026-12-06 确认为 Accepted，T2 按此实现。

## 8. 存储设计

### 8.1 目录布局

```text
<root>/v1/
  bodies/<key[0:2]>/<key[2:4]>/<key>/<generation>.body
  meta/<key[0:2]>/<key[2:4]>/<key>.json
  tmp/<random>.body
  tmp/<random>.meta
  trash/<random>
```

- Body 路径按 key 分片，避免单目录文件过多。
- 每个 generation 一个独立 Body 文件：并发读取时旧文件不会被新写入覆盖，淘汰可以等引用释放后再删除。
- 不做跨 key 的内容去重，换取更简单的引用和原子替换语义。

### 8.2 元数据

```json
{
  "schema": 1,
  "key_hex": "...",
  "host": "social.example.com",
  "path": "/fileserver/...",
  "query_hash": "...",
  "variant": {"accept-encoding": "<D42 effective value>"},
  "generation": 7,
  "status": 200,
  "headers": {"Content-Type": ["..."], "Content-Length": ["..."]},
  "body_size": 12345,
  "body_sha256": "...",
  "request_time": "2026-12-05T10:00:00Z",
  "response_time": "2026-12-05T10:00:00.120Z",
  "origin_date": "2026-12-05T09:59:59Z",
  "origin_age": "0",
  "fresh_until": "...",
  "grace_until": "...",
  "keep_until": "...",
  "validators": {"etag": "...", "last_modified": "..."},
  "last_access": "...",
  "access_count": 0,
  "last_probe_at": null,
  "next_probe_at": "...",
  "probe_failures": 0,
  "last_known_hash": "...",
  "cache_control": "max-age=60",
  "vary": ["accept-encoding"]
}
```

示例中的 `accept-encoding` 是 D42 确认后的 Transport-effective 表示，不可直接写入与源站线上值不一致的入口原始头。

元数据中**不保存**请求头中的 `Cookie`/`Authorization`，也不保存原始 query。

### 8.3 原子提交

1. 在 `tmp/` 创建唯一 Body 临时文件。
2. 流式写入，同时计算大小和 SHA-256；超过 `max_object_size` 立即中止。
3. 按 `durability` 配置决定是否 `fsync` Body。
4. `rename` Body 临时文件到最终路径（同文件系统）。
5. 写元数据临时文件，`fsync`（默认行为）。
6. `rename` 元数据到最终路径。
7. 更新内存索引；旧 generation 的 Body 在引用计数归零后删除。

崩溃恢复：

- Body 已提交、元数据未提交 → 启动时清理孤儿 Body。
- 元数据存在、Body 缺失或大小不符 → 删除元数据。
- 元数据 schema 不兼容 → 记录错误；第一版直接隔离/清理该对象，不做复杂迁移。
- 绝不把临时文件当作有效对象。

### 8.4 索引与淘汰

- 内存索引：分片 map（默认 64 片），key 为 `key || variantHash`。
- 每项记录大小、最后访问时间、过期时间、generation、引用计数。
- LRU：优先淘汰已失效、超过 Keep 的对象；再按最后访问时间。
- 打开 Body 时增加租约，Close 时释放；淘汰先移出索引，引用归零后 rename 到 `trash/` 再删除。
- 磁盘剩余空间低于安全阈值时停止写入并记录错误，不影响读取。

## 9. 并发

### 9.1 MISS singleflight

自定义 flight 注册表（不用 `singleflight.Do`，因为需要在 Body 提交完成时唤醒等待者）：

```text
leader:
  1. 注册 flight(key, generation)
  2. 调 origin
  3. 返回 tee Body；读取过程中写临时文件
  4. EOF 且校验通过 -> 原子提交 -> close(done)
  5. 读取错误 / 客户端关闭 -> 中止 -> close(done) 并标记失败

waiter:
  select { case <-flight.done: 打开已提交对象
           case <-ctx.Done(): 返回取消 }
```

- 只有通过请求准入的 key 才进入 flight。
- 如果 leader 的响应最终不可缓存，等待者收到“不可共享”结果后各自回源；不得共享可能含用户身份的数据。
- 等待者数量上限为内部常量 `defaultMaxFlightWaiters=256`，超过后直接回源且**不返回 503**；等待者最多阻塞 `flightWaitCap=30s`，超时同样自行回源（D54）。

### 9.2 刷新/探测互斥

- 每个对象最多一个有效 refresh/probe。
- lease 带超时（默认 `probe.timeout`），到期自动释放。
- 提交时校验 `generation` 和 lease 所有权；PURGE/新请求/其他刷新都会使旧 lease 失效。

## 10. 再验证、Grace 与探测

### 10.1 条件验证

- 仅 GET、仅过期或要求再验证的现存 200/203 对象；204 不参与条件再验证。validator 优先 ETag → `If-None-Match`，其次 Last-Modified → `If-Modified-Since`，均不可用则普通 MISS。
- 请求从原始 ingress 快照重建，保留原 Context；无条件回退最多一次并移除 `If-None-Match`/`If-Modified-Since`/`If-Match`/`If-Unmodified-Since`/`If-Range`。
- 客户端条件请求读写全旁路；源站 304 为内部验证响应，不直接返回客户端。304 保留旧 Body，按白名单合并允许字段并重新准入/刷新新鲜度；客户端收到原缓存对象对应的正常 200/203 状态及 Body。
- 304 复制旧 Body 校验长度与 SHA-256；`Content-Length` 使用旧 Body 长度，`Age` 重算；`Set-Cookie` 仅当前最终响应可见且不进入共享 metadata；非 AE 的 `Vary` 变化逻辑退休旧对象，不创建新 variant、不立即删 Body。
- 200/203 完整接收并重新准入，以 expected-generation lease 原子替换；不可缓存响应、Body 不完整或传输不完整时逻辑退休旧对象；expected lease 获取失败时不退休任何 generation、直接转发已收到的响应。
- 404/410：立即逻辑注销旧对象（D57 方案 A），不做负缓存，不采用 D9 两次确认。
- 5xx/超时/连接错误：保留旧对象，不删除、不覆盖，不向客户端提供 stale（stale 属 T8）；不得当作内容变化。
- 详细失败分支、存储层退休生命周期与实现状态见 `docs/review/t7-implementation-plan.md` 与 `docs/architecture.md` §8.4。

### 10.2 Grace / Keep / 源站错误

- Grace 只影响“是否可以返回 stale”，不延长新鲜度。
- Keep 只影响“是否保留用于验证”，不代表可以继续返回。
- stale-on-error 只对连接错误、超时、502、503、504 生效；500 由配置决定。
- 401/403/404/410 永远不返回 stale。
- stale 最大年龄受 `max_stale` 限制。

### 10.3 无 Validator 探测

- 第一版只用 `GET` 流式读取 + SHA-256，不依赖 HEAD（HEAD 不能证明内容未变）。
- 探测下载超过 `max_download_bytes` 立即中止，不提交任何部分结果。
- 内容相同：只更新 `last_probe_at`/`next_probe_at`，不重写 Body。
- 内容不同：以 Generation CAS 提交新 Body。
- 404/410：按 D9 确认后失效（此项仅指 Deferred PROBE；T7 同步再验证收到 404/410 已按 D57 立即逻辑注销，不做负缓存）。
- 5xx/超时/DNS/连接失败：保留旧对象，增加 `probe_failures` 并退避。

### 10.4 EDF 调度

- 最小堆按 `next_probe_at` 排序；同一 deadline 用 key 哈希打散，避免饥饿。
- 启动时扫描所有可探测对象重建堆。
- 全局并发信号量 + 令牌桶限速 + 探测字节限速同时生效。
- 队列有上限；满时低优先级任务延后，由扫描器重新发现。
- 指标：`cache_probe_queue`、`cache_probe_oldest_deadline_seconds`、`cache_probe_sla_at_risk`。

## 11. 管理、观测与生命周期（Admin/完整指标/PROBE 为历史设计，已 Abandoned）

> 现行实现只有 D58 的三态诊断头 `X-Cloudflared-Cache` 与结构化日志；Admin/PURGE/BAN、完整 Prometheus 指标与 PROBE/EDF 均已 `Abandoned`，显式相关配置按 D55 禁用 Cache。以下 11.1–11.3 保留为历史设计参考。

### 11.1 Admin

- 默认 `enabled=false`。
- 默认只监听 loopback；非 loopback 必须有 token 文件，否则按 D55 禁用 Cache 并 Warn（不阻止 Tunnel 启动）。
- 端点：
  - `GET /cache/status`
  - `GET /cache/objects?limit=...`
  - `POST /cache/purge`
  - `POST /cache/purge-prefix`
  - `POST /cache/purge-host`
  - `POST /cache/ban`
  - `POST /cache/clear`
- Token 使用常量时间比较；不得写入日志。
- PURGE/BAN 递增 generation，旧探测提交会被拒绝。
- PURGE 保留一个短期 tombstone（invalid 元数据），防止在途任务复活对象；后续请求按 MISS 处理。

### 11.2 指标

使用现有 `prometheus/client_golang`，仅在缓存启用时注册：

```text
cache_requests_total{result,reason}
cache_hits_total
cache_misses_total
cache_bypass_total{reason}
cache_objects
cache_bytes
cache_evictions_total{reason}
cache_origin_requests_total{purpose,status}
cache_origin_bytes_total{purpose,direction}
cache_probe_total{result}
cache_probe_duration_seconds
cache_probe_queue
cache_probe_oldest_deadline_seconds
cache_probe_sla_at_risk
cache_refresh_total{result}
cache_storage_errors_total
cache_write_errors_total
```

标签只使用枚举值，禁止 URL、用户 ID、token。

### 11.3 日志

字段固定为：`event`、`cache_key_hash`（前 16 位十六进制）、`host`（可脱敏）、`result`、`reason`、`status`、`duration`、`bytes`、`generation`、`probe_attempt`。

禁止：Body、`Cookie`、`Authorization`、完整 query、签名参数。

### 11.4 生命周期

- `Engine.Open(ctx)`：恢复索引并进入 Ready（当前不启动 scheduler/admin，二者已 `Abandoned`）。
- `Engine.Close(ctx)`：停止新请求进入缓存 → 有界等待在途写入/清理排空（生产调用方传 10s context；sampler 无 deadline 时 5s 上限）→ 清理临时文件。
- 初始化失败：记录明确错误，引擎降级为 disabled，Tunnel 继续（LIFE-002）。
- 关闭后重启可以恢复有效对象；过期/仅保留对象不会作为 fresh 命中（T8 stale serving 已 `Abandoned`）。

## 12. 对上游的最小改动清单

| 文件 | 改动 | 规模 |
| --- | --- | --- |
| `config/configuration.go` | `Configuration` 增加 `Cache *cache.Config` 字段 | +1 行 |
| `cache/config.go`（新） | 缓存配置类型、默认值、`ByteSize`/`Duration` 解析、校验 | 新文件 |
| `cache/`（新） | 键、策略、新鲜度、存储、引擎、探测、admin、指标、日志 | 新包 |
| `proxy/proxy.go` | `Proxy` 增加 `cache *cache.Engine`；构造器增加可选参数；`:221` 改为 `p.roundTrip(httpService, roundTripReq)` | +10 行左右 |
| `orchestration/config.go` | 增加 `Cache *cache.Engine` | +1 行 |
| `orchestration/orchestrator.go` | 保存 engine；`NewOriginProxy` 传入；新增 `ResolveHTTPOrigin` | +15 行 |
| `cmd/cloudflared/tunnel/configuration.go` | 创建引擎、注入 resolver、`go engine.Start(ctx)`、失败降级 | +20 行左右 |
| `cmd/cloudflared/tunnel/cmd.go`（可选） | 如需显式关闭顺序，接入 shutdown | 少量 |

不修改：

- `connection/`（HTTP/2、QUIC、控制流）。
- `ingress/` 的转发语义。
- `cfio/`、`stream/`、`websocket/`。

## 13. 分期任务

每个任务都要求：先写失败测试，再实现；完成后运行 `go test`、`go test -race`（相关包）、`go vet`。

> 当前状态快照（2026-12-12）：配置/引擎骨架、D43 配置层机制（已实现但未接线）、T2（Base Key/规则/请求准入）、T2b（Vary 运行时身份）、T3a（响应准入）、T3b（Freshness/Age）、T3c（响应头过滤与快照）、T3d（Engine 管线接线，纯 passthrough）、D50（固定 scheme 身份）、T4a（存储身份/schema/布局）、T4b（临时文件/原子发布/durability）、T4c（启动扫描/配对校验/索引重建/Ready）、T4d（写租约/generation fencing/读引用）与 T4e（容量/淘汰/trash/MinFreeBytes）、T4f（崩溃注入/综合验证/优雅关闭）均已实现；HIT/MISS 仍关闭。T4 存储设计已由 D52 冻结；T4 完成不等于开放 HIT。`cache/README.md` 曾把“4 个上游接入补丁”称为 T2；这是旧称，不代表本计划的 T2。
>
> 后续状态（2026-12-15）：D43/CFG-006 配置来源接线已实现并验收（T-CFG6-1..7-LG）：`SetupWithSources` 接入主配置 `cache:`、CLI/ env 文件选择、独立文件与 `TUNNEL_CACHE_*` 合并，补齐跨来源 `CFG-004`、派生显式标记与日志脱敏；空文件按 `{}` 处理；`patches/0002-config.patch` 已生成并应用。真实 `ReadConfigFile → Configuration.Cache → SetupWithSources` 与 `prepareTunnelConfig` 端到端集成测试仍待 M0 集成验证；缓存运行时 HIT/MISS 仍关闭。

### T1：配置 + 引擎骨架 + 总开关

- 文件：仓库根 `cache/config.go`、`cache/engine.go`；接入点通过 `patches/0001-proxy.patch`、`patches/0002-config.patch`、`patches/0003-orchestration-config.patch`、`patches/0004-orchestrator.patch`、`patches/0005-tunnel-config.patch`、`patches/0006-tunnel-cmd.patch` 应用（6 个补丁；`patches/0002-config.patch` 用于主配置 `Cache yaml.Node` 字段）。
- 内容：默认关闭；关闭时请求直接走原 origin；环境变量简单目录模式（`TUNNEL_CACHE_HOSTS`/`PATH_PREFIXES`/`PATHS`/`EXTENSIONS`/`TTL`）与 `TUNNEL_CACHE_RULES` JSON 模式；`TUNNEL_CACHE_RULES_FILE`/`CLOUDFLARED_CACHE_CONFIG` 文件模式；配置大小保护（内联 64 KiB、警告 8 KiB、文件 4 MiB、1000 规则）；配置校验；初始化失败降级。
- 测试：关闭状态与原始 RoundTripper 的请求/响应/错误逐字段一致；非法配置按 D55 禁用 Cache 并 Warn；缓存目录不可写时降级；规则来源冲突按 D55 降级；JSON/YAML 文件单独触发加载、文件变更重启生效、10+ 站点配置；内联/文件/规则大小边界按 D55 降级。D43 已 Accepted：按 ConfigLayer 实现并测试字段级覆盖、规则列表整体替换、显式空列表、CLI 显式 flag、null/重复键/大小写拒绝与最终传给 Engine 的 `Config`。配置来源接线与 D55 降级已实现（T-CFG6-1..7-LG）；缓存运行时仍为透传骨架，HIT/MISS 未开放；真实上游启动链路集成测试待补。
- 验收：LIFE-001、LIFE-002、CFG-001～008。CFG-009 仍为可选 Proposed，不计入 T1。

### T2：键 + 规则 + 请求准入（已实现，仍无读写）

- 文件：`cache/key.go`、`cache/matcher.go`、`cache/policy.go`；`rules.go` 保持配置解析职责，未混入运行时匹配。规则匹配只使用请求阶段属性（D44 Accepted）：响应头规则条件不在 v1，响应侧检查归 T3 的响应准入。
- 内容：Base Key 规范化（host/port/scheme/escaped path/raw query）、第一条匹配、请求安全准入、启动期 `request_headers` 校验。`Engine.RoundTrip` 在 enabled 时计算准入决定并记录 reason，但仍透传 origin；没有 lookup/store/HIT。
- 测试：HTTP/2 server-form 与 QUIC absolute-form；Host 大小写/默认与非默认端口/IPv6/DNS 尾点/IP 规范形式；`req.Host` 为空时回退 `req.URL.Host`；query 顺序；fragment；EscapedPath；URL userinfo；dot-segment/编码分隔符；XFP 单值/多值/非法（当前 D16 行为，D50 实现时更新）；Accept-Encoding 缺失/空值/多字段/非法/超预算/规范化结果；Range/Upgrade/Authorization/Cookie/Signature；请求 `no-store`/非法 `Cache-Control`；GET/HEAD 带 Body；规则首条命中；禁用首条规则终止扫描；路径边界 `/media` vs `/mediator`；请求头缺失/相等/不等/多条件/头名大小写/重复多值；YAML 与 JSON `request_headers` 解析一致。
- D50 已实现（提交 `cf55a72`）：XFP/URL.Scheme 不决定身份、URL.Scheme 空值允许、端口 `keyDefaultPort=443` 归一、`baseKeyVersion=v2`；测试规格见 `docs/testing.md` §3.19。
- 验收：CACHE-001/002、RULE-001/002/003、HTTP-001/002。
- 未完成：T2 不产生 HIT，不写盘；`request_headers` 的多值语义采用保守的“所有字段值必须相等”，未来如需逗号列表语义应另立决策；JSON 重复键仍由 `encoding/json` last-wins 处理，属于 T1b/D43 严格化范围；D50 已实现。

### T2b：Vary 运行时身份计算（已实现，无查找/存储）

- 文件：`cache/variant_runtime.go`、`cache/variant_runtime_test.go`；`cache/vary.go` 做最小重构，`cache/engine.go` 只在 origin 返回后为 eligible 请求计算身份。
- 内容：T2 eligible 请求 + P3 规范化 AE + 响应 `Vary` → `variantDecision`；复用 T2a 的 `parseVaryNames`、`variantBudget`、`walkDimensions` 与 8 KiB 预算；处理 `Vary: *`、非法成员、预算超限、缺失/空值/多字段行；不修改请求/响应、不读取 Body、不返回部分 key。
- 接线：result 当前不消费、不记录生产日志、不 lookup/store；T3b/T4 再接消费方。`safeEvaluateResponseVariant` 使用 recover，缓存内部异常不影响代理路径。
- 测试：隐式 AE、显式 AE 去重、不同 AE、不同语言、缺失 vs 空、字段行边界/顺序、`Vary: *`、非法 Vary、预算超限、bypass 请求、nil 输入、对象不变性、Body 不消费、Engine 原样透传。
- 验收：CACHE-002/003 的变体身份部分；D13/D42。
- 未完成：候选索引/查找/上限（T4）、响应准入（T3）、Store/HIT/MISS/singleflight/304；PD-01 已 Accepted B（AE-only），完整 Vary 候选索引不属于 v1；D50 已实现；F-103 仍 Open（T2b 已使响应 `Vary` 解析进入运行时热路径，未新增预算）。

### T3a：响应准入纯函数（已实现，无存储/HIT）

- 文件：`cache/response_admission.go`、`cache/response_admission_test.go`；`cache/cachecontrol.go` 新增 `cacheControlPolicy`/`parseCacheControlPolicy`/`parseDeltaSeconds`，并让 `splitCacheControlDirectives` 保留 directive 的 value/quoted（`parseCacheControl` 行为不变）。
- 内容：对 T2 eligible 请求的 origin 响应做三态判定（`admissible`/`notAdmissible`/`undecidable`）：状态码 200/203/204、Set-Cookie、Cache-Control（`no-store`/`private`/`no-cache`/`public`/delta-seconds/validator）、`Vary: *`/非法 Vary、Content-Encoding、Content-Length、Content-Type、Trailer、HEAD 与 bypass。
- 语义：`no-cache` 可存储但 `revalidate=true`，不等同 `no-store`；任何 `private`（含 qualified）整条不可存储；`public`/`s-maxage` 不能覆盖 `no-store`/`private`；CE 当前任何非空值都 `undecidable`（PD-02 仍 proposed）；HTTP/2 且 `resp.Trailer == nil` 作为候选但 `trailerPending=true`，T5 必须在 Body EOF 后复查；枚举零值为 `undecidable`，配置 `MaxObjectSize <= 0` 对所有状态（含 204）返回 `undecidable`。
- 边界：纯函数，只读 Header/状态；不修改请求/响应/Header/Body，不读取或关闭 Body，不改变状态码；不返回部分可用 Key；不接入 `engine.go`、不读写缓存、不开放 HIT；无生产日志；未新增预算。
- 测试：状态码/Set-Cookie/Cache-Control 多字段行与引号/大小写/冲突/未知 directive/Vary/CE/CL 边界/Content-Type/Trailer/HEAD/bypass/nil 输入/对象与 Body 不变性。
- 复审：`docs/review/t3a-independent-review.md`，无 High；两项 Medium 已修复，Low 已记录或补测。
- 未完成：Freshness/Age/Date/Expires（T3b）、响应头过滤与快照（T3c）、Engine 接线（T3d）、存储/HIT/MISS/304；PD-02、PD-12 仍 `proposed`；PD-01 已 Accepted B；D50 已实现；F-103 仍 Open。

### T3b：Freshness Lifetime 与 Current Age（已实现，无存储/HIT）

- 文件：`cache/freshness.go`、`cache/freshness_test.go`、`cache/freshness_age_test.go`。
- 内容：以显式 `RequestTime`/`ResponseTime`/`Now` 计算 RFC 9111 §4.2.1 freshness lifetime 与 §4.2.3 current age；优先级 `s-maxage > max-age > Expires-Date > RuleTTL > undecidable`；Date 缺失用接收时间，非法/多值 Date 为 undecidable（PD-17 仍 `proposed`）；非法 `Expires` 视为已过期；规则 TTL 只在无显式新鲜度时回退并取整秒。
- Age：缺失为 0；列表取首成员；首个成员非法或为负则忽略整个字段（仍可判 fresh/stale）；溢出饱和到 `2^31`。
- 复用资格：`no-cache` → `revalidate`（`ignore_origin_no_cache` 只清除该要求，不放开 stale）；`must-revalidate`/`proxy-revalidate`/`s-maxage` 过期后 `staleAllowed=false`；`immutable` 不延长 lifetime；`public` 不产生 freshness；不启用启发式。
- 非放宽：`evaluateFreshness` 要求 `admission.candidate()`；`usableWithoutValidation` 再次校验；零值 fail-closed；不修改 admission/响应/Header/Body。
- 测试：lifetime 优先级/边界/多值、Age 公式/列表/非法/负数/溢出、复用 flags、时间异常、非放宽、对象与 Body 不变性。
- 复审：`docs/review/t3b-independent-review.md`，无 High/Medium。
- 未完成：T3c/T3d、存储/HIT/MISS/304；Age/Date 写出留到 T3c/T6；PD-02、PD-12、PD-17 仍 `proposed`；PD-01 已 Accepted B；D50 已实现；F-103 仍 Open。

### T3c：响应头过滤与可缓存快照（已实现，无存储/HIT）

- 文件：`cache/response_headers.go`、`cache/response_snapshot.go`、`cache/response_headers_test.go`、`cache/response_snapshot_test.go`。
- 内容：对 T3a candidate 且 T3b freshness 可判定的响应生成不可变快照；过滤固定/动态 hop-by-hop 与代理专属头；保留未知端到端头；`Set-Cookie`/CE/`Uncompressed`/Trailer 在过滤前拒绝，不能通过删除字段“洗白”。
- 帧格式：检查 `resp.TransferEncoding`、`Transfer-Encoding` 头、HTTP/2/3 连接专属头、未知协议和 CL 头非法/冲突/不一致；204 要求 CL=0 且去 CL/TE；HEAD 不产生快照。
- Trailer：只有实际条目才算 present；HTTP/2 空 non-nil map 为 pending；T5 必须在 Body EOF 后复查；T3c 不把 `nil` 当最终确认。
- 快照：深拷贝并 canonicalize Header；删除 `Age`/`Content-Length`，`bodyLength` 单独保存；`freshness` 原样携带，不再计算；非候选/freshness undecidable 不产生快照。
- 复审：`docs/review/t3c-independent-review.md`，无 High；Medium 已补测，Low 已修复/记录。
- 未完成：T3d（Engine 接线）、存储、HIT/MISS、T5/T6/T7；qualified `no-cache` 字段级剥离、PD-02 CE、PD-17 Date 待后续决策；PD-15 已由 D50 解决（实现待后续里程碑）。

### T3d：Engine 响应管线接线（已实现，纯 passthrough）

- 文件：`cache/engine.go`、`cache/pipeline.go`、`cache/pipeline_test.go`、`cache/pipeline_engine_test.go`、`cache/pipeline_passthrough_test.go`。
- 内容：对 eligible 请求按 T2b → T3a → T3b → T3c 串联，形成内部 `responsePipeline` 候选结果并丢弃；`cacheCandidate` 只表示存储/再验证候选，不是 HIT。
- 接线：`RequestTime` 紧邻 origin 前采样、`ResponseTime` 紧邻 origin 后、`Now` 进入 freshness 前；时钟与管线是内部 seam（生产 `time.Now`/`evaluateResponsePipeline`，测试可注入）；使用 origin 改写前的 ingress 快照。
- 边界：origin error、nil response、resp+err、管线 panic 均原样返回 `resp`/`err`；不读/关/替换 Body，不修改响应字段，不落盘、不 HIT、不新增生产日志，sampler 行为不变。
- 复审：`docs/review/t3d-independent-review.md`，无 High；3 项 Medium（测试）已补，7 项 Low 已修复/记录。
- 未完成：存储与索引（T4）、MISS 写入（T5）、HIT/singleflight（T6）、再验证（T7）；HIT 仍关闭；PD-02/12/17 未决；PD-01 已 Accepted B；D50 已实现。

### T3：响应准入、响应头、Vary 与新鲜度

- 文件：`cache/policy.go`、`cache/response_headers.go`、`cache/freshness.go`、`cache/cachecontrol.go`、`cache/vary.go`。
- 内容：固定响应状态/长度准入；统一过滤 hop-by-hop 及 `Connection` 动态声明的字段；只持久化/回放 end-to-end headers；严格解析 Cache-Control；解析 Vary 并形成变体身份；实现 RFC 9111 Age 与 freshness 优先级。
- 过滤契约：固定/动态 hop-by-hop 字段存在本身不使其他条件合格的响应旁路；这些字段在存储和回放时移除。101 状态不在允许状态集合中、带 Upgrade 的请求按请求准入旁路，含 Trailer 的响应仍按既有规则旁路；普通响应中的 Upgrade 等 hop-by-hop 字段由过滤层移除。
- Cache-Control 不得使用 `strings.Split(value, ",")` 作为解析器；使用有状态 parser 处理 token、quoted-string、转义逗号、重复 directive 和多字段值。语法错误、重复值冲突或无法安全解释的 directive 保守旁路。
- 测试：200/203/204 与 206/3xx/5xx；Set-Cookie/private/no-store；Vary: *、不同语言、缺失/多值请求头；含固定和 `Connection` 动态 hop-by-hop 字段但其他条件可缓存的响应，断言这些字段不落盘/不回放而 end-to-end 字段保留；Trailer/101 仍旁路；Cache-Control 引号/逗号/重复字段/大小写/非法值/未知 directive；Age 表驱动计算；s-maxage/max-age/Expires 优先级；no-cache/must-revalidate/immutable；Date/Age 异常值。
- 验收：CACHE-003/004/005、HTTP-004。Vary、响应头过滤和响应准入必须先于任何缓存 HIT 对外开放，避免错误共享或重放连接专属字段。

### T4：存储（设计已冻结，T4a–T4f 已实现）

- 状态：D52 已冻结存储布局、metadata allowlist、原子发布、none/sync durability、单进程恢复与租约、Linux v1 平台范围。T4a（身份/schema/metadata/layout）、T4b（临时文件/原子发布/durability）、T4c（启动扫描/配对校验/索引重建/Ready）、T4d（写租约/generation fencing/读引用）与 T4e（容量/淘汰/trash/MinFreeBytes）、T4f（崩溃注入/综合验证/优雅关闭）已实现。
- 设计文档：`docs/review/t4-implementation-plan.md`；测试矩阵：`docs/review/t4-test-matrix.md`。
- 已实现文件：`cache/store_schema.go`、`cache/store_layout.go`、`cache/store_fs.go`、`cache/store_index.go`、`cache/store_recover.go`、`cache/store_scan.go`、`cache/store_lease.go`、`cache/store_reader.go`、`cache/store_capacity.go`、`cache/store_evict.go`、`cache/store_disk_linux.go`/`store_disk_other.go`；T4f 新增 `cache/store_lifecycle.go`（`shutdown`）与崩溃/关闭测试 `cache/store_crash_test.go`、`cache/store_lifecycle_test.go`、`cache/store_t4f_scope_test.go`。
- 子阶段：T4a 身份/AE-only Vary 缩减/schema/布局/metadata（已实现）；T4b 原子提交/durability（已实现）；T4c 索引/恢复（已实现）；T4d 租约/generation（已实现）；T4e 容量/淘汰（已实现）；T4f 崩溃注入/race/scope guard（已实现）。
- 测试：D52 布局与 metadata allowlist、原子提交、崩溃点模拟、孤儿/缺失/损坏对象、大小限制、LRU、租约与并发读取、磁盘满、inode 不足。T5–T14 测试不在 T4 冻结范围。
- 验收：STORE-001/002/003/004；T4 完成不等于开放 HIT/MISS。

### T5：MISS tee + 原子写入（已实现并验收，2026-12-12；D53）

- 状态：T5 已验收（2026-12-12）。写路径由 T5b 的生产生命周期（`Engine.Open`/`Close`）驱动，真实部署可自动写入。

- 设计与测试规格：`docs/review/t5-implementation-plan.md`、`docs/review/t5-test-matrix.md`。
- 文件：`cache/engine.go`、新增 `cache/store_stream.go`、`cache/store_staged.go`、`cache/tee.go`、`cache/t5_test.go`、`cache/t5_edge_test.go`。
- 内容：单请求 MISS；响应边转发边写临时 Body；EOF + 长度校验 + Trailer 复查通过后按 D52 原子提交；写失败/中断/超限不提交且不改变客户端响应；`none→none`、`meta/full→sync`；HEAD/204 不写。
- 测试：`t5-test-matrix.md` T5-001..026。
- 验收：HTTP-003/005、STORE-002。HIT 仍关闭；Store 的进程生命周期接入由 T5b 完成。

### T5b：Store 生产生命周期集成（Accepted，独立复审 2026-12-17；P2/P3 非阻断后续项）

- 新增 `cache/engine_store.go`（`Open`/`Close`/`StoreReady`/`openStore`）与 `cache/engine_store_test.go`。
- 补丁：`0005` 在 `prepareTunnelConfig` 调用 `engine.Open(ctx)`（存储类失败只 warning，保持 passthrough）；`0004` 在 `waitToCloseLastProxy` 用 10s 超时调用 `cacheEngine.Close(ctx)` 并暴露 `WaitForShutdown`；`0006` 在 `cmd.go` 把 `WaitForShutdown` 加入进程 `wg`，保证正常退出等待关闭排空完成。
- 测试：`TestEngineOpen*`/`TestEngineClose*`/`TestEngineDoubleOpenIdempotent`；覆盖失败不 attach、超时有界、tmp 清理、重复 Open/Close。
- 验收：LIFE-002/003；启动/Recover 失败与关闭超时下 Tunnel 始终 passthrough；补丁边界通过。

### T6：HIT + MISS singleflight（Accepted，独立复审 2026-12-17；P3 留档）

- 状态：**已冻结（D54，2026-12-12）**；计划 `docs/review/t6-implementation-plan.md` + 测试矩阵 `docs/review/t6-test-matrix.md`；**已实现（2026-12-12）并验收（`Accepted`，2026-12-17 独立复审；P3 留档）**（HIT 仅新鲜对象、HEAD 不读缓存、同 `objectIdentity` singleflight、HIT 重算 Age）。
- 文件：`cache/engine.go`、`cache/index.go`、`cache/hit.go`、`cache/flight.go`。
- 内容：在 T5 的单请求存储路径之上实现对象查找、Fresh HIT 回放和同 Key MISS 合并；flight 仅接收已经通过请求安全准入的 key。
- 测试：第二次请求 HIT 且不调 origin；100 并发同 key 只回源一次；等待者取消/上限；leader 失败或响应不可缓存时等待者各自回源；无身份隔离绕过。
- 验收：CACHE-001、CONC-001、OBS-001、STATIC-002/003。

### T7：条件再验证（Accepted，最终独立复审 2026-12-17；P2/P3 留档）

- 状态：**已实现（2026-12-16）并通过实施后只读审查；FIX-1/2/3 已完成；批次 A/B 修复后于 2026-12-17 最终独立复审通过（`Accepted`）；阶段 7 TDD 红灯证据缺失保留为过程偏差 P3。**
- 设计依据：D57、T7 HTTP Accepted / Frozen 契约与存储层技术裁决；实施与验收记录 `docs/review/t7-implementation-plan.md`；测试映射与证据 `docs/review/t7-test-matrix.md`。
- 文件：新增 `cache/revalidate.go`；修改 `cache/engine.go`、`cache/store_lease.go`、`cache/store_capacity.go`、`cache/store_stream.go`、`cache/store_reader.go`、`cache/store_evict.go`、`cache/store_recover.go`、`cache/store_scope_test.go`；测试 `cache/t7_request_test.go`、`cache/t7_304_test.go`、`cache/t7_error_test.go`、`cache/t7_generation_test.go`。未修改 `cache/store_lifecycle.go`。
- 内容：以已完成的 Vary/变体键为边界，按 ETag/Last-Modified 发条件请求；内部 304 合并白名单允许字段并重新准入，保留旧 Body 并重算 Age；200/203 expected-generation 原子替换或不完整 Body 逻辑退休；404/410 立即逻辑注销且无负缓存；5xx/超时保留旧对象不 stale；客户端条件请求读写全旁路；统一 retired-body ledger 与双 reader 生命周期。
- 测试：`t7-test-matrix.md` 中的 T7 基础测试与 FIX-1/2/3 测试；304 保留 Body 并按白名单合并头；200 替换与 expected-generation 保护；404/410 逻辑注销；5xx/超时保留旧对象；validator 不跨 variant；重启后变体仍命中；动态 hop-by-hop 字段不被重新引入。
- 验收：CACHE-003、FRESH-001、STATIC-003。T7 已于 2026-12-17 最终独立复审通过（`Accepted`）；阶段 7 TDD 红灯证据缺失保留为过程偏差（P3）；metadata 删除 I/O 独立锁测试已由 `docs/review/t7-implementation-plan.md` 记录关闭。PD-02/PD-04 的证据缺口由维护者按 D57 接受并保持 `evidence_status=needed`；E-003 / GTS 304 外部采样执行不在 0.1.0 范围且不作为 0.1.0 交付阻断，缺失证据未取得、不得声称已取得。

### T8：Grace / Keep / 源站错误（Abandoned，2026-12-17）

- 状态：**Abandoned**；未实现、不纳入 0.1.0，不再计划实施；以下为历史设计参考。
- 文件：`cache/stale.go`、`cache/refresh.go`。
- 测试：grace 内 stale-while-refresh；must-revalidate 不返回 stale；keep 边界；503 返回 stale；404/410 不返回 stale；max_stale。
- 验收：STALE-001/002/003。

### T9：主动探测与调度（Abandoned，2026-12-17）

- 状态：**Abandoned**；原 Deferred from v1，未实现、不再计划实施；以下为历史设计参考。
- 这是历史可选增强，不是首个可用版本或发布验收的阻塞项；不再计划启动该任务。
- 适用于显式启用 `/fileserver` 等无 Validator 目录且确实需要 TTL 之外变化检测的场景。当前未实现主动探测，不得声称具备 15--60 分钟变化发现能力。
- 文件：`cache/probe.go`、`cache/scheduler.go`、`cache/backoff.go`。
- 测试：无 validator 同长度内容变化可检测；相同内容不重写；探测绕过缓存；失败退避封顶；EDF 顺序；重启恢复；SLA 风险指标；generation CAS。
- 验收：PROBE-001/002/003/004、CONC-002/003。

### T10：Admin + 指标 + 日志（Admin/PURGE/BAN/完整指标/X-Cache Abandoned；结构化日志与脱敏已实现）

- 状态：**Admin/PURGE/BAN、完整 metrics、X-Cache 运行时能力 Abandoned（2026-12-17）**；未实现、不纳入 0.1.0，不再计划实施；显式相关配置继续按 D55 禁用 Cache + Warn。已实现的结构化日志与脱敏计入 D55/F1 与 CFG-006。
- 文件：`cache/admin.go`、`cache/metrics.go`、`cache/log.go`（仅 `log.go`/`log_redact.go` 的已实现部分存在）。
- 测试：未授权 401/403；精确/前缀/host purge；BAN；在途刷新/PURGE 不能使旧 generation 复活；日志敏感字段扫描；指标低基数。
- 验收：ADMIN-001/002、OBS-001/002/003。

### T11：强化（Pending；质量/性能门禁，非产品功能）

- 状态：**Pending（未执行）**；不是未实现产品功能，不标 Abandoned；已实现的故障注入/race/存储测试证据保留在对应功能下，本节的完整 v1 强化/性能基线作为待执行质量门禁保留。
- 内容：故障注入框架、race、性能基准、上游升级回归脚本、运维文档。
- 验收：规范 6.5 的 10 条发布门槛。

### T12：上游跟踪基础设施（本地脚本已实现；自动同步 PR Abandoned；漏洞扫描与真实发布验证 Pending）

- 状态：本地 `scripts/detect-upstream.sh`、`scripts/assemble.sh`、`scripts/check-patch-boundary.sh`、`scripts/filesize` 已实现；统一 `.github/workflows/pipeline.yml` 已接入（D64）；每日自动上游同步 PR（检测→组装→开 PR）为 **Abandoned**（不属于 0.1.0 产品范围）；真实 GitHub Actions、GHCR 镜像构建/推送/Digest、Candidate → Promote → Immutable Release 已于 2026-12-23 完成首次远程验证，统一 pipeline 于 2026-12-24 完成远程验证（D63/D64 边界修正未远程验证）；漏洞扫描仍为 **Pending**；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）。
- 内容：`scripts/detect-upstream.sh`、`scripts/assemble.sh`、GitHub Actions 每日检测、兼容性报告、补丁应用校验、单文件规模门禁（`scripts/filesize`，扫描 `cache/`、`scripts/`、`.github/`，排除 `.build/`）；`release.yml`：tag 触发组装、交叉编译、`SHA256SUMS`、发布到 GitHub Releases，可选镜像（官方镜像固定 digest + COPY 二进制）。
- 测试：模拟上游新 tag，验证能组装并创建兼容性 PR；补丁应用失败时能停止并保留报告；验证 Release 产物可下载且校验和正确。
- 验收：UPSTREAM-001～012；仓库不保存上游代码，一次组装可复现构建与 GitHub Releases 产物（D40/D41）。

### T13：GoToSocial 预设与端到端验证（真实环境验证 Pending）

- 状态：**真实 GoToSocial 端到端验证（含 `/assets` smoke、`/fileserver` 零读写验证）为 `Pending`（验证证据，不是产品功能，不标 Abandoned；未执行，不得声称已完成）**；GTS 文档保留为参考；是否纳入 0.1.0 发布验收按实际发布要求处理。
- 内容：`/assets` 预设、`/fileserver` 可选预设、`/api` 等路径绕过；用真实 GoToSocial 容器验证响应头、ETag/304、Range、404、S3 302。
- 测试：见 `gotosocial.md` 第 4、5 节。
- 验收：默认配置只缓存 `/assets`；`/fileserver` 未显式开启时不产生任何读写。

### T14：Cloudflare 响应头注入（Abandoned，2026-12-17）

- 状态：**Abandoned**；未实现、不纳入 0.1.0，不再计划实施；显式 `cloudflare_ttl` 配置继续按 D55/PD-07 触发 `config_unsupported`。
- 内容：按规则向可公开缓存的响应注入 `Cloudflare-CDN-Cache-Control`；默认关闭；不覆盖源站同名头。
- 测试：默认关闭时不注入；只对显式规则生效；身份请求、`private`/`no-store`/`Set-Cookie` 不注入；源站已有同名头时不覆盖。
- 验收：CF-001/002、D21。

### T15：规则模型增强（Abandoned，2026-12-17）

- 状态：**Abandoned**；未实现、不纳入 0.1.0，不再计划实施；D34–D36 保留历史决策记录。
- 内容：TTL clamp/status TTL、cache key query/header/cookie 白名单、Vary 策略、本地 rules/validate/reload API。
- 不实现：完整表达式语言、正则、UA/Geo/Bot 匹配。
- 测试：D33-D36、RULE-004、CFG-009。
- 验收：规则顺序、TTL 模式、key 模式、reload 原子性。

### 需求到任务映射

| 任务 | 主要覆盖需求 |
| --- | --- |
| T1 | LIFE-001、LIFE-002、CFG-001～008、D3、D32 |
| T2 | CACHE-001、CACHE-002、RULE-001、RULE-002、RULE-003、HTTP-001、HTTP-002、STATIC-001、STATIC-004 |
| T3 | CACHE-003、CACHE-004、CACHE-005 |
| T4 | STORE-001、STORE-002、STORE-003、STORE-004 |
| T5 | HTTP-003、HTTP-005、STORE-002 |
| T6 | CACHE-001、CONC-001、OBS-001、STATIC-002、STATIC-003 |
| T7 | CACHE-003、FRESH-001、STATIC-003 |
| T8 | STALE-001、STALE-002、STALE-003 |
| T9 | PROBE-001、PROBE-002、PROBE-003、PROBE-004、CONC-002、CONC-003 |
| T10 | ADMIN-001、ADMIN-002、OBS-001、OBS-002、OBS-003 |
| T11 | 发布门槛 1-12、LIFE-003、LIFE-004 |
| T12 | UPSTREAM-001～012 |
| T13 | GTS-001～006 |
| T14 | CF-001、CF-002 |
| T15 | RULE-004、CFG-009、D33-D36 |

## 14. 测试与验证

### 14.1 单元测试

- 键规范化、Vary、Cache-Control、Age、条件请求、304 合并、状态码、Grace/Keep、Generation CAS、EDF、退避、LRU、原子写入恢复、Range/Upgrade 旁路、敏感请求隔离。

### 14.2 集成测试

用 `httptest.Server` 作为可编程源站，并通过一个 `fakeOrigin` 实现 `cache.Origin`，覆盖：

- 200 + ETag / Last-Modified / 无 validator；
- 304；
- 同长度内容变化；
- 404/410/500/503；
- 延迟、连接重置；
- chunked/未知长度、SSE、WebSocket Upgrade；
- Vary、Set-Cookie、Authorization/Cookie。

### 14.3 故障注入

- 写入中进程退出（重开 Store 验证）；
- 磁盘满；
- 文件损坏；
- 元数据版本不兼容；
- 探测超时；
- 探测中 PURGE；
- 两个刷新竞态；
- 队列满；
- 客户端中途断开。

### 14.4 命令

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/assemble.sh 2026.12.0
cd .build/2026.12.0
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test ./proxy/... ./ingress/... ./orchestration/... ./config/...
```

缓存关闭时的上游回归：

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test ./proxy/...
```

## 15. 每个任务的交付模板

```text
任务编号：
目标：
涉及文件：
接口变化：
状态/数据变化：
错误处理：
安全影响：
新增测试：
执行的测试命令：
测试结果：
未完成事项：
与上游 cloudflared 的兼容性影响：
```

完成定义（DoD）：

- 实现符合规范；
- 正常路径、错误路径、并发/取消路径都有测试；
- 日志不泄漏敏感信息；
- 文档更新；
- `go test`、`go test -race`、`go vet` 对相关包通过；
- 变更范围可审查；
- 没有未解释的 TODO 或忽略错误。

## 16. 第一版明确不做

- Range/206 缓存；
- WebSocket / SSE 缓存；
- 301/308 缓存（见 D10）；
- Cookie 请求的公开缓存（见 D12）；
- 多节点一致性；
- 图形管理界面；
- 内容去重；
- 依赖 Redis/数据库/源站 Agent/文件系统监听。

## 17. 对话补充需求对照

| 对话中的要求 | 与规范 v0.1.0 的关系 | 处理 |
| --- | --- | --- |
| 单个组装二进制/单容器，内嵌缓存 | 规范只禁止独立反向代理，未限定容器数 | 采用：一个 cloudflared 二进制，缓存作为 Go package |
| Docker 环境变量驱动，`TUNNEL_CACHE_RULES` | 规范允许环境变量 + 配置文件 | 环境变量作为主路径，YAML 作为兼容/复杂规则 |
| 先服务 GoToSocial，`/assets`、`/fileserver` | 规范是通用缓存层 | 提供 GoToSocial 预设；`/fileserver` 默认关闭 |
| 注入 `Cloudflare-CDN-Cache-Control` | 规范未提及 | 新增可选能力，默认关闭（D21） |
| 128 MB 总内存目标，32 MB 不可行 | 规范只要求资源有界 | 写入资源预算，按有界实现验收 |
| 自动跟踪上游、自动同步 PR | 规范只要求记录上游 commit 和兼容测试 | 新增第 20 节，列为架构要求 |
| MVP 3～7 天、稳定版 2～4 周 | 规范未给日历估算 | 作为排期参考，不作为验收标准 |

## 18. 环境变量与 JSON 规则

### 18.1 环境变量

| 变量 | 作用 |
| --- | --- |
| `TUNNEL_CACHE_ENABLED` | 总开关，默认 `false` |
| `TUNNEL_CACHE_DISK_PATH` | 缓存目录 |
| `TUNNEL_CACHE_MAX_SIZE` | 磁盘上限，例如 `2GiB` |
| `TUNNEL_CACHE_MAX_OBJECT_SIZE` | 单对象上限 |
| `TUNNEL_CACHE_MEMORY_INDEX_BUDGET` | 索引内存预算 |
| `TUNNEL_CACHE_RULES` | JSON 数组规则 |
| `TUNNEL_CACHE_X_CACHE_HEADER` | 是否输出 `X-Cache`，默认 `false` |
| `CLOUDFLARED_CACHE_CONFIG` | 独立 YAML 配置路径 |

### 18.2 JSON 规则

```json
[
  {
    "name": "gts-assets",
    "host": "social.example.com",
    "path_prefix": "/assets/",
    "methods": ["GET", "HEAD"],
    "local_ttl": "5m",
    "grace": "1m",
    "keep": "1h",
    "ignore_origin_no_cache": true
  },
  {
    "name": "gts-media",
    "host": "social.example.com",
    "path_prefix": "/fileserver/",
    "enabled": false
  }
]
```

规则要求：

- 按数组顺序匹配，第一条命中生效；
- `enabled: false` 可以显式关闭某条路径；
- 未匹配任何规则时默认 BYPASS；
- JSON 解析失败、未知字段、非法时长/大小 → 解析器返回错误，集成层按 D55 禁用 Cache 并 Warn；
- 环境变量中的规则只包含主机、路径、TTL 等非敏感配置，不得放入 token。

### 18.3 与 YAML 的映射

环境变量和 YAML 最终映射到同一个内部 `Config` 结构；YAML 支持更复杂的 `request_headers`、`response_headers`、`probe` 等字段。两者冲突时按第 3.1 节优先级处理。

## 19. Cloudflare-CDN-Cache-Control 注入

这是一个与本地缓存独立的可选能力。

启用条件（全部满足）：

1. 规则显式配置 `cloudflare_ttl`；
2. 响应状态属于允许缓存的状态；
3. 响应没有 `Set-Cookie`、`private`、`no-store`；
4. 请求不是带身份信息的请求；
5. 源站响应没有同名的 `Cloudflare-CDN-Cache-Control`（不覆盖源站）。

行为：

- 只在返回给客户端的响应上添加，不修改源站的 `Cache-Control`；
- 不改变本地缓存的 TTL 计算；
- 默认关闭；
- 记录 `cf_cache_control_injected` 指标。

限制（必须写入文档）：

- 该响应头**不能**让 Cloudflare 默认不缓存的 HTML/JSON/无扩展名 URL 自动获得缓存资格；
- 是否能被 Edge 缓存仍要看 Cloudflare 的缓存资格规则；
- 需要通过 `CF-Cache-Status` 实测，不能仅凭响应头声明成功。

## 20. 上游跟踪与维护

### 20.1 架构隔离

- `cache/` 只依赖 Go 标准库、`zerolog`、`prometheus/client_golang`，不 import 任何 cloudflared 包；
- 配置类型定义在 `cache/config.go`；`config/configuration.go` 只增加一个 `Cache *cache.Config` 字段；
- `cache/` 不 import cloudflared 的 `proxy`、`ingress`、`connection`、`orchestration`；
- 接入代码只存在于：
  - `config`：增加 `Cache` 字段并映射配置；
  - `proxy`：一个 RoundTrip 调用点；
  - `orchestration`：传入 engine、提供 origin 解析；
  - `cmd/cloudflared/tunnel`：创建/启动 engine。

### 20.2 补丁白名单

| 路径 | 允许的修改 |
| --- | --- |
| `cache/**` | 完全由本项目维护（复制进模块） |
| `patches/*.patch` | 只允许接入点字段和调用点 |
| `proxy/proxy.go` | 仅允许缓存接入点和字段 |
| `config/configuration.go` | 仅允许增加/删除 `Cache` 字段 |
| `orchestration/orchestrator.go`、`config.go` | 仅允许 engine 传递和 origin 解析 |
| `cmd/cloudflared/tunnel/*` | 仅允许生命周期接入 |
| `connection/**`、`ingress/**`、`cfio/**`、`stream/**`、`websocket/**` | 不允许修改 |
| 其他上游文件 | 不允许修改 |

CI 每次组装都对比相对上游 commit 的 diff；如果改动扩散到白名单之外，直接失败。

### 20.3 自动同步流程

```text
每日定时
  -> git ls-remote --tags 读取上游最新 tag + commit
  -> 与 upstream.lock 比较
  -> 组装到 .build/<tag>：拉取上游 + 复制 cache/ + 应用 patches/
  -> go build ./...
  -> go test ./cache/... ./proxy/... ./ingress/... ./orchestration/... ./config/...
  -> go test -race ./cache/... ./proxy/...
  -> go vet
  -> 代理回归测试（HTTP、WebSocket、TCP）
  -> 白名单 diff 检查
  -> 通过：创建兼容性 PR（更新 upstream.lock），等待人工合并
  -> 失败：保留兼容性报告，不自动合并、不发布
```

分支：

- `main`：通过测试的稳定版本；
- `compat/<upstream-tag>`：自动组装的兼容性 PR 分支；
- 发布使用 tag，不维护长期 `release` 分支。

### 20.4 AI 维护边界

允许：分析上游 diff、修改适配层、补测试、创建 PR。

禁止：删除失败测试、降低安全规则、自动合并未通过测试的 PR、自动发布。

### 20.5 对应要求

UPSTREAM-001～012 全部作为 P0/P1 纳入 T12；其中“自动同步 PR”“自动构建测试”“补丁白名单检查”“失败阻止发布”为 P0。

## 21. 资源预算

由于缓存内嵌在 cloudflared 进程中，预算应按单进程计算。

| 项目 | 目标 |
| --- | --- |
| 总 RSS（cloudflared + cache） | 先按 128 MB 设计 |
| 32 MB 总预算 | 不作为稳定目标 |
| Body 存储 | 磁盘 |
| 索引 | 1～4 MB 起步，受 `memory_index_budget` 限制 |
| 并发探测 | 1 |
| 探测速率 | 2/min 起步，按对象数计算 SLA 风险 |
| 探测带宽 | 全局字节令牌桶 |
| goroutine | 探测 worker 固定数量；请求处理不无界派生 |

需要实测：`docker stats`、pprof heap/goroutine、cgroup 峰值、2 GiB 缓存启动恢复时间。

## 22. 更新后的实施顺序

以下顺序按依赖和风险排序；person-day 与周级排期见 [`schedule.md`](schedule.md)。当前执行就绪度、每步测试命令、失败定位方法和依赖选择见第 23 节。

1. **P0 基线与配置接线**：重复组装/验证锁定上游；补齐 CFG-GATE 和真实启动测试；D43 已 Accepted（字段级覆盖 + rules 替换 + Optional 层），按其实现 ConfigLayer、来源合并与真实启动接线；非法配置按 D55 禁用 Cache + Warn、Tunnel 继续；存储故障同样降级。
2. **D42 AE 语义实现**：D42a 事实调查与 D42b 契约均已完成并 Accepted（2026-12-06）；按 D42b 契约实现 AE 解析、规范化变体 Key（保留 q 值/wildcard）与 ceAcceptable 纯函数，表驱动测试先行，暂不接入磁盘缓存；纯函数与真实 Transport 回归通过后才进 MISS/HIT 路径。缺失/空值、gzip、identity、q=0、多编码及源站不合规响应都要覆盖；禁用自动压缩不属于当前 M0 patch 范围。
3. **T2 键、规则、请求准入**：先固定哪些请求允许进入缓存，默认旁路和用户隔离先于任何读写。
4. **T3 响应准入、响应头、Vary、新鲜度**：在缓存 HIT 可用前处理安全过滤、Cache-Control 解析、变体身份和 RFC freshness。
5. **T4 存储与恢复**：先证明原子提交、崩溃恢复、容量与文件系统边界可靠。
6. **T5 单请求 MISS tee 写入**：流式写入完整对象，确定 Body 所有权和中断语义。
7. **T6 HIT + singleflight**：在单请求读写正确后接入 HIT、并发合并、取消和等待者上限。
8. **T7 条件再验证**：已实现（2026-12-16，含 FIX-1/2/3）ETag/Last-Modified、内部 304 合并并重新准入、200 expected-generation 替换、统一 retired-body ledger 与响应头回放过滤；metadata 删除 I/O 独立锁测试已关闭（`cache/t7_lock_test.go`）；已于 2026-12-17 最终独立复审 `Accepted`（阶段 7 红灯证据偏差保留为 P3）。
9. **T8 Grace/Keep/stale-on-error**：依赖 freshness 和 revalidation 稳定后再开放 stale 行为。
10. **T10/T11 强化**：PURGE/BAN、指标、生命周期、故障注入、race 与资源验证；日志/指标从首个运行时功能起逐步加入，不延后到最后。
11. **T13 GoToSocial 与上游回归**：真实 `/assets` 冒烟；`/fileserver` 继续默认关闭，只有维护者另行确认其风险才测试开启场景。
12. **T14 Cloudflare 响应头**：核心安全和缓存路径稳定后实现并通过 CF-001/002；D21 要求功能纳入 v1 验收，运行时默认仍关闭。

**T9 PROBE 不属于 v1 顺序或发布阻塞项**；只有维护者重新批准范围后才另立计划。T12 的本地组装、文件规模和补丁边界工具已存在；统一 pipeline 与真实 Actions/GHCR/Release 验证已完成（2026-12-23/24）；自动同步 PR 已 `Abandoned`；漏洞扫描仍待完成；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）。不得用里程碑日期取代逐项验收。

## 23. 当前准备度与代码执行手册

> 本节是“开始写具体运行时代码”前的执行基线。每个实现任务仍需先写失败测试、再写最小实现、只读 review、处理 High、更新本文档/测试状态。本文不把目标测试规格写成已经实现。

### 23.1 前提条件与准备度（2026-12-12）

| 项目 | 当前状态 | 证据与影响 |
| --- | --- | --- |
| 上游基线 / Go | 已准备 | D51：cloudflared `2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638` / Go `1.27.4`；本机默认 `go` 为 1.24.4，使用 `GOTOOLCHAIN=go1.27.4` 实际完成构建与测试。 |
| 本地组装与补丁 | 已准备 | `./scripts/assemble.sh 2026.12.0` 成功组装并应用 0001–0006；`.build/` 是临时产物，任何 `cache/` 改动后都要重新组装。 |
| 当前验证基线 | 已准备 | 2026-12-12 在 `2026.12.0` / commit `735442ba...` / Go 1.27.4 上执行 `./scripts/verify.sh 2026.12.0` 通过：文件规模门禁（2 个既有 warning）、组装、补丁边界、`go build ./...`、相关上游包测试、`go test -race ./cache/...`、`go vet ./cache/...` 与二进制构建；另执行 `go test -count=1 ./cache/...` 与 race `-count=1`。上游已知 ICMPv6 用例按仓库规则跳过。详见 `verification.md`。 |
| 配置 / 引擎 | 已实现 | 环境变量、JSON/YAML 解析、校验、ConfigLayer 合并与 `Engine` 骨架均存在；T2/T2b/T3a–T3d 已实现；配置来源接线见下行。 |
| 缓存运行时 | 已实现 | T2、T2b、T3a–T3d、D50、T4a–T4f、T5、T5b、T6 HIT/singleflight、T7 条件再验证、F8、D55/F1 与 D58 均已实现并接入 `Engine.RoundTrip`；其中 T5b/T6/T7/F8/D55-F1/CFG-006 已 `Accepted`，D58 为 `Implemented / VPS Validation Pending`。当前不提供 T8/T9/T10/T14/T15 等 `Abandoned` 能力。 |
| 配置接线 | 已完成（保留 P3 证据边界） | CLI `--cache-config`、主配置 `cache:`、独立文件与环境变量来源已接入 `SetupWithSources`（T-CFG6-1..7-LG）；独立文件空内容按 D43 视为 `{}`。CFG-006/007 已 `Accepted`（2026-12-17）；组装二进制已验证非法主 YAML 与重复 `cache:` fail-fast；`ReadConfigFile → Configuration.Cache → SetupWithSources → prepareTunnelConfig` in-process 端到端测试受 B-4 约束保留为 P3。 |
| 测试替身 | 已实现 | 使用标准 `testing`、临时目录、`fakeOrigin`、可控 `Clock` 与 `StoreFS` 故障点；`cache/` 含单元、集成、崩溃注入与 race 测试；已知 ICMPv6 上游用例按规则 skip。 |
| CI / VCS | 已实现 | 已配置 `origin`，当前分支 `t6-integration`；统一 `.github/workflows/pipeline.yml` 已落地（D64）；真实 GitHub Actions/GHCR/Release 历史记录为已于 2026-12-23 完成首次远程验证（2026-12-25 对账待核实，见 `feature-status.md` §4.2a），统一 pipeline 于 2026-12-24 完成远程验证（D64 边界修正未远程验证）；漏洞扫描仍待完成；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除。 |
| 待维护者确认的范围 | 已关闭/已收敛 | D42（含 D42b）、D43、D44、D50–D62 相关决策已 Accepted；T8/T9/T10/T14/T15、D30 等未实现扩展已 `Abandoned`；E-002/E-003 采样不在 0.1.0 范围且非交付阻断。 |

**结论：** 上游基线、工具链、组装、补丁边界、缓存实现与首次发布链已验证；T4a–T4f、T5、T5b、T6、T7、F8、D55/F1、CFG-006 均已实现/验收，D58 待 VPS 真实环境验证。当前剩余 `Pending` 为 T13 最小真实环境验证、D58 VPS 验证、漏洞扫描与 T11 完整 v1 强化/性能；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）；0.1.0 准入仍为 `Blocked`。

### 23.2 v1 范围冻结与停止条件

代码任务默认遵守以下已 Accepted 范围，不在实现中自行放宽：

- 默认关闭；未匹配规则、不能证明安全的请求/响应一律旁路。关闭时仍调用原始 `Origin.RoundTrip`，不得改变请求对象、错误或响应 Body 所有权。
- 只处理 GET/HEAD；请求带 Cookie、Authorization、Signature、Range/If-Range、Upgrade 时旁路；响应有 Set-Cookie、private/no-store、Vary `*`、不允许状态码、未知长度/过大 Body、Trailer 或 SSE 时不写缓存。
- Host、scheme、escaped path 和原始 query 按 D50/architecture 规范形成键（固定 scheme token、`keyDefaultPort=443`、`baseKeyVersion=v2`）；D13 的 implicit `Accept-Encoding` variant 必须按 D42 已确认的 Transport-effective 语义计算，不能只读取缓存入口的原始请求头；不记录原始 query，不增加 D35 自定义 key 能力。
- 301/308、206、WebSocket、SSE、任意动态 API 不纳入 v1 缓存；`/fileserver` 不作为默认规则。
- PROBE/EDF/周期扫描不是 v1 工作项；配置中存在探测字段不代表运行时已实现。
- Cache 专属配置/规则/Engine/Store 初始化错误按 D55/LIFE-005 一律禁用缓存并 Warn，Tunnel 继续；Cloudflared 自身配置错误仍 fail-fast。
- 任何新增直接依赖、Accepted 决策变更、白名单外上游修改或安全规则例外都是停止条件：先提交依赖评估/ADR 并获得维护者确认，不以实现方便为理由绕过。

### 23.3 逐步实施、测试与退出门槛

| 顺序 | 工作与范围 | 先写的测试 / 验收 | 为什么按此顺序 |
| --- | --- | --- | --- |
| 0. 基线 / 任务规格 | 每个任务写清需求编号、输入/输出、失败行为、文件范围、非目标；检查 lock、Go 版本、组装、patch boundary、file-size。 | `GOTOOLCHAIN=go1.27.4 ./scripts/verify.sh 2026.12.0`；确认组装 commit 与 lock 一致。 | 排除环境和上游漂移，避免把基础设施错误误判成代码缺陷。 |
| 1. 配置接线实现与集成验证（实现已接入，集成测试待补） | T-CFG6-1..7-LG 已接入 CLI `--cache-config` 与主配置 `cache:` 来源并把最终值交给同一 `cache.Config`；后续补真实 `prepareTunnelConfig` 与 `ReadConfigFile → Configuration.Cache → SetupWithSources` 集成测试。 | YAML-only/JSON-file-only 加载；显式 env false；字段未设置、false、零、空和非法值；逐对来源优先级；规则列表不被静默拼接；文件变更重启生效；严格解析错误由集成层按 D55 降级；最终 Engine Config 断言；日志无敏感值；顶层重复 `cache:` 由主配置 fail-fast。 | 来源顺序与合并粒度已定（D43+D56）；实现已接入但真实启动链路证据缺失，避免“解析通过、启动结果不同”的歧义。 |
| 2. D42 Accept-Encoding 设计门 | 用 `.build` 中同包临时测试夹具调用实际 `newHTTPTransport`（测试文件留在忽略目录，不改 tracked upstream/patch），`httptest.Server` 检查 AE Header map 的键存在性和值；M0 首选保留 Transport 并对不确定请求旁路。 | 缺失/显式空值/gzip/identity/`gzip;q=0`/`br, gzip`；源站 gzip 与 identity 响应矩阵，包括 gzip 请求→identity 响应、identity 请求→gzip 响应；Transport 后 Body/headers/`ContentLength`；MISS→HIT 客户端编码接受性；关闭缓存仍原样。 | 使用真实上游构造而非 mock；默认 Transport 无法证明表示一致时，旁路比修改上游或入口请求头更安全。 |
| 3. T2 键、规则和请求准入（已实现，仍无读写） | 建 `key.go`、运行时规则匹配/策略代码；匹配只使用请求阶段属性（D44 Accepted），响应头规则条件不在 v1；D42 未获确认时不实现依赖于猜测的 AE variant 命中；不把 JSON 解析和匹配职责继续堆入单一大文件。 | HTTP/2 server-form 与 QUIC absolute-form；Host 大小写、默认/非默认端口、IPv4/IPv6；原始 query 顺序；EscapedPath；路径边界；第一条匹配；请求头条件各组合及 YAML/JSON 解析一致；未匹配、方法、身份头、Range、Upgrade 各自旁路。 | 这是任何 cache lookup 前的安全边界；先验证“什么不能进入缓存”，再引入持久化或命中。 |
| 3c. D50 固定 scheme 身份（已实现） | `cache/key.go`/`matcher.go`/`policy.go` 已使用固定 token、`keyDefaultPort`、`baseKeyVersion=v2`，XFP 不参与身份；测试已覆盖。 | XFP 缺失/单值/重复/非法/空同键；URL.Scheme 空/http/https 同键、非 http/https 旁路；端口/规则匹配；Header 不变性；版本 v2。 | 在存储/HIT 前固定缓存身份；不开放 HIT。 |
| 3b. T2b Vary 运行时身份（已实现，无查找/存储） | 新增 `variant_runtime.go`；复用 T2a 纯函数，使用 T2 已规范化的 AE；仅读取响应 Vary 计算身份；不新增生产日志；结果暂不消费；Engine 仍透传。 | 无 Vary 隐式 AE；显式 AE 去重；不同 AE/语言；缺失 vs 空；字段行边界/顺序；`Vary: *`/非法/超预算；bypass 不计算；对象与 Body 不被修改；Engine 原样透传；race。 | 先证明变体身份隔离，再进入响应准入；不把身份计算与候选查找/存储混在一起。 |
| 4a. T3a 响应准入纯函数（已实现，无存储/HIT） | 新增 `response_admission.go` 与严格 Cache-Control 策略解析；对 eligible 请求的响应做 admissible/notAdmissible/undecidable 三态判定；不接 Engine、不读 Body、不返回部分 Key。 | 状态码/Set-Cookie/`no-store`/`private`/`no-cache`/`public`/delta/validator；多字段行、引号逗号、转义、未闭合、空元素、冲突重复、未知 directive；Vary `*`/非法；CE 缺失/空/非空；CL 未知/非法/超限/204；Content-Type SSE/非法/多值；Trailer 声明/非 nil/HTTP2 pending/chunked；HEAD/bypass/nil；对象与 Body 不变性。 | 先锁定“什么响应不能存”，且保持 Engine 纯透传；为 T3b/T3c 提供纯函数接口。 |
| 4b. T3b Freshness/Age 纯函数（已实现，无存储/HIT） | 新增 `freshness.go`；以显式时间计算 lifetime/current age；不接 Engine、不读 Body、不发/改 Header。 | `s-maxage`/`max-age`/`Expires`/Date 缺失与非法/多值/max-age=0；RuleTTL 回退与取整；Age 缺失/合法/列表/非法/负数/溢出；`no-cache`/`must-revalidate`/`proxy-revalidate`/`s-maxage`/`immutable`；时间倒序/零值；非候选不放大；对象与 Body 不变。 | 先证明“何时算新鲜”和“过期后能否复用”，再进入响应头过滤与 Engine 接线。 |
| 4c. T3c 响应头过滤与快照（已实现，无存储/HIT） | 新增 `response_headers.go`/`response_snapshot.go`；过滤 hop-by-hop、校验帧格式/Trailer/CL、生成不可变快照；不接 Engine、不读 Body。 | 固定/动态/代理头；`Connection`/`Proxy-Connection`；Set-Cookie/CE/Uncompressed/Trailer 过滤前拒绝；`resp.TransferEncoding`/HTTP2 连接头/CL 一致性；204/HEAD；深拷贝与 Body 不变性。 | 在任何存储/HIT 前固定“哪些头能存、哪些响应表示不能存”。 |
| 4d. T3d Engine 响应管线接线（初始 passthrough 已实现；后续 T5/T6/T7 已接入存储/HIT/再验证） | 新增 `pipeline.go`；在 `engine.go` 串联 T2b→T3a→T3b→T3c；该阶段先证明 panic fail-open 与透传等价，后续阶段已消费管线结果进行写入/HIT/再验证。 | 管线组合/拒绝/候选语义；时间采样位置与次数；origin error/nil resp/resp+err/panic fail-open；ingress 快照；逐字段 passthrough 等价；Body 不读不关；无写入/无 HIT/无新日志；并发 race。 | 串联既有纯函数并证明启用缓存开关后仍与原始代理等价，同时不提前引入存储。 |
| 4. T3 响应准入、响应头、Vary 与 freshness | 加 `response_headers.go`；拆分 hop-by-hop 过滤、Cache-Control parser、Vary 和 Age/freshness；按已确认的 D42 计算有效 AE variant。 | 状态码与禁止头表驱动；动态 `Connection` 字段；Cache-Control quoted-string/重复/非法值；Vary 多值/缺失/`*`；Age/s-maxage/max-age/Expires/Date；200/203/204 及 206/3xx/5xx。 | 在任何响应可被 HIT 前先完成响应安全判断、end-to-end header 过滤和变体隔离。 |
| 5. T4 Store / recovery / index（设计已冻结） | 按 D52 实现 Store API、metadata allowlist、Generation、原子提交、durability、启动恢复与租约；I/O 通过 `StoreFS` seam，时钟通过 `Clock` seam。T4a–T4f 已实现。 | 见 `docs/review/t4-test-matrix.md`：T4a–T4f；D52 布局/metadata、Body 先于元数据、none/sync、写入/rename/fsync/磁盘满 failpoint、进程中断后重开、孤儿 Body、缺 Body 元数据、损坏 JSON/schema、租约与旧对象不损坏。 | 先独立证明磁盘数据不出现半成品，再让 HTTP 请求路径依赖它；故障范围更小、复现更稳定。 |
| 6. T5 单请求 MISS tee | 通过 T4 Store 流式复制 origin Body；只在成功读至 EOF、长度/限制校验通过后提交；客户端中断则 abort。 | 首次请求仍原样流式回源；完整响应写入；中断、读错、超限、长度不符不提交；内存不会随 Body 大小增长；HEAD/204 语义。 | 单请求先明确 Body 消费、关闭和提交责任，再引入并发，不把两个问题混在一个失败里。 |
| 7. T6 HIT + singleflight | 先做已存对象的 freshness HIT/Body replay，再合并同 Key 并发 MISS；限制等待者数并支持取消；不可缓存响应不共享。 | 第二个请求 HIT 且 origin 调用数不增加；100 并发同 Key 只回源一次；等待者取消、上限、leader 错误、不可缓存响应、请求身份旁路。 | 用单请求路径验证数据正确，再测竞态；singleflight 必须在经过安全准入之后，防止 leader 私有结果泄漏。 |
| 8. T7 条件再验证（已实现并 `Accepted`） | 对 ETag/Last-Modified 做条件请求；内部 304 合并受允许的头并重新准入，保留 Body；200 经预期 generation 重新准入后原子替换或不完整 Body 退休；404/410 立即逻辑注销且无负缓存；5xx/保留旧对象不 stale；回放/合并前再次过滤 hop-by-hop headers。 | ETag/Last-Modified 请求头；304 Body 不丢；200 替换与并发 generation 保护；404/410 与 5xx/超时边界；validator 不跨 variant；旧 generation 不能覆盖新结果；Connection 动态字段不被重放；退休 ledger、双 reader 与容量账本。 | 先实现正确的更新路径，再让 stale 策略复用验证结果。 |
| 9. T8 Grace/Keep/refresh | 按 freshness 与 HTTP directive 决定 stale；只为允许的错误使用 stale；刷新任务有界并可取消。 | `fakeClock` 覆盖 Fresh/Grace/Keep 边界；must-revalidate/no-cache；503 与连接错误 stale；401/403/404/410 不 stale；max_stale；refresh 竞争。 | stale 错误可能掩盖源站权限/删除；必须在再验证和错误分类确定后实现。 |
| 10. T10/T11 管理、观测、生命周期 | 实现低基数指标、脱敏结构化日志、受保护 Admin/PURGE/BAN、Stop 有界；PURGE 与在途写入通过 generation/CAS 协调。 | 未授权访问、loopback/token、常量时间验证；精确/前缀/host purge；在途提交不复活；指标计数/标签；日志敏感字段扫描；关闭/重启/SIGTERM。 | 管理操作和关闭会影响在途任务；要依赖已实现的 Store generation、flight 和 refresh 状态。日志/关键计数应从 T2/T5 起逐步添加，而非最后补。 |
| 11. T13 GoToSocial 端到端集成 | 用真实组装二进制和 GoToSocial 验证 `/assets`；回归 cloudflared 原代理行为；`/fileserver` 默认零读写。 | ETag/304、状态与 headers、重复请求 HIT、Range/API/S3 302 bypass；关闭缓存前后行为对照；需要开启 `/fileserver` 时先由维护者确认风险。 | 单元和 httptest 不能证明真实接入点、Edge 请求形态和应用行为兼容。 |
| 12. T14 / T9 | 核心完成后实现 D21 响应头；功能默认关闭且只能显式规则启用。T9 不执行，除非另有批准。 | D21/CF-001/002 的默认关闭、private/no-store/Set-Cookie/身份请求/源站同名头测试；PROBE 当前标 Deferred/N/A，不计 v1 通过或失败。 | 将响应头注入与核心缓存分开实现以控制风险，但 D21 仍是 v1 验收项；PROBE 则确实延期。 |

阶段完成的定义：该阶段的新增测试先在错误实现/缺失实现下失败；相关测试通过；覆盖关键反例和错误路径；`go test -race` 覆盖新增并发代码；日志和错误不泄漏敏感字段；review 无未处理 High；测试状态和需求映射更新。不得用总覆盖率替代关键需求逐项验收。

### 23.4 每个代码增量的 TDD 循环与命令

1. 从表中选一个可独立验收的最小切片，列出需求编号、非目标、要改的自有文件和允许的 patch 文件。
2. 先新增一个能表达失败行为的测试：优先表驱动、确定性时钟、临时目录；断言响应、origin 调用次数、落盘/未落盘、状态和错误，不以“无 panic”当验收。T2/T3 之前必须完成 D42 的 Transport/Accept-Encoding 行为测试并由维护者确认策略。
3. 在 `.build/<tag>/` 验证测试确实编译并按预期失败；测试无法在旧实现失败时，先修测试或复核需求，不继续写实现。
4. 只改达到该测试所需的最小代码；实现后重组装，避免对着过期的 `.build/.../cache` 运行测试。
5. 验证顺序：目标测试 → `go test ./cache/...` → 新增并发路径的 `go test -race ./cache/...` → `go vet ./cache/...` → 里程碑运行 `GOTOOLCHAIN=go1.27.4 ./scripts/verify.sh 2026.12.0`。涉及上游 patch 时另跑 `./scripts/check-patch-boundary.sh 2026.12.0`。
6. 做只读独立 review，列 High/Medium/Low 与 `file:line`；处理 High，修复或登记 Medium；更新 `docs/testing.md` 和本计划状态。

从仓库根执行完整本地门禁：

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/verify.sh 2026.12.0
```

脚本会重新组装并验证，因此它是每个里程碑的推荐入口。手动调试单个测试时：

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/assemble.sh 2026.12.0
cd .build/2026.12.0
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -run '实际测试名正则' ./cache
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
```

代码改在仓库 `cache/`，不能只在 `.build/<tag>/cache` 修改；后者是组装复制物。Go 命令不得在仓库根运行，因为根目录有意没有 `go.mod`。

### 23.5 失败发现与定位方法

| 现象 | 首选证据 | 定位方向 |
| --- | --- | --- |
| 配置生效与预期不符 | 针对具体来源组合的 `FromEnv` / `prepareTunnelConfig` 测试；断言最终 `Config`，不只断言 `Requested` | 配置加载门控、优先级和启动接线分层；CFG-005 错误必须保留字段名。 |
| 错误 HIT / 跨用户命中 | 对比规范化 key/variant 的结构化测试值；分别记录 fakeOrigin 次数；身份头和原始 query 不写日志 | key 输入、Vary、规则顺序、准入、flight key。禁止用日志打印完整 URL/header 排查。 |
| MISS 没落盘或对象损坏 | 临时 Store 目录、元数据校验、Body size/hash、故障点编号；中断后重新 Open | tee 是否 EOF、提交顺序、fsync/rename、generation、恢复清理。 |
| Range/Upgrade/流式行为改变 | httptest 源站请求计数、请求/响应关键字段、Body 关闭和 trailer 断言；关闭缓存对照 | bypass 发生位置、response writer/tee 对 Body 的消费和关闭责任。 |
| freshness/stale 错误 | 用 `fakeClock` 固定 request/response/now；表格列出 HTTP 指令与预期结果 | Age 计算、指令优先级、Fresh/Grace/Keep 边界、错误 status 分类。避免 `time.Sleep`。 |
| 并发偶发失败 | 先 `go test -run <具体用例> -count=1 -v` 复现，再 `go test -race -run <具体用例>`；需要时多次执行 | 锁顺序、flight 生命周期、等待者取消、Body lease、generation CAS。Race 失败阻断，不靠重试判通过。 |
| 只有上游包失败 | 精确记录包/测试/环境；与未修改上游基线比较；核实补丁路径和请求/body 语义 | 区分本项目回归、上游变化和环境错误。已知 ICMPv6 用例仅按仓库规则 `-skip TestConcurrentRequestsToSameDst`，不得修改上游测试或扩大 skip。 |
| 日志或指标泄漏/高基数 | 捕获测试 logger / registry 输出并扫描禁止字段和值；检查 label 集合 | 只允许 hash、枚举 reason/status 等；绝不输出 Body、Cookie、Authorization、Signature、完整 query、token 或源站内部路径。 |
| Accept-Encoding 表示不一致 | 用源站记录线上请求头的 `httptest.Server`，同时断言缓存入口请求头、Transport 后 Body/headers/长度 | `httpService` 的 Transport 可能自动加 gzip 并解压；D42 未确认前不得把入口头原样当作源站有效 variant，不能安全判定时旁路。 |

每个问题记录：需求编号、最小复现命令、期望/实际、日志或测试证据（脱敏）、分类（实现/规范/上游/环境）、根因、修复和回归结果。先复现并定位，再改逻辑；如果发现需求和 Accepted 决策冲突，暂停代码并更新决策，不改测试期望绕过安全边界。

### 23.6 依赖与库选择

| 能力 | v1 选择 | 原因 / 限制 |
| --- | --- | --- |
| HTTP、Body 流、文件、原子操作、上下文、hash、同步、时间 | Go 标准库：`net/http`、`io`、`os`、`filepath`、`encoding/json`、`crypto/sha256`、`context`、`sync`、`time` 等 | 已在 architecture 白名单；减少依赖和供应链面，文件系统语义可通过本项目接口测试。 |
| 日志 | 上游已有 `github.com/rs/zerolog` | 与 cloudflared 统一，不另引入 `slog`；按安全规范只打脱敏结构字段。 |
| 指标 | 上游已有 `github.com/prometheus/client_golang` | 复用已有依赖和监听器；标签仅用低基数枚举。 |
| YAML 配置 | 已使用 `gopkg.in/yaml.v3` | 只用于本地配置解析；严格未知字段按 CFG-003/007。 |
| 并发与限速 | 自有 `FlightGroup`、lease 和有界队列；PROBE 期间不实现 scheduler/rate limiter | D17 需要在 tee Body 完成提交后通知 waiter，简单 `singleflight.Do` 无法表达这套生命周期；`golang.org/x/sync` 尚未批准为 cache 直接依赖，`golang.org/x/time/rate` 未批准且 PROBE 延期。 |
| 存储 | 标准库文件 + JSON 元数据 + 临时文件/rename | D4/D6 Accepted；不加 bbolt、Badger、Redis 等 KV/服务。 |
| 测试 | 标准库 `testing`、`net/http/httptest`、`t.TempDir`、自建可控 `Clock`/`StoreFS`/`fakeOrigin` | 不加 `testify` 或模拟框架依赖；替身只覆盖真实可注错边界。 |
| HTTP cache 库 | v1 不直接依赖客户端缓存/通用代理缓存库 | private/client-side 缓存语义不等于共享代理缓存；如确需引入 RFC parser，先提交依赖评估（维护状态、许可、依赖树、共享语义、安全性、替代方案）并获维护者批准。 |

标准库优先映射（供 T2-T10 选用；不要为“用上 API”而增加无必要抽象）：

| API | 任务 | 使用边界 |
| --- | --- | --- |
| `net/http`、`io` | T2/T3/T5-T8 | RoundTripper、Body 流和响应语义；Transport 可能改变线上请求/响应，须按 D42 验证。 |
| `net/url` | T2 | 用 `RequestURI`/`EscapedPath` 建键；query 不解析、不重排。 |
| `net/textproto`、`http.Header` | T3/T7 | header 名规范化与字段枚举；hop-by-hop 动态字段由 `Connection` 声明决定并需逐值过滤。 |
| `mime.ParseMediaType` | T3 | 解析 Content-Type/SSE 判定，不以脆弱的前缀比较替代 media type 解析。 |
| `encoding/json` | T4 | 元数据 schema 编解码与版本校验。 |
| `os.CreateTemp`、`os.Rename`、`filepath`、`io/fs` | T4/T5 | 临时文件、同文件系统提交和路径操作；通过 `StoreFS` 注错，并验证目标 OS 的 rename/打开文件语义。 |
| `crypto/sha256`、`hash/fnv` | T2/T4 | SHA-256 用于对象 key/body 校验；FNV 仅用于 shard 选择，绝不作为安全身份。 |
| `sync`、`sync/atomic`、`context` | T4/T6/T8/T10 | 复合状态用锁；atomic 只用于独立计数/简单状态；异步任务必须可取消并有界。 |
| `crypto/subtle.ConstantTimeCompare`、`errors.Is/As` | T10 / 全部 | token 常量时间比较；错误分类/包装保持可检查类型。 |
| `container/heap` | T9（PROBE Deferred） | 只有维护者重新批准 PROBE 后才考虑；当前 v1 不实现 EDF。 |
| `time`、`testing`、`net/http/httptest` | 全部 | 生产时间通过 `Clock`；测试用可控时钟、标准 testing、httptest 和 TempDir，不用 `time.Sleep`。 |

**为什么不先加库：** v1 不增加任何直接依赖。项目已锁定依赖边界，单实例与对象规模按 D4 使用文件系统；新增抽象若没有具体调用点不会降低关键风险。只有测试证明标准库实现不可维护或不正确时，才走依赖评估和 ADR，不因上游间接依赖存在就默认允许 cache 直接 import。HTTP cache-control、Vary、Age 和 hop-by-hop 处理虽由内部实现，但必须按协议语法独立测试，不能用简化的字符串切分替代。

### 23.7 发布前的额外门槛

> 2026-12-24 状态更新：真实 GitHub Actions、GHCR 镜像构建/推送/Digest、Candidate → Promote → Immutable Release 已于 2026-12-23 完成首次 `v0.1.0` 远程验证；D62 统一 pipeline 与 `latest` 自动更新于 2026-12-24 完成远程验证。仍为 `Pending`：T13 最小真实环境验证、D58 VPS 验证、漏洞扫描与 T11 完整 v1 强化/性能；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）。D63/D64 于 2026-12-25 修正 pipeline 边界（移除 `publish-latest`/`mode=latest`/`mode=candidate`；`release: published` 触发 Candidate 并经 Promote 审批；`schedule` 在正式 Release 与 `latest` 镜像存在、上游变化且 verify+AI gate 通过后直接发布跟随上游的镜像标签），该修正仅完成本地离线测试。E-002/E-003 外证采样不在 0.1.0 范围且非交付阻断。

- 已配置 `origin`，当前分支 `t6-integration`；发布/合并前在目标提交上重跑完整门禁（`scripts/verify.sh <tag>`）。
- 仍需执行漏洞扫描（`Pending`）；真实 Actions/GHCR/Release 流程已验证，但本地 `verify.sh` 通过不能替代 T13/D58 VPS 真实环境验证。
- 仍需完成 GoToSocial `/assets` 最小冒烟与 `/fileserver` 零读写（`Pending`，0.1.0 准入）。
- 只把实际执行过的项目标记为通过；PROBE/Admin rules reload 等已 Abandoned/Proposed 功能标记为 N/A，不计入当前验收通过。
- 更新运维、配置、升级与回滚说明；确定发布责任人批准后才发布。

### 23.8 T7 实施后状态（2026-12-16）

> 以下为 2026-12-16 追加的当前状态说明，不改写上方 2026-12-12 的历史准备度快照。

- T7 条件再验证（D57）已完成基础实现与 FIX-1/2/3 修正，并通过实施后只读审查；实施事实与失败分支见 `docs/review/t7-implementation-plan.md`，测试映射见 `docs/review/t7-test-matrix.md`。
- T7 已于 2026-12-17 最终独立复审 `Accepted`：批次 A/B 修复后未发现 P0/P1；阶段 7 测试缺少独立红灯输出保留为过程偏差（P3），不以 FIX-1/2/3 红灯记录补齐或倒推。
- PD-02 / PD-04 保持 `Accepted + evidence_status=needed` 历史事实；E-003 / GTS 304 外部采样执行不在 0.1.0 范围且不作为交付阻断，也不再执行；缺失证据不得声称已取得。`RCP-05` 仍为 `draft`，本状态说明不视为需求文本已批准。
- T8 stale / background refresh / `use_stale` 已标记 `Abandoned`；跨重启持久化 tombstone 仍为独立范围决策；两个 Low 观察项（fallback 共用请求指针可达性、metadata retry claim 异常路径可达性）未作为生产代码修改交付。
- 历史任务卡 `docs/review/implementation-order.md` 中旧 T-C4/T-D4 描述保持原样，由上述 T7 记录说明已被取代；本阶段不修改需求文本、决策冻结记录、代码、测试、补丁或 `.build/`。

### 23.9 范围收敛后的当前状态（2026-12-17）

- 功能状态与证据以 `docs/feature-status.md` 为准；T1–T3d、D50、T4a–T4f、T5、T5b、T6、T7、F8、D55/F1、CFG-006、ACC-2A（仅方案）、ACC-2B-1/2/3 均已实现/验收（T7、D55/F1 为 2026-12-17 最终独立复审 `Accepted`）。
- T7 证据核实（2026-12-17）：`cache/revalidate.go` 及存储配套改动已实现；`t7_request_test.go`/`t7_304_test.go`/`t7_error_test.go`/`t7_generation_test.go`/`t7_lock_test.go` 共 58 个测试函数（2026-12-24 复核更正，原记录为 59），`go test -run '^TestT7' ./cache/` 全部通过；阶段 7 TDD 红灯证据缺失保留为过程偏差（P3），T7 最终独立复审结论为 `Accepted`。
- 已 `Abandoned` 产品功能：T8/T9/T10/T14/T15、ACC-2B-4、ACC-2C/ACC-2D、SBOM/cosign/SLSA、多架构、D30/D34–D36；E-002/E-003 采样执行不在 0.1.0 范围且非交付阻断（非产品功能）。
- `Pending` 验收/发布验证（2026-12-24 更新）：T11（完整 v1 阶段质量/性能门禁，非 0.1.0 准入条件）、T13 最小真实环境验证（0.1.0 准入；完整 E2E 属后续）、D58 VPS 真实环境验证与漏洞扫描；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）。真实 GitHub Actions、GHCR 镜像构建/推送/Digest、Candidate → Promote → Immutable Release 已于 2026-12-23 完成首次 `v0.1.0` 远程验证；统一 pipeline 于 2026-12-24 完成远程验证（D63/D64 于 2026-12-25 修正正式发布入口与定时更新边界，未远程验证）；未执行前不得宣称已验证。
- `Abandoned` 字段的运行时行为：显式配置 `probe`、`admin`、`metrics`（显式 true）、`x_cache_header`、`stale.*`（按要求）、`memory_index_budget`、`cloudflare_ttl`、`allow_cookie_public`、`assume_public_media`、`anonymous_only=false` 会按 D55 禁用整个 Cache；实现状态与拒绝清单以 `docs/feature-status.md` §4 为准。
- 0.1.0 准入为 `Blocked`：功能验收已完成，待完成上述 `Pending` 发布验证（T13 最小真实环境验证、真实 CI/GHCR/Release）；T11 完整 v1 强化/性能不是 0.1.0 准入条件；不将未执行或已 Abandoned 项冒充完成。
