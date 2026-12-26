# AI 配置生成指南（供任意 AI 代理生成/修改缓存配置）

目标读者：被要求"给某个网站启用 cloudflared-cache"的 AI 代理。读完本文件即可生成正确配置，无需读源码。字段语义的完整权威版在 [`config-reference.md`](config-reference.md)；本文是它的操作子集 + 硬规则。

## 0. 生成前必答的三个问题

1. **要缓存的路径是公开静态内容吗？**（CSS/JS/字体/图片/构建产物 → 是；API、HTML 后台、按用户返回的内容 → 否）
2. **源站带什么缓存头？** 有 `Cache-Control`/`ETag` → 语义以源站为准，规则 TTL 只是回退；源站 `no-cache` → 每次仍会 304 验证（省 body 传输，不省请求数）。
3. **有没有凭据/隐私路径混在里面？** 登录页、会话 API、`/fileserver` 类用户文件 → 一律不进规则。

## 1. 模型速览（30 秒）

- 默认关闭：`enabled: true` + **至少一条规则**才工作；未匹配请求一律 BYPASS 透传。
- 只缓存规则匹配的 **GET**（HEAD 按设计不读写缓存，规则里只写 `methods: [GET]` 即可）。
- **第一条匹配的规则生效**，顺序即优先级；每条规则必须含 `path_prefixes` 或 `paths`。
- 三种来源：env 简单模式 / YAML（主配置 `cache:` 或独立文件）/ `sites_directory` 站点目录；优先级 **默认 < 主配置 < 独立文件 < 环境变量（逐字段）**。
- **规则来源互斥**（CFG-004）：简单 env 规则变量、`TUNNEL_CACHE_RULES`、`TUNNEL_CACHE_RULES_FILE`、独立 YAML 文件四者只能用一个，混用 → 缓存被禁用。
- 安全默认**内建、无需配置**：带 Authorization/Cookie/Signature 的请求、Range/206、非 AE `Vary`、`no-store`/`private`、带 `Set-Cookie` 的响应全部自动旁路。
- 配置错误不会弄坏隧道：D55 语义 = 禁用缓存 + 一条静态 WARN，cloudflared 继续跑。修改配置后**必须重启**（无热加载）。

## 2. 匹配语义（易错点）

| 项 | 规则 |
| --- | --- |
| hosts | 大小写不敏感；支持 DNS 名 / IPv4 / `[IPv6]`，可带端口；**不支持 `*.example.com` 通配符**，单独 `*` 匹配所有 host |
| path_prefixes | 按路径边界：`/assets` 匹配 `/assets` 与 `/assets/...`；`/assets/` 不匹配 `/assets` |
| paths | 精确匹配 |
| extensions | 可选附加过滤，如 `[.css, .js, .woff2]` |
| request_headers | 全部命中才匹配（可选，进阶） |

## 3. 禁设字段（写了就禁用**整个**缓存，D55 `config_unsupported`）

AI 生成配置的硬规则：以下字段**一个都不要出现在输出里**（包括显式 `false`/`0`）。

| 字段 | 触发条件 |
| --- | --- |
| `probe`（全局或规则内任何字段） | 显式设置 |
| `admin`（enabled/listen/token_file） | 显式设置 |
| `metrics` | 显式 `true` |
| `x_cache_header` | 显式 `true`（旧 X-Cache，已废弃） |
| `stale.serve_on_origin_error` / `stale.allow_500` | 显式 `true` |
| **`stale.max_stale`** | **任何显式设置（包括 false）** |
| **`memory_index_budget`** | **任何显式设置** |
| 规则内 `allow_cookie_public` / `assume_public_media` | 显式 `true` |
| 规则内 `cloudflare_ttl` | 任何非空值 |
| 规则内 `anonymous_only` | 显式 `false`（保持默认 `true`，整个字段别写） |

## 4. 高风险字段（可用，但必须用户明确要求才写）

- `ignore_origin_no_cache: true`：覆盖源站 `no-cache`，把"每次验证"变成"TTL 内直接命中"。**一致性/隐私代价由用户承担**——除非用户显式提出，否则不要生成；生成时必须在配置里加注释说明覆盖了源站语义。

## 5. 可用字段速查

**env 简单模式**（单站点最快）：`TUNNEL_CACHE_ENABLED` + `TUNNEL_CACHE_HOSTS` + `TUNNEL_CACHE_PATH_PREFIXES`（或 `PATHS`）+ 可选 `EXTENSIONS`/`TTL`/`GRACE`/`KEEP`。

**YAML 全局**：`enabled`、`directory`、`max_size`、`max_object_size`、`min_free_bytes`、`durability`、`defaults.{ttl,grace,keep}`、`logging.{level,output,file,format}`、`sites_directory`、`observability.{status_header,redact_host}`。

**YAML 规则**（主/独立文件，嵌套式）：`name` + `match.{hosts,path_prefixes,paths,extensions,methods}` + `cache.{enabled,ttl,grace,keep,ignore_origin_no_cache}`。

**站点文件**（`sites_directory` 内）：只写顶层 `rules:`，规则字段用扁平式 `name/host/hosts/path_prefix/…/local_ttl`，支持注释；ASCII 序加载、拒绝符号链接、追加在主规则之后（最低优先级）。

## 6. 生成模板

### 6.1 单站点（env 模式，Compose）

```yaml
environment:
  TUNNEL_CACHE_ENABLED: "true"
  TUNNEL_CACHE_HOSTS: "www.example.com"
  TUNNEL_CACHE_PATH_PREFIXES: "/static/,/assets/"
  TUNNEL_CACHE_EXTENSIONS: ".css,.js,.mjs,.woff2,.webp"
  TUNNEL_CACHE_TTL: "10m"
  TUNNEL_CACHE_GRACE: "1m"
  TUNNEL_CACHE_KEEP: "24h"
```

### 6.2 单应用多路径（独立 YAML，`CLOUDFLARED_CACHE_CONFIG` 指向）

```yaml
cache:
  enabled: true
  directory: /var/cache/cloudflared
  rules:
    - name: public-static
      match:
        hosts: [social.example.com]
        path_prefixes: [/assets/]
        methods: [GET]
      cache:
        enabled: true
        ttl: 5m        # 源站发 no-cache 时此 TTL 不生效，仅省 body 传输（304）
        grace: 1m
        keep: 1h
```

### 6.3 多站点（sites-enabled 目录）

`cache.yaml`：`cache: {enabled: true, directory: /var/cache/cloudflared, sites_directory: /etc/cloudflared-cache/sites-enabled}`；
每个站点一个文件如 `gts.yaml`：

```yaml
rules:
  # GoToSocial 静态资源：匿名 GET，5 分钟
  - name: gts-assets
    host: social.example.com
    path_prefix: /assets/
    methods: [GET]
    local_ttl: 5m
```

## 7. 修改现有配置

- 环境变量逐字段覆盖 YAML 同名字段，不影响其他字段；规则本身是整体替换（显式 `rules: []` = 清空）。
- 站点规则永远排在主/独立/env 规则之后；要给某站点高优先级就放进主 YAML。
- 改完重启进程/容器。

## 8. 输出前自检清单（逐项核对）

- [ ] `enabled: true` 且至少一条规则
- [ ] 每条规则含 `path_prefixes` 或 `paths`；hosts 没用 `*.example.com`
- [ ] §3 禁设字段一个都没出现；`anonymous_only` 整个未写
- [ ] `ignore_origin_no_cache` 只在用户显式要求时出现且带注释
- [ ] 规则来源没有混用（env 简单变量 / RULES / RULES_FILE / 独立文件四选一）
- [ ] 提醒用户：修改后需重启；验证方法 = 响应头 `X-Cloudflared-Cache: HIT|MISS|BYPASS` + 启动日志 `cache configuration loaded`（若出现 `cache_disabled` WARN 说明配置有问题，按 reason/field 回查）
