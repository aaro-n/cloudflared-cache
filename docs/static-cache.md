# 静态文件 / 指定目录缓存模型

> 本文定义项目的核心定位、设计参考来源，以及如何与 cloudflared 结合。
> 需求编号见 `requirements.md`；配置见 `config-reference.md`。
> 原则：参考成熟缓存实现，但不硬套 nginx，也不追求 nginx 配置兼容。
>
> **范围收敛（2026-12-17；状态更新 2026-12-24）：** 后台主动 PROBE、Admin/PURGE/BAN、stale/后台刷新、`assume_public_media`/`allow_cookie_public` 运行时支持、多架构等未实现产品功能已标记 `Abandoned`；发布流程验证历史记录为已于 2026-12-23/24 完成首次远程验证（2026-12-25 对账待核实，见 feature-status.md §4.2a）；仍为 `Pending` 的是 T13 最小真实环境验证、D58 VPS 验证与漏洞扫描（非产品功能，不标 Abandoned）；本文相关设计保留为历史参考。当前实际功能状态见 [`feature-status.md`](feature-status.md)。

## 1. 定位

cloudflared-cache 是一个**面向静态文件和显式配置目录的源站缓存层**，运行在 cloudflared 的 HTTP `RoundTripper` 路径上。

默认行为：

- 只缓存**显式配置**的路径前缀、精确路径或目录；
- 未匹配任何规则 → BYPASS；
- 默认不缓存 HTML、JSON、API、登录页、管理后台；
- 默认不缓存带 Cookie / Authorization / Signature 的请求；
- 默认尊重源站 `Cache-Control`、`Expires`、`Set-Cookie`、`Vary`。

它参考但不绑定以下实现：

- nginx `proxy_cache`：磁盘缓存、缓存键、缓存锁、后台更新、stale、再验证、状态可观测；
- Varnish：Grace / Keep、PURGE / BAN；
- Apache Traffic Server：对象存储、容量管理、缓存规则；
- Caddy + Souin、Trickster、Parapet、Kasumi：Go 生态中的 handler/中间件式缓存、请求合并、路径规则、磁盘存储；
- `httpcache`、`cachecontrol` 等 Go 库：RFC 9111 解析和 RoundTripper 语义。

不追求：

- nginx 配置语法兼容；
- nginx 的全部指令；
- 通用 CDN / 动态 API 网关；
- 多节点分布式缓存；
- WAF、负载均衡、TLS 终止。

## 2. 设计参考与取舍

| 参考 | 借鉴 | 不照搬 |
| --- | --- | --- |
| nginx `proxy_cache` | 磁盘缓存、key、valid、lock、background update、use_stale、revalidate、X-Cache 状态命名 | 不实现 nginx.conf、location 语法、worker 模型、`proxy_ignore_headers` |
| Varnish | Grace/Keep 分离、PURGE/BAN 语义 | 不实现 VCL、hit-for-pass、 saint mode 等完整策略 |
| Apache Traffic Server | 对象存储、容量/淘汰、缓存规则 | 不实现其插件体系和集群能力 |
| Caddy + Souin | handler 式缓存、存储抽象 | 不引入 Caddy 或 Souin 依赖 |
| Trickster | Go 缓存、请求合并、路径配置 | 不实现其多后端/指标全量功能 |
| Parapet `pkg/cache` | Go 中间件式缓存接口 | 不直接复制其包，只参考接口划分 |
| Kasumi | 路径规则、键规范化、流式处理 | 不依赖其 Cloudflare Worker 运行时 |
| Go `httpcache` / `cachecontrol` | RFC 9111 解析、RoundTripper 缓存思路 | 不作为共享反向代理缓存直接使用 |

核心判断：

- 缓存正确性和安全边界优先于“和 nginx 行为一致”。
- 适合 cloudflared 的进程模型和请求生命周期优先于照搬其他项目的配置方式。
- 只有被证明必要的功能才进入第一版。

## 3. 与 cloudflared 的结合

这不是一个独立反向代理，而是 cloudflared 内部的一层 HTTP 缓存。因此必须按 cloudflared 的结构设计。

### 3.1 进程与请求路径

- 单进程：缓存内嵌在组装后的 cloudflared 二进制中，不增加旁路容器。
- 接入点：`proxyHTTPRequest` 里调用 `httpService.RoundTrip` 的那一行。
- 不修改 Tunnel、QUIC、HTTP/2、TCP、WebSocket 管道。

### 3.2 Origin 与探测

> 后台主动 PROBE 已于 2026-12-17 标记 `Abandoned`（原 Deferred from v1）；以下探测接入设计仅保留为历史参考，不会实施。

- 用户请求的 origin 是未包裹的 `ingress.HTTPOriginProxy`。
- 后台探测/刷新直接调用该 origin，不会递归进入缓存。
- origin 的 URL 改写、`httpHostHeader`、SNI 行为仍由 `httpService.RoundTrip` 负责。
- 配置热更新后，探测通过 `Orchestrator.ResolveHTTPOrigin(host, path)` 取当前 origin。

### 3.3 缓存键与公网 Host

- `httpService.RoundTrip` 会原地把 `req.URL.Host` 改成源站地址。
- 因此缓存键必须在调用前计算，并使用公网 `req.Host`，不能使用改写后的 `URL.Host`。
- HTTP/2 入口的 `URL.Scheme/Host` 可能为空；键构造必须兼容 server 形态和 QUIC 绝对 URL 形态。

### 3.4 响应 Body 生命周期

- `proxyHTTPRequest` 负责 `resp.Body.Close()` 和向 Edge 流式复制。
- 缓存不能 `io.ReadAll`；必须用 tee Reader：边转发边写临时文件，EOF 后原子提交，客户端断开则中止。
- 不能改变原有 Body 关闭责任和错误传播。

### 3.5 配置与 ingress

- 缓存规则**独立于 ingress**，但复用同一套 host/path 匹配语义和 origin 解析。
- 原因：
  - ingress 可能被 Cloudflare 远程配置覆盖；
  - 缓存策略属于本地安全和容量策略，不能接受远程下发；
  - 远程配置只包含 ingress/warp-routing，不包含 cache。
- 缓存规则按 host + path 匹配，不复制 cloudflared 的完整 ingress 路由逻辑，也不另建监听器。
- 可选 `ingress[].cache` 便捷写法只作为本地配置糖，最终编译成同一套 `cache.rules`；第一版不实现。

### 3.6 复用 cloudflared 能力

| 能力 | 用法 |
| --- | --- |
| `zerolog` | 结构化缓存日志 |
| `prometheus/client_golang` | 指标，复用现有 `/metrics` |
| `tracing` | 保持原 trace；缓存 HIT 不产生 origin span |
| `signal` / context | 优雅关闭 |
| `ingress.FindMatchingRule` | 探测时解析当前 origin |
| `cfio.Copy` | 原有流式复制，不被缓存破坏 |

### 3.7 环境变量优先

项目以 Docker 单容器部署为主，因此环境变量是一等配置方式，不是 YAML 的附属。

```yaml
environment:
  TUNNEL_CACHE_ENABLED: "true"
  TUNNEL_CACHE_HOSTS: "social.example.com"
  TUNNEL_CACHE_PATH_PREFIXES: "/assets/,/static/"
  TUNNEL_CACHE_EXTENSIONS: ".css,.js,.mjs,.webp,.woff2"
  TUNNEL_CACHE_TTL: "5m"
  TUNNEL_CACHE_MAX_SIZE: "2GiB"
```

规则：

- 常用静态目录用独立变量（`HOSTS`、`PATH_PREFIXES`、`PATHS`、`EXTENSIONS`、`TTL`、`GRACE`、`KEEP`）；
- 多规则/复杂条件才用 `TUNNEL_CACHE_RULES` JSON；
- 两套规则来源同时设置时返回 CFG-004 错误；集成层按 D55 禁用 Cache 并 Warn，避免歧义；
- 全局存储/观测变量对两种模式都生效；
- 环境变量中不得放 token、Cookie、Authorization。

完整字段见 `config-reference.md`。

### 3.8 多站点与配置规模

环境变量不是按“个数”限制，而是按总字节数限制：

- 单个环境变量字符串：Linux 约 128 KiB；
- 全部环境变量：Linux 约 2 MiB；
- 本项目内联 `TUNNEL_CACHE_RULES`：硬上限 64 KiB，超过 8 KiB 警告。

10 几个网站通常只需要 2～8 KiB，容量上完全够。但建议：

| 规模 | 建议 |
| --- | --- |
| 1～3 个目录/站点 | 环境变量简单模式 |
| 4～10 个站点 | 可用 `TUNNEL_CACHE_RULES`，注意转义 |
| 10+ 个站点 | 用挂载文件 `TUNNEL_CACHE_RULES_FILE` 或 `CLOUDFLARED_CACHE_CONFIG` |

原因：

- 大 JSON 在 Compose/Shell 中难维护、易转义错误；
- 环境变量会出现在 `docker inspect` 和进程环境中；
- 文件可以进 Git、做代码审查和回滚；
- 文件不受单个环境变量 128 KiB 限制。

修改文件后第一版需要重启容器；不做缓存配置热加载。

### 3.9 不做的事情

- 不新增 HTTP 监听器（原可选本机 Admin 已 `Abandoned`，当前不启动）。
- 不实现 nginx 的 server/location/upstream/worker 模型。
- 不实现 `proxy_ignore_headers` 这类危险覆盖。
- 不基于文件扩展名单独决定缓存。
- 不接管 cloudflared 的 ingress 路由和 TLS。

## 4. 缓存模型

### 4.1 匹配

- 主匹配维度：`hosts` + `path_prefixes` / `paths`。
- `path_prefixes` 按路径边界匹配，`/media` 不匹配 `/mediator`。
- 可选 `extensions` 只作为附加过滤，不能单独构成规则。
- 第一版不支持用户正则；避免规则 DoS 和不可审计行为。

### 4.2 存储

- 只缓存 `Content-Length >= 0` 的完整响应；
- 流式写盘，内存不随对象大小增长；
- 单对象上限 `max_object_size`；
- 未知长度、chunked、SSE、超限一律旁路；
- HEAD 只读 GET 元数据，不写入空 Body。

### 4.3 新鲜度与验证

- 优先级：`s-maxage` > `max-age` > `Expires` > 规则 TTL 回退；
- 支持 ETag / Last-Modified 条件验证；
- 304 保留 Body 并合并头；
- 无 Validator 时的周期性 SHA-256 探测属于原可选后续增强（Deferred from v1，现于 2026-12-17 标记 `Abandoned`）；当前依靠 TTL，过期后由正常请求回源。

### 4.4 并发与降级

- singleflight：同 Key 只回源一次；
- v1 同一对象最多一个 refresh，lease 有超时；未来 PROBE 纳入后再对探测任务应用相同约束；
- 同步条件 revalidate（T7）已实现；stale-on-error、background update 已 `Abandoned`（显式 stale 配置禁用 Cache）；
- 资源有界：当前以单请求 tee、singleflight 等待者上限（256）/等待上限（30s）与存储容量限制为主；主动探测限速/队列仅属已 Abandoned 设计。

### 4.5 状态与观测

旧 `X-Cache` 命名参考 nginx（`EXPIRED`/`STALE` 等）已随 T10 `Abandoned`；现行（D58）诊断头为 `X-Cloudflared-Cache`，只有三态 `HIT` / `MISS` / `BYPASS`，默认开启（`status_header=false` 可关闭且不影响缓存）。

## 5. 与 nginx 的差异（参考）

| 方面 | nginx | cloudflared-cache |
| --- | --- | --- |
| 配置语言 | nginx.conf | 环境变量 / cloudflared YAML |
| 监听 | 自己监听端口 | cloudflared 已接收请求，缓存只包裹 RoundTrip |
| 路由 | location/regex/upstream | cloudflared ingress + 独立 cache 规则 |
| 进程模型 | master/worker | Go goroutine |
| 缓存锁 | `proxy_cache_lock` | singleflight |
| 后台更新 | `proxy_cache_background_update` | 未实现（T8 已 `Abandoned`） |
| 主动清理 | 需 `ngx_cache_purge` | 未实现（Admin/PURGE 已 `Abandoned`；仅能停容器清理目录） |
| 变化检测 | 无 | 原可选 SHA-256 PROBE（已 `Abandoned`） |
| Range | 可从缓存提供 | v1 旁路，v2 从完整对象提供 |
| 强制忽略头 | `proxy_ignore_headers` | 不提供 |
| 多节点 | 依赖共享存储 | 第一版单实例 |

## 6. 默认安全边界

- 未匹配规则 → BYPASS。
- 请求带 Cookie / Authorization / Signature → BYPASS。
- 响应带 Set-Cookie / private / no-store → 不写。
- `Vary: *` → 不写。
- Range / Upgrade / 206 / 101 / 未知长度 / SSE → BYPASS。
- 不提供 `proxy_ignore_headers` 等价开关。
- 不基于扩展名单独决定缓存。
- `/fileserver` 默认关闭，显式 opt-in 才启用匿名只读缓存。

## 7. 验收用例

| 用例 | 预期 |
| --- | --- |
| 两次 GET `/assets/app.css` | 第一次 MISS，第二次 HIT |
| 未配置路径 `/api/v1/x` | BYPASS |
| 带 Cookie 的 `/assets/app.css` | BYPASS |
| 源站 `Cache-Control: no-store` | 不写盘 |
| 响应 `Set-Cookie` | 不写盘 |
| `Vary: Accept-Encoding` 不同编码 | 不串缓存 |
| 并发 100 次同 URL MISS | 源站只收到一次 |
| 源站 503，存在 stale | 返回 STALE（若策略允许） |
| 过期后带 ETag 验证 | 304 → REVALIDATED |
| 带 Range 请求 | BYPASS（v1） |
| 超大文件 | BYPASS，内存有界 |
| PURGE 指定 URL | 下次 MISS |
| `X-Cloudflared-Cache` 关闭 | 响应中无该诊断头但仍可缓存 |
| 未匹配任何规则 | 不创建缓存对象 |
