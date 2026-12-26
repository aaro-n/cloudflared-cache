# 2026-12-26 生产 Soak 部署与阶段判读（Pinepods + GoToSocial）

> 两台真实生产机的长期 soak（1-2 个月）起点记录。目标：0.1.0 发布决策的生产证据。
> 执行方式：维护者在 VPS 上按 AI 生成步骤执行；本文全部数字来自实测输出，推断处单独标注。
> 前置：`vps-repro-2026-12-26.md`（测试台 27 项）为同日更早的受控验证。
>
> **隐私处理**：真实主机名、用户名、内网地址与第三方代理域名均以占位符表示，未入库：
> `<pinepods-host>`（Pinepods 生产主机名）、`<gts-host>`（GTS 生产主机名）、`<s3-proxy-host>`
> （媒体 S3 公开代理域名）、`<testbed-host>`（测试台公网主机名）。镜像 digest/revision/Checksum
> 为公开构建标识，按仓库惯例保留。

## 0. 摘要

| 部署 | 位置 | 引擎健康 | 真实收益 | 定位 |
| --- | --- | --- | --- | --- |
| Pinepods（`<pinepods-host>`） | 生产机 A，应用部署目录 | ✅ 全程 warn=0 | 小（命中率 0~4%）但链路完整 | 功能验证机："自托管动态代理内容"用例成立 |
| GoToSocial（`<gts-host>`） | 生产机 B，应用部署目录 | ✅ 全程 warn=0 | 接近零（形态注定），缓存链路未闭环（CE 墙） | 安全验收机：真实联邦流量下零误存；T13 仍 Pending |

两台共同结论：**引擎正确性/稳定性/安全性全绿；收益大小由部署形态决定，不由引擎决定。**

## 1. 共同部署形态

- 镜像钉 digest：`ghcr.io/aaro-n/cloudflared-cache@sha256:66551b4d30b9075a5a7958e1c7971c494a523dd952a8ba2bf61db9d9f33ed4d2`（project revision `4b335241637e06b3dcd7016a0cf0146130abf34`，`cloudflared version 2026.12.2`，Checksum `46512680c5826f6400fca6687493961184ac4f047c37f530921e736f59ff4347`）。
- 配置模式：独立 YAML（`CLOUDFLARED_CACHE_CONFIG`）+ 站点目录（`sites_directory`），即 CFG-011 形态，`rules=N sources=standalone`。
- 日志：cloudflared console 走默认 info；cache 组件走独立文件日志（CFG-010，JSON debug，`logs/cache.log`），logrotate 周轮转（`copytruncate`）。
- 容器 `mem_limit 128m`；缓存/日志目录属主 `65532:65532`、`0700`。
- 配置无热加载：改 `sites-enabled/*` 后必须 `docker-compose up -d --force-recreate tunnel`（bind-mount 改动不会触发 compose 重建容器）。

### 1.1 主配置（两台同款）

```yaml
cache:
  enabled: true
  directory: /var/cache/cloudflared
  sites_directory: /etc/cloudflared/sites-enabled
  logging:
    level: debug
    output: file
    file: /var/log/cfc/cache.log
    format: json
```

## 2. Pinepods（<pinepods-host>）

### 2.1 站点规则（`sites-enabled/pinepods.yaml`，两条、两种 TTL 策略）

```yaml
rules:
  - name: pinepods-static-assets
    host: <pinepods-host>
    path_prefix: /
    extensions: [.wasm, .js, .css, .woff2, .png, .ico, .svg]
    methods: [GET]
    local_ttl: 1h

  - name: pinepods-image-proxy
    host: <pinepods-host>
    path_prefix: /api/proxy/image
    methods: [GET]
    # 不设 local_ttl：用源站的 public, max-age=86400（一天）
```

### 2.2 实测数据

终期快照（阶段收尾，4 对象）：

```
973 bypass / 60 invalidated / 8 miss / 4 committed / 2 ok / 1 hit；warn=0
reason: cookie 720, rule_unmatched 133, method_not_allowed 63, unsafe_method 60,
        upgrade 57, miss 8, origin_error 6, ok 4, content_encoding_present 4, closed 2, hit 1
```

匿名浏览脉冲后（同一日志累计，约 1 小时内）：

```
1002 bypass / 72 miss / 34 committed / 1 hit；warn=0；69 文件 1.9M（≈34 对象，body+metadata）
特征：脉冲期间 cookie 计数冻结（724→724）＝该批请求全部匿名；miss:committed ≈ 2:1，
      差额为 status_not_cacheable（源站非 200/203/204，按设计拒存）
```

### 2.3 发现：五层拦截链（全部实证）

重复请求到达引擎之前被逐层截胡，导致命中率结构性偏低：

1. 浏览器本地缓存（哈希资产 `max-age=31536000`；CF Browser Cache TTL 出口改写 `max-age=14400`）；
2. CF 边缘（静态扩展名默认缓存，`cf-cache-status: HIT/REVALIDATED`）；
3. **阿里云 ESA/CDN 前置层**（`server: ESA`、`via: ens-*`、种 `acw_tc`/`cdn_sec_tc` 安全 cookie → 引擎按 cookie 无条件 BYPASS；PNG→AVIF 转换亦在此层）；
4. 应用会话 Cookie（登录态 API 全部 BYPASS，正确）；
5. 源站 gzip（`content_encoding_present` 拒存，v1 identity-only）。

唯一真实命中路径：`/api/proxy/image`（源站自带 `public, max-age=86400`，无静态扩展名故 CF 边缘 DYNAMIC 放行）——MISS→committed→HIT 全链路验证通过。

### 2.4 判读

- 引擎层零缺陷：warn=0、重启恢复无损、两次意外"重启"经维护者确认为人工操作。
- 收益受限为部署形态问题：个人自用应用、无匿名访客、前置五层。
- `extensions` 规则模式（路径前缀 + 扩展名 + 强制 TTL）被验证为实用模式。
- `/api/proxy/image` 用例 = 本项目核心卖点（"CF 边缘不肯缓存的动态代理内容"）的正样本。

## 3. GoToSocial（<gts-host>）

### 3.1 部署与配置

拓扑：浏览器 → CF 边缘 → tunnel 容器（`cloudflare_tunnel`，与 gotosocial 同 compose 网络）→ gotosocial:8080 →（媒体走 S3 302 → CloudFront `<s3-proxy-host>`）。

站点规则演进（同日两阶段）：

```yaml
# 选项 A（首版）：默认尊重源站 no-cache，每次 If-None-Match 304 验证
rules:
  - name: gts-assets
    host: <gts-host>
    path_prefix: /assets
    methods: [GET]
    enabled: true
    anonymous_only: true

# 选项 B（现行）：TTL 内直接命中；到期条件验证，变了自动替换
# 在 A 基础上追加：
#    local_ttl: 1h
#    ignore_origin_no_cache: true
```

TTL 选 1h 的依据：GTS 资产文件名**不带内容哈希**（`base.css` 等稳定名），升级后同 URL 内容变、ETag 变；TTL 的唯一代价 = 升级后最长 1 小时陈旧窗口，到期验证自动纠正。与官方 nginx 建议（assets `expires 5m` + `public`，fileserver `private` 1 周）同构，1h 为知情选择。

### 3.2 路由与源站行为核实（GTS 上游 main 分支，2026-12-26 拉取）

- `internal/web/web.go`：全实例唯一 `StaticFS` 挂载点 = `/assets`（含 dist css/js、themes、Fork-Awesome 字体、svg、settings 面板的 js/css）。规则 `/assets` 前缀即覆盖 100% 静态资源，无遗漏路径。
- 帖子页（`/@:username` 等）显式 `Cache-Control: no-store` 中间件——GTS 明确禁止共享缓存，尊重。
- 源站直连（同网络内容器服务地址，绕过 CF 与 tunnel）实测 `/assets/dist/base.css`：`Cache-Control: no-cache`、强 `ETag`、`Last-Modified`、对 identity 请求**无** `Content-Encoding`。
- `/fileserver` S3 模式：302 + `Cache-Control: private`（302 不在状态码白名单 200/203/204 内；`private` 无条件拒存）→ **不可缓存，定论**。附件本体由 CloudFront 缓存。带凭证 API（如 `/api/v1/followed_tags`：Bearer + `no-store` + gzip + 私有数据）四重拦截，全部正确 BYPASS。

### 3.3 发现一：CF 边缘竞争（已解决）

css 属 CF 默认边缘缓存扩展名。边缘持有副本后，每个请求以 `If-None-Match` 条件再验证打向 tunnel → 引擎按 PD-14 对客户端条件请求无条件旁路（`reason=client_conditional`，26+ 次）→ **引擎被边缘架空**。

解法：CF Cache Rule（Hostname `<gts-host>` AND URI Path starts with `/assets` → **Bypass cache**）。生效实证：`client_conditional` 计数冻结在 36，此后零新增。测试台 t6 未暴露此问题的原因：t6 用 `.txt`（非默认缓存扩展名）且 WireMock 禁 gzip。

### 3.4 发现二：CE 墙（当前主要阻塞，链路未闭环）

判决实验（CF 规则生效后，经公网）：

```
curl -H 'Accept-Encoding: gzip'      → 200, content-encoding: gzip, vary: Accept-Encoding, x-cloudflared-cache: MISS
curl -H 'Accept-Encoding: identity' ×2 → 200, x-cloudflared-cache: MISS（两次），客户端响应无 content-encoding
引擎侧同时记录：miss 1→4、content_encoding_present 1→4、committed=0
```

事实链：

1. GTS 对 identity 请求不压缩（源站直连实测）；
2. 引擎原样转发收到的请求头（`cache/engine.go` L139-148，有 header 保留测试保证）；
3. identity 请求经 CF 到达引擎后，引擎看到的**源站响应**带压缩，且客户端（identity）最终收到的是解压后的响应。

推断（待 echo 判决确认）：**CF 边缘向 tunnel 转发时把请求 `Accept-Encoding: identity` 改写为 gzip 类值**；返回时 CF 对不接受 gzip 的客户端解压。判决实验（测试台 echo mapping 回显源站实际收到的 AE）：

```sh
curl -s -H 'Accept-Encoding: identity' https://<testbed-host>/t6/echo
# body 显示非 identity → 改写实锤；显示 identity → CF 无罪，另行排查
```

对策（若实锤，纯 CF 控制台）：Transform Rules → Modify Request Header：Hostname `<gts-host>` AND URI Path starts with `/assets` → **Static set** `Accept-Encoding: identity`。出口压缩由 CF 自动完成（对文本响应按客户端能力 gzip/brotli），压缩职责归 CF、存储职责归引擎。

附注：`docs/verification.md` 2026-12-26 测试台条目已记录"CF 边缘将 Accept-Encoding 统一改写为 `gzip, br`"（variant 稳定）——与本次推断方向一致，echo 判决将给出最终实锤。

### 3.5 发现三：安全旁路实证（本轮含金量最高的产出）

真实联邦/登录流量下（快照：763 bypass、warn=0）：`signature` 256（其他 fediverse 实例的 ActivityPub 抓取）、`authorization` 135（登录 API）、`method_not_allowed` 113、`rule_unmatched` 216（页面）、`upgrade` 6（WebSocket）——**全部正确旁路，零误存任何私有数据**。v1 的安全设计（凭证/条件/签名无条件旁路）在真实联邦环境得到验证。

### 3.6 判读

- 性能收益对"本部署形态"（S3+CloudFront 媒体、API/联邦为主、`/assets` 仅几百 KB）接近零，且为形态注定，非引擎缺陷。
- 项目对 GTS 的真实大用例是**本地存储模式**（官方文档建议反代缓存该场景），v1 因"URL 即访问凭证"隐私立场故意关闭 `/fileserver`（`assume_public_media` 禁设），属 v2 范围。
- T13 维持 Pending：`/assets` 链路因 CE 墙未闭环，待 echo 判决 + Transform Rule 后复测（identity 存储 + MISS→HIT 证据齐备方可关闭）。

## 4. 共同结论与定位

1. 引擎本体（正确性/稳定性/安全旁路）在两台生产机全绿——0.1.0 的信心基础。
2. 收益取决于部署形态：有效形态 = "贵的流量是匿名可缓存，且未被浏览器/边缘/CDN 提前消费"（Pinepods 图片代理 ✅；S3+CDN 的 GTS ❌）。
3. CF 隧道后部署 v1 的三道关卡（产品文档素材）：边缘抢静态扩展名（Bypass 规则让位）→ 源站压缩（identity-only 墙）→ CF 对 tunnel 请求的 AE 改写（待实锤，Transform Rule 可解）。
4. 产品定位与演进路线已记入 `docs/decisions.md` **D66（Proposed）**：不做 CF 规则全家桶替代（rewrite/redirect 免费额度已够、语义风险高、补丁面成本大）；差异化 = Custom Cache Key 等价能力（CF Enterprise 专属）+ 自有磁盘持久化（Cache Reserve 等价）+ CF 边缘不肯缓存的流量。演进优先级：① 压缩变体存储（AE gzip/br，本轮实测最大短板）；② 本地存储 GTS 的 media opt-in（`assume_public_media` 实现）；③ 运行时 PURGE。升 Accepted 需维护者确认。

## 5. 未决项（soak 起点欠账）

| 项 | 状态 | 动作 |
| --- | --- | --- |
| CF AE 改写判决 | 待执行 | 测试台 `curl -s -H 'Accept-Encoding: identity' https://<testbed-host>/t6/echo` |
| GTS `/assets` MISS→HIT 闭环 | 阻塞于上一项 | echo 实锤 → Transform Rule → 复测两连发 |
| 双源 DNS 检查（`<gts-host>`） | 待执行 | GTS 机未装 dig，用 `nslookup <gts-host> 1.1.1.1` / 公网国内递归各一次（判有无阿里前置） |
| soak 台账 | 运行中 | 两台各自每周 `soak-weekly.sh 2`；logrotate 周轮转后统计为近一周口径 |
| 测试台清理 | 暂缓 | 测试台机 `~/cf-cache` 测试残留（含 Token 的 compose/sites.yml、bash history） |

## 6. 运维备忘

- 每周台账：`bash soak-weekly.sh <phase>`（phase：Pinepods=2；GTS 选项 B=2）。统计口径 = `logs/cache.log` 自上次轮转以来；命中率分母 = hit+miss+committed（bypass/invalidated 不计入）。
- 升级源站后清陈旧缓存（无运行时 PURGE）：`docker-compose stop tunnel && sudo rm -rf cache/* && docker-compose start tunnel`。
- 引擎日志无路径（隐私设计，仅 `host` + 16 位 `cache_key_hash`）；哈希确定性可正向关联（单发请求看新增哈希）。
- 判读红线：`cf-cache-status: HIT/REVALIDATED` 时 `x-cloudflared-cache` 为 CF 缓存重放不可信；统计以 `logs/cache.log` 为准。
