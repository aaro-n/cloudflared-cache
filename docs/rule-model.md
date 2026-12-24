# 缓存规则模型：参考 Cloudflare 与 CloudFront

> 本文比较 Cloudflare Cache Rules、AWS CloudFront cache policies/behaviors、nginx `proxy_cache`，并给出 cloudflared-cache 的规则模型。
> 原则：参考成熟产品，不照搬；规则必须适合 cloudflared 的 RoundTripper、ingress 和本地配置模型。
>
> **实现边界（2026-12-17 范围收敛）：** 本文中的 TTL 模式增强（D34/T15）、自定义 cache key 白名单（D35）、Admin 规则接口（D36）、BAN/PURGE、预设字段等均为历史设计，已 `Abandoned`，当前解析器对未支持字段严格拒绝；当前可用配置以 `config-reference.md` 与 `feature-status.md` 为准。

## 1. 三种模型的差异

| 维度 | nginx | Cloudflare Cache Rules | AWS CloudFront | cloudflared-cache |
| --- | --- | --- | --- | --- |
| 规则载体 | nginx.conf | Dashboard / Rulesets API / Terraform | Console / API / CloudFormation / Terraform | 环境变量 / YAML / JSON 文件 |
| 匹配方式 | location、正则、优先级 | 表达式（host/path/query/cookie/header/extension 等） | 有序 path pattern behaviors | 结构化 host/path/extension/method/header |
| 多规则命中 | location 优先级 | **可叠加，最后匹配的同项设置胜出** | **第一个匹配的 behavior 生效** | **建议第一条匹配生效** |
| TTL | `proxy_cache_valid` | Edge TTL：respect/override/bypass + status code TTL | 缓存策略：min/default/max TTL | respect_origin 默认，override/clamp 可选 |
| 缓存键 | `proxy_cache_key` | 自定义 cache key（query/header/cookie/host/user） | 缓存策略（query/header/cookie/compression） | host/path/query + Vary + 可选白名单 |
| 失效 | 需 `ngx_cache_purge` | URL/host/prefix/tag/everything | path/wildcard invalidation | URL/prefix/host/clear，tag 后续 |
| 线上配置 | 改文件 + reload | 控制台/API/Terraform | 控制台/API/IaC | 环境变量/文件；可选本地 Admin reload |

## 2. Cloudflare Cache Rules 的做法

### 2.1 在线配置方式

- Dashboard：Rules → Cache Rules。
- API：Rulesets API。
  - phase：`http_request_cache_settings`
  - action：`set_cache_settings`
  - 规则包含 `expression` 和 `action_parameters`。
- Terraform：官方 provider 支持。
- 规则可版本化；有 Rules simulator 可用于排查。

规则数量按套餐限制（当前文档）：

| 套餐 | 规则数 |
| --- | --- |
| Free | 10 |
| Pro | 25 |
| Business | 50 |
| Enterprise | 300 |

> 对本项目有意义：用户担心 10+ 网站不够用；Cloudflare 免费版本身只有 10 条规则，而本地缓存可以支持更多（本项目建议上限 1000）。

### 2.2 匹配字段

常用：

- `http.request.full_uri`
- `http.request.uri`
- `http.request.uri.path`
- `http.request.uri.query`
- `http.cookie`
- `http.host`
- `http.referer`
- `ssl`
- `http.user_agent`
- `http.x_forwarded_for`
- `http.request.headers`
- `http.request.cookies`
- `http.request.uri.path.extension`

高级字段：Bot Management、`ip.src.asnum` 等。

操作符：wildcard、equals、contains、matches regex、starts/ends with、in list 等。

### 2.3 动作

- **Cache eligibility**：`Bypass cache` / `Eligible for cache`。
- **Edge TTL**：
  - `respect_origin`：有 Cache-Control 就遵守，没有则用默认行为。
  - `override_origin`：忽略 Cache-Control，使用指定 TTL。
  - `bypass_by_default`：有 Cache-Control 就遵守，没有则不缓存。
  - 支持按状态码设置 TTL（单值、>=、<=、范围）。
- **Browser TTL**：bypass / respect / override。
- **Cache Key**：
  - query string：全部、排除某些、只包含某些、忽略；
  - headers / cookies / host / user（device/geo/lang）；
  - cache deception armor；
  - sort query string；
  - 自定义 header/cookie 名称有数量和长度限制。
- **Cache Reserve**：持久化缓存资格和最小文件大小。
- **Serve stale**：是否允许 stale-while-revalidate。
- **Origin Range Requests**：从源站按 cache-aligned 范围拉取大文件。
- **Respect strong ETags**。
- **Origin error page pass-through**。
- **Origin Cache Control**：是否严格遵循 RFC。
- **Vary**：对 `Vary` 头做 `normalize` / `passthrough` / `bypass`，可配置默认动作和单头规则。

### 2.4 规则顺序

Cloudflare 的 Cache Rules **可叠加**：

- 多个匹配规则都会应用；
- 对同一个设置，最后匹配的规则胜出；
- 对冲突项（如 bypass vs eligible），也是最后匹配的规则胜出。

这与 CloudFront 和 nginx 的“第一个匹配生效”不同。

### 2.5 失效

- 单文件 URL；
- hostname；
- 前缀；
- cache tag；
- 全部清除。

自定义 cache key 包含 header/cookie 时，单文件 purge 需要 API 带上同样的值；这会影响运维复杂度。

## 3. AWS CloudFront 的做法

### 3.1 在线配置方式

- Console：Distribution → Behaviors。
- API/CLI/SDK：`CreateCachePolicy`、`CreateDistribution`、`CreateInvalidation` 等。
- CloudFormation / Terraform。

### 3.2 Cache behavior

- 每个 distribution 有一组有序的 cache behaviors。
- 每个 behavior 有 path pattern（如 `/static/*`、`/api/*`）。
- **第一个匹配的 behavior 生效**；最后一个是 default behavior。
- 每个 behavior 绑定：
  - cache policy；
  - origin request policy；
  - response headers policy；
  - 是否压缩；
  - 允许的 HTTP 方法等。

### 3.3 Cache policy

核心字段：

- Minimum TTL
- Default TTL
- Maximum TTL
- Headers included in cache key：none / allowlist
- Cookies included in cache key：none / all / allowlist
- Query strings included in cache key：none / all / allowlist
- Cache compressed objects（gzip/br）

TTL 语义：

```text
origin 无 Cache-Control/Expires -> Default TTL
origin 有 TTL -> 限制在 [Minimum TTL, Maximum TTL]
```

托管策略示例：

| 策略 | 特点 |
| --- | --- |
| `CachingOptimized` | min 1s、default 24h、max 365d；key 只含规范化的 `Accept-Encoding`；不含 query/cookie |
| `CachingDisabled` | TTL 全 0，不缓存 |
| `CachingOptimizedForUncompressedObjects` | 同上，但关闭压缩缓存 |
| `UseOriginCacheControlHeaders` | 尊重源站 Cache-Control；key 含 Host/Origin 等，不含 query |
| `UseOriginCacheControlHeaders-QueryStrings` | 同上，但 query 全部进 key |
| `Elemental-MediaPackage` | 媒体场景，query 只包含少数参数 |

**重要警告**：CloudFront 的 Minimum TTL 大于 0 时，会在源站返回 `no-cache`、`no-store`、`private` 时仍然缓存。这是本项目**不打算照搬**的行为。

### 3.4 Cache key

- 默认只包含 distribution 域名 + 路径。
- query strings、headers、cookies 默认不参与。
- 通过 cache policy 显式加入。
- 与“origin request policy”分离：某些 header/cookie/query 可以转发给源站，但不参与缓存键。
- 文档明确提醒：把 User-Agent、用户级 Cookie 等高基数值放入 key 会导致大量重复对象。

### 3.5 失效

- Invalidation：指定 path 或 `/*` 通配符。
- 推荐使用版本化文件名，减少 invalidation。
- 没有 Cloudflare 那样的 cache tag。

## 4. 对本项目的启示

### 4.1 规则顺序：建议第一条匹配生效

Cloudflare 的“可叠加、最后匹配胜出”很灵活，但：

- 规则一多，最终生效值难以审计；
- 安全旁路容易被后面的规则意外覆盖；
- CloudFront、nginx 的常见心智模型是“更具体的规则优先”。

建议：

- 默认**第一条匹配生效**；
- 规则按显式顺序执行；
- 未匹配默认 BYPASS；
- 后续如确需叠加，可增加 `continue: true`，但不作为第一版。

### 4.2 匹配字段：结构化子集

第一版支持：

- `hosts`；
- `path_prefixes` / `paths`；
- `extensions`（附加过滤）；
- `methods`；
- `request_headers`（存在/等值）；
- `query`（存在/等值，可选）。

不进入第一版：

- 完整表达式语言；
- 正则（避免 DoS 和不可审计）；
- User-Agent / GeoIP / Bot Management（隐私、高基数、本地不可用）；
- 任意 `X-Forwarded-*` 作为 key（易被伪造）。

### 4.3 TTL 模型：借鉴 CloudFront，但不覆盖安全指令

建议支持三种模式：

| 模式 | 行为 |
| --- | --- |
| `respect_origin`（默认） | 有 Cache-Control/Expires 就遵守；没有则用 `default_ttl` |
| `override_origin` | 忽略源站新鲜度，使用规则 TTL（仍不覆盖 `private`/`no-store`） |
| `clamp` | 遵守源站 TTL，但限制在 `[min_ttl, max_ttl]` |

明确不照搬 CloudFront：

- `min_ttl > 0` **不能**让 `private`/`no-store` 变成可缓存；
- `no-cache` 只有显式 `ignore_origin_no_cache` 才可覆盖；
- `private`/`no-store` 永远不可被共享缓存覆盖。

### 4.4 Cache key：默认安全，显式放宽

建议字段：

```yaml
cache_key:
  query: all          # all | ignore | allowlist | except
  query_params: []    # allowlist/except 时使用
  headers: []         # 额外参与 key 的请求头（Vary 仍会自动参与）
  cookies: none       # none | allowlist；Cookie 请求默认仍 BYPASS
  host: true
  sort_query: false   # 默认不排序，避免改变签名 URL 语义
```

约束：

- `query: ignore` 只用于明确无 query 语义的静态目录；
- header/cookie 白名单只用于确有必要的内容协商；
- `Vary` 仍必须正确处理；
- `Accept-Encoding` 继续隐式参与 key；但有效值需匹配源站线上请求及 Transport 后的表示，锁定 upstream 的自动压缩行为见 D42；D42 未确认前不得把客户端原始请求头当作已验证的有效 variant；
- 高基数值（UA、用户 Cookie）不得进入 key。

### 4.5 Vary 策略：借鉴 Cloudflare

第一版：

- 尊重源站 `Vary`；
- `Vary: *` 不缓存；
- 隐式加入 `Accept-Encoding`。

后续可选：

- `vary.default: bypass`：遇到未显式支持的 Vary 头就不缓存；
- 对 `accept`、`accept-language`、`accept-encoding` 做规范化；
- 单头 `normalize` / `passthrough` / `bypass`。

### 4.6 线上配置：本地优先，不做云控制台

本项目不依赖 Cloudflare API，也不做云端规则下发。建议分阶段：

| 阶段 | 能力 |
| --- | --- |
| v1 | 环境变量 / YAML / JSON 文件；修改后重启 |
| v1.1（可选） | `GET /cache/rules` 查看当前规则；`POST /cache/rules/validate` 校验；`POST /cache/reload` 重新读取挂载文件并原子切换 |
| v2（可选） | 带 token 的规则 CRUD API，原子应用、版本号、审计日志 |

约束：

- 规则只来自本地，不接受 Cloudflare 远程配置；
- 线上变更必须经过 schema 校验；
- 重载不自动清除已有缓存对象；需要时用 PURGE/BAN；
- 任何“在线改规则”的能力都必须默认关闭。

### 4.7 失效模型

参考 Cloudflare/CloudFront：

| 能力 | 第一版 |
| --- | --- |
| 单 URL PURGE | 支持 |
| 前缀 PURGE | 支持 |
| Host PURGE | 支持 |
| 全部清空 | 支持 |
| Cache tag BAN | 后续 |
| 通配符 invalidation | 用前缀 PURGE 近似 |

### 4.8 托管预设

参考 CloudFront managed cache policies 和 Cloudflare templates，提供少量预设：

| 预设 | 行为 |
| --- | --- |
| `static-assets` | 目录/扩展名匹配，`respect_origin` 或短 TTL，允许 `ignore_origin_no_cache` |
| `public-media` | 匿名 only，短 TTL，探测 404 |
| `respect-origin` | 完全遵守源站 Cache-Control |
| `bypass-dynamic` | 明确 BYPASS，用于 `/api/` 等 |

预设只是配置糖，最终展开为普通规则，便于审查。

## 5. 推荐规则结构

```yaml
cache:
  enabled: true
  defaults:
    ttl_mode: respect_origin   # respect_origin | override_origin | clamp
    default_ttl: 1h
    min_ttl: 0s
    max_ttl: 24h
  rules:
    - name: static-assets
      match:
        hosts: ["app.example.com"]
        path_prefixes: ["/assets/", "/static/"]
        extensions: [".css", ".js", ".webp", ".woff2"]
        methods: ["GET", "HEAD"]
      cache:
        enabled: true
        ttl_mode: override_origin   # 显式覆盖；仍不覆盖 private/no-store
        ttl: 5m
        ignore_origin_no_cache: false
        cache_key:
          query: all
          headers: []
          cookies: none
          host: true
      stale:
        serve_on_origin_error: true
        max_stale: 30m
    - name: bypass-api
      match:
        hosts: ["app.example.com"]
        path_prefixes: ["/api/", "/admin/"]
      cache:
        enabled: false
```

## 6. 示例映射

### 6.1 Cloudflare 表达式 → 本项目

Cloudflare：

```text
(http.host eq "social.example.com" and starts_with(http.request.uri.path, "/assets/"))
```

动作：`cache: true`，`edge_ttl.mode = override_origin`，`edge_ttl.default = 300`，`cache_key` 忽略 query。

本项目：

```yaml
- name: cf-assets
  match:
    hosts: ["social.example.com"]
    path_prefixes: ["/assets/"]
  cache:
    enabled: true
    ttl_mode: override_origin
    ttl: 5m
    cache_key:
      query: ignore
```

### 6.2 CloudFront behavior → 本项目

CloudFront：

- path pattern `/static/*`
- cache policy `CachingOptimized`（min 1s、default 24h、max 365d，key 只含 Accept-Encoding）
- 不含 query/cookie

本项目：

```yaml
- name: cf-static
  match:
    hosts: ["app.example.com"]
    path_prefixes: ["/static/"]
  cache:
    enabled: true
    ttl_mode: clamp
    default_ttl: 24h
    min_ttl: 1s
    max_ttl: 365d
    cache_key:
      query: ignore
      cookies: none
```

注意：本项目不会因为 `min_ttl > 0` 而缓存 `private`/`no-store`。

### 6.3 nginx → 本项目

nginx：

```nginx
location /assets/ {
    proxy_cache static_cache;
    proxy_cache_valid 200 5m;
    proxy_cache_key "$scheme|$host|$request_uri";
}
```

本项目：

```yaml
- name: nginx-assets
  match:
    hosts: ["app.example.com"]
    path_prefixes: ["/assets/"]
  cache:
    enabled: true
    ttl_mode: override_origin
    ttl: 5m
    cache_key:
      query: all
```

## 7. 第一版范围

实现：

- 第一条匹配生效；
- host/path/extension/method/header 匹配；
- `respect_origin`（默认）和 `override_origin`；
- 基础 cache key（host/path/query + Vary + `Accept-Encoding`）；其有效值必须符合上游 Transport 的线上协商与解压行为，细节见 Proposed D42；
- stale/background update/revalidate；
- URL/prefix/host/clear purge；
- 环境变量/文件配置。

暂不实现（标记 Proposed/Deferred）：

- 完整表达式语言；
- 正则匹配；
- `clamp` TTL 模式；
- query/header/cookie 自定义 cache key 白名单；
- Vary 规范化/passthrough/bypass 策略；
- cache tag purge；
- 在线规则 CRUD API。

这些能力在 `decisions.md` 中保留为待确认或后续阶段，不阻塞第一版。
