# PD-01 / PD-02 / Variant Lookup 专项审查

- 审查性质：**只读专项架构审查**。不是决策、不是编码授权、不修改任何现有文档或状态。
- 基线：`cf55a72d1a414d03c46c296703402f161406e163`（`Implement D50 fixed scheme identity`）。
- 审查边界：未修改 Go 源码/测试/补丁/`architecture.md`/`requirements.md`/`decisions.md`/`decision-register.md`/R-01/R-02/T4 文档；未提交、未推送；未开放 HIT/MISS；未启动 T4-T7。
- 证据标记：
  - **[L]** 本地源码或本地仓库文档直接证实。
  - **[D]** 官方公开资料/标准库源码证实。
  - **[I]** 基于源码的推论，仍需实测。
  - **[A]** 未验证假设。
- **重要区分**：`docs/review/project-implementation-audit.md` 中的“建议 AE-only / 简化 T4”属于审查建议，不是 Accepted 决策；本报告不把该建议当作已批准事实。

---

## 1. 当前实现事实

### 1.1 决策状态与代码行为的分离

| 项 | 当前状态 | 事实 |
| --- | --- | --- |
| D13 隐式 `Accept-Encoding` | **Accepted** | 即使源站没有 `Vary: Accept-Encoding`，缓存 variant 也必须区分有效 AE 协商。**[L]** `decisions.md:115-119` |
| D42 / D42b | **Accepted** | 缺失/空 AE 请求旁路；非空 AE 按规范化完整协商指令构造变体；响应 CE 需独立检查；存储 Transport 交付的原样字节；HIT 二次检查可接受性；未知编码实现策略旁路。**[L]** `decisions.md:274-338` |
| D50 | **Accepted** | Base Key 使用固定 `keySchemeToken="https"`、`keyDefaultPort="443"`、`baseKeyVersion="v2"`；XFP 不参与身份。**[L]** `decisions.md:377-393`；`cache/key.go:23-33,107-175` |
| PD-01 Vary 范围 | **proposed** | 选项 A 完整 Vary；选项 B AE-only + 非 AE Vary 旁路。登记册推荐 A，但**未 Accepted**；正式 Accepted 前不得进入 lookup/store/HIT。**[L]** `decision-register.md:49-67` |
| PD-02 CE 支持集合 | **proposed** | 登记册推荐 identity + gzip；`Content-Encoding: identity` 不当作正常编码存储；br/deflate/zstd 旁路。**未 Accepted**。**[L]** `decision-register.md:78-96` |
| PD-13 多行 AE | **proposed** | 推荐按 RFC 9110 §5.3 合并后严格解析；不能安全解析则旁路；需固定 Go 版本实测。当前实现选择多字段 AE 全部旁路。**[L]** `decision-register.md:327-345`；`cache/policy.go:223-242` |
| R-01 Variant 元数据 | **decision material，不是决策** | 记录 `meta/<key>.json` 无 variant 维度；条件性推荐方案 A（每 Variant 独立元数据）。**未被接受**，T4a 不得自行选择。**[L]** `r01-pd01-variant-metadata-options.md` |
| 当前 HIT/MISS | **关闭** | T2/T2b/T3d 只计算并丢弃候选；`cacheCandidate()` 不是 HIT 谓词。**[L]** `cache/pipeline.go:30-42`、`cache/engine.go:141-158` |

### 1.2 当前代码真实行为

| 环节 | 当前行为 | 代码位置 |
| --- | --- | --- |
| 请求 AE 准入 | AE 缺失/空/多字段/重复/非法/超预算 → BYPASS；非空单字段 → 规范化 `aeCanonical` | `cache/policy.go:219-242`；`cache/acceptencoding.go:62-119` |
| Base Key | `SHA-256("v2\n" + host + "\n" + port + "\n" + "https" + "\n" + escapedPath + "\n" + rawQuery)`；不含 method/Vary/AE | `cache/key.go:134-154` |
| 请求阶段可用信息 | eligible 请求已带 `acceptEncoding` 与 `aeCanonical`；**没有**响应 Vary 名称 | `cache/policy.go:46-57,123-129`；`cache/key.go:45-54` |
| 响应 Vary 解析 | 解析 Vary，去重、小写、排序；`Vary:*` → never store；非法成员 → unsupported；显式 `Accept-Encoding` 被移除（隐式维度已存在） | `cache/vary.go:50-91` |
| Variant Hash | `variantHashVersion="v1"`；维度 = 显式 Vary 名称 + 固定隐式 `accept-encoding`；先预算（8 KiB），后 Hash；保留 presence/缺失 vs 空 | `cache/vary.go:107-147,152-181,277-307` |
| Variant 计算时机 | **仅在 origin 返回后**，T3d 管线内计算；结果丢弃，不 lookup/store | `cache/variant_runtime.go:49-78`；`cache/engine.go:141-158` |
| `cacheCandidate()` | 要求 variant usable、admission candidate、freshness 可判定、snapshot ready；**仍不是提交许可** | `cache/pipeline.go:34-42` |
| 响应 CE 准入 | 当前任何非空 `Content-Encoding`（含 `identity`/`gzip`）→ `undecidable`；空值也是 `undecidable` | `cache/response_admission.go:181-195` |
| 响应快照 CE | 过滤前发现任何 `Content-Encoding` 或 `resp.Uncompressed` → 不产生快照 | `cache/response_snapshot.go:104-114` |
| Trailer | T3a 声明/条目/未知三态；T3c 空 map pending，T5 必须 EOF 后复查 | `cache/response_admission.go:224-249`；`cache/response_snapshot.go:152-175` |
| `Vary: Host` | `parseVaryNames` 返回 `host`；variant 计算只查 `req.Header`，Host 已被 Go server 提升/移除，故按 missing 处理 | `cache/vary.go:270-275`；`cache/variant_runtime.go:68` |
| 304 | 未实现；只有文档计划（保留 Body、合并头、200 替换） | `docs/architecture.md` §10；`docs/implementation-plan.md:680-685` |
| T4 | 未实现；计划中被 R-01/R-02 阻断 | `docs/review/t4-implementation-plan.md` §0,§3.2 |

### 1.3 关键事实：AE-only 仍然有多 Variant

即使 PD-01 选择 B（AE-only），同一 Base Key 仍然可能有多个对象，因为 D13/D42 已接受 `Accept-Encoding` 为隐式维度。**PD-01 B 不是“单对象”，而是“变体身份只由 AE 决定”**。**[L]** `r01-pd01-variant-metadata-options.md:24-30`

因此：

- `baseKey || variantHash` 仍然成立；
- 也仍然需要处理“同一 Base Key 多 Variant”的存储、过期、淘汰、304；
- 其中“对象管理”（数量上限/统计/按 Base Key 清理/聚合淘汰）仍需单独设计，见 §5.7；这不是“查找”问题；
- AE-only 消除的是**非 AE Vary 候选查找**，不是多 Variant 本身。

### 1.4 关键事实：请求阶段能否计算 Variant

| 方案 | 请求阶段是否具备计算条件 | 原因 |
| --- | --- | --- |
| AE-only | **可以** | `aeCanonical` 已在 T2 请求准入得到；variant hash 只需 Base Key + 隐式 AE。**[L]** |
| 完整 Vary | **不可以单独计算** | 必须知道响应曾使用哪些 Vary 名称；请求本身不知道。**[L]** |
| `Vary: Host` | 需要特殊处理 | Host 不在 `req.Header`，而在 `req.Host`；且 Base Key 已含规范化 host/port，但不等于 raw Host 语义。**[D]/[L]** |

---

## 2. 本地参考源码依据

### 2.1 目录盘点

| 项目 | 绝对路径 | 提交 | 本轮使用的源码 |
| --- | --- | --- | --- |
| Nginx | `/home/li/cloudflared-cache/references/nginx` | `e76b6746c92d8b1167f361977032d123f8f92393` | `src/http/ngx_http_file_cache.c`、`src/http/ngx_http_cache.h`、`src/http/ngx_http_upstream.c` |
| Squid | `/home/li/cloudflared-cache/references/squid` | `76d813169215a82dea60b8a0820d0b100120263e` | `src/store.cc`、`src/http.cc`、`src/store_key_md5.cc`、`src/client_side.cc` |
| Apache Traffic Server | `/home/li/cloudflared-cache/references/trafficserver` | `5dd1476b52b7f62573817fa8435dd928c4565d06` | `src/iocore/cache/HttpTransactCache.cc`、`src/iocore/cache/P_CacheHttp.h` |
| Varnish | `/home/li/cloudflared-cache/references/varnish-cache` | `0038dd19804fd92cd8bd4bfe92e5a515a57d5e8e` | `bin/varnishd/cache/cache_hash.c`、`cache_vary.c`、`cache_obj.c` |

补充：`/home/li/cloudflared-cache/references/varnish` 是同一项目的新树（`bin/vinyld/`），本轮未重复研究；结论以经典树为主。**[L]**

### 2.2 Nginx：主键 + 读 Vary 头 + 二次键

- `src/http/ngx_http_upstream.c:5534-5608` `ngx_http_upstream_process_vary`：
  - `Vary:*` 直接 `u->cacheable = 0`；
  - 多字段 Vary 拼接；
  - `vary.len > NGX_HTTP_CACHE_VARY_LEN (128)` 直接不可缓存。
- `src/http/ngx_http_cache.h:128-144` 文件头含 `vary_len/vary[128]`、`variant[16]`。
- `src/http/ngx_http_file_cache.c:1125-1170` `ngx_http_file_cache_vary`：
  - `variant = MD5(main key + lowercase(vary names) + normalized values)`；
  - 只对 `Accept-Charset`/`Accept-Encoding`/`Accept-Language` 规范化，其他头保留原值。
- `src/http/ngx_http_file_cache.c:547-620` `ngx_http_file_cache_read`：
  - 先按主键打开，读文件头；
  - 若 `h->vary_len`，用请求计算 `c->variant`，与 `h->variant` 比较；不匹配 → `ngx_http_file_cache_reopen`。
- `src/http/ngx_http_file_cache.c:1277-1306` `ngx_http_file_cache_reopen`：以 `c->variant` 作为二次键重新 open。
- `src/http/ngx_http_file_cache.c:1376-1421` `ngx_http_file_cache_update_variant`：处理二次键/主键回退。

**机制本质**：Base Key 主记录是“发现锚点”，其文件头携带 Vary 定义和首个 variant；其他 variant 以 variant hash 为独立键。请求不需要预先知道 Vary，先读主记录即可。

**代价/风险 [I]**：主记录被淘汰而 variant 记录仍在时，后续请求可能无法发现这些 variant；Nginx 用 `update_variant`/LRU 管理该特例，逻辑并不简单。对本项目是否可接受需单独评估。

### 2.3 Squid：Vary marker + vary mark 进入 key

- `src/http.cc:552-580` `assembleVaryKey`：按 Vary 头名取值，输出 `name="value"` 形式；`Vary:*` 输出 `*`。
- `src/http.cc:940-981`：有 Vary 时计算 `varyMark`；`*` 标记 `ENTRY_REVALIDATE_ALWAYS`；无法构造时 `makePrivate`/`varyFailure`。
- `src/store.cc:665-737` `StoreEntry::adjustVary`：
  - 对象有 `vary_headers` 时，创建独立 “vary marker” StoreEntry（内部对象）；
  - marker 记录 Vary 头，作为 Base URL 下的发现入口；
  - 具体 variant 的 key 由 `storeKeyPublicByRequestMethod` 计算，`request->vary_headers` 混入 MD5（`store_key_md5.cc:115-136`）。
- `src/client_side.cc:3422-3475` `varyEvaluateMatch`：先找 marker/基础对象，再计算 vary mark 并匹配。

**机制本质**：一个 Base Key 对应一个 marker 对象（manifest-ish），marker 指向/决定 variant key；请求通过 marker 的 Vary 定义计算自己的 variant。

**代价/风险 [I]**：Squid 把 marker 做成一个伪 HTTP 对象，生命周期、锁、私有/共享语义都要复用 StoreEntry；对 Go 项目属于额外抽象，不一定值得。

### 2.4 ATS：alternate vector + quality match

- `src/iocore/cache/HttpTransactCache.cc:182-279` `SelectFromAlternates`：
  - 缓存对象带 alternate vector；
  - 对每个 alternate 计算 `calculate_quality_of_match`；
  - 选 quality 最高且 fresh 的 alternate。
- `HttpTransactCache.cc:304-430` `calculate_quality_of_match`：综合 `Accept`/`Accept-Charset`/`Accept-Encoding`/`Accept-Language` 与 cached request/response。
- `HttpTransactCache.cc:1203-1301` `CalcVariability`：
  - 遍历对象 Vary 列表；
  - `Vary:*` → `Variability_t::ALL`，不从缓存提供；
  - 对每个 Vary 字段比较当前请求与缓存请求头；
  - 未识别字段注释明确说“目前按 `*` 等价处理”。
- `src/iocore/cache/P_CacheHttp.h:37`：`CacheHTTPInfo alternate`；`CacheHTTPInfoVector` 保存多个 alternate。

**机制本质**：Base 对象自带 alternate 列表（manifest），查找时逐项 quality/Vary 匹配。功能最强，但需要保存 cached request/response 头、quality 计算、alternate vector 管理。

**代价/风险**：对本项目过重；可借鉴“Base 对象自带候选列表”这一形态，不照搬 ATS 的 quality 体系。**[I]**

### 2.5 Varnish：objecthead 下多 objcore + Vary string 匹配

- `bin/varnishd/cache/cache_hash.c:510-586` `HSH_Lookup`：
  - 在 `objhead` 下遍历 `objcs`；
  - 对每个非 busy/非 dying 对象执行 `hsh_vry_match`；
  - `vary` 不匹配则 `strangelove++` 并继续；
  - 匹配则返回 HIT；无匹配则插入 busy object。
- `bin/varnishd/cache/cache_vary.c:80-177` `VRY_Create`：
  - 把 Vary 头名和请求值编码为二进制 vary string；
  - 只做首尾空白裁剪，不做 q=foo  gymnastics。
- `bin/varnishd/cache/cache_vary.c:290` `VRY_Match`：请求与存储的 vary string 比较。
- `bin/varnishd/cache/cache_obj.c:30-81`：objcore 生命周期；Vary 是对象属性 `OA_VARY`。

**机制本质**：Base Key 的 `objhead` 下挂多个 objcore；每个对象自带 Vary 匹配串；查找时在 base bucket 内逐个 `VRY_Match`。这是一个**内存中的候选列表**，磁盘对象各自自描述，不需要单独的 mutable manifest 文件。

### 2.6 参考实现对照小结

| 机制 | 代表 | 请求阶段是否需预知 Vary | 存储/索引额外结构 | 适合本项目 |
| --- | --- | --- | --- | --- |
| 主键锚点 + 二次键 | Nginx | 否（先读主记录） | 主记录必须存在；variant 独立键 | 完整 Vary 的备选 |
| Vary marker | Squid | 否（先读 marker） | 额外 marker 对象 | 过重 |
| alternate vector | ATS | 否（对象自带列表） | 对象内 vector + cached headers | 过重 |
| objecthead + Vary string | Varnish | 否（bucket 内遍历） | 内存候选列表 | 完整 Vary 的最佳借鉴 |
| 请求 AE 直接算 key | 本项目（AE-only） | **是（无需 Vary）** | **无** | **推荐 v1** |

---

## 3. PD-01 两种方案对比

### 3.1 方案 A：完整 Vary

**要解决的问题**

1. 请求阶段如何知道要参与匹配的字段？——不能单独知道，必须读取已有对象的 Vary 定义。
2. 如何从 Base Key 找候选？——需要主记录锚点、marker、alternate vector 或内存候选列表。
3. 如何计算 Variant 身份？——按候选对象的 Vary 名称集合计算；不同候选可能有不同 Vary 集合。
4. 多 Variant 存储/索引？——每个 Variant 独立元数据或 Base Key manifest。
5. 候选上限？——必须限制每 Base Key 的候选数，避免无界扫描/变体爆炸。
6. 304 更新与 Vary 变化？——Vary 变化可能改变身份；304 无 Body，不能创建新表示。
7. 缺失/重复/多字段行/顺序？——需要统一定义；当前 `parseVaryNames` 已做部分，但完整 Vary 需逐头规范化。
8. `Vary:*`——不存储（当前已做）。
9. `Vary: Host`——特殊处理（见 §6）。
10. 与隐式 AE 的关系——AE 永远是隐式维度；显式 `Vary: Accept-Encoding` 去重。

**方案 A 的必然成本 [L]/[I]**

- 必须引入至少一种“Base Key → 候选”结构：Nginx 主记录、Squid marker、ATS alternate vector、Varnish objecthead list。
- 必须有候选上限、并发/原子更新、损坏恢复、304 Vary 变化处理。
- T4 的 metadata 不能是“每 Base Key 一个文件且无 variant 维度”；R-01 必须解决。
- 需要新增大量测试：不同 Vary 集合、候选不匹配、候选上限、Vary 变化、304、重启恢复。
- 必须解决 `Vary: Host` 和 `Vary: <未识别头>` 的规范化/拒绝策略。

**优点**

- 支持源站任意合法 Vary；命中率更高；对 `Accept-Language`、`User-Agent` 等静态资源变体友好。
- 有成熟实现可借鉴（Nginx/Squid/ATS/Varnish）。

### 3.2 方案 B：AE-only + 非 AE Vary 旁路

**策略定义（建议）**

- 响应没有任何 `Vary`：允许存储；身份仍由隐式 AE 决定。
- `Vary` 仅含 `Accept-Encoding`（可重复/多字段/大小写）：允许存储；显式 AE 去重，隐式 AE 仍参与。
- `Vary` 含任何非 AE 字段（含 `Host`、`Accept-Language`、`User-Agent`、`Cookie` 等）：**不存储（BYPASS）**。
- `Vary: *`：不存储。
- 非法 Vary 成员：不存储。
- 请求 AE 缺失/空/多字段/非法：请求阶段 BYPASS（D42/PD-13）。

**逐条回答任务中的 10 个问题**

| # | 问题 | AE-only 下的处理 | 依据/说明 |
| --- | --- | --- | --- |
| 1 | 没有 Vary 响应头 | 允许存储；仍按隐式 AE 分区 | D13/D42 已接受；当前 `parseVaryNames` 返回空，Hash 仍插入 AE `[L]` |
| 2 | `Vary: Accept-Encoding` | 允许存储；显式 AE 被 `parseVaryNames` 去重，隐式 AE 仍参与 | 当前实现已如此 `[L]` |
| 3 | `Vary: Accept-Encoding, Accept-Language` | **不存储/BYPASS**；去掉 AE 后仍有非 AE 名称 | AE-only 策略；完整 Vary 才需保存 language 候选 |
| 4 | `Vary: Host` | **不存储/BYPASS**，直到专门决策 | Host 不在 `Header`，且 Base Key 不等价 raw Host；见 §6 `[D]/[L]` |
| 5 | `Vary: *` | 永不存储；所有请求 BYPASS | CACHE-003；当前 `varyNeverStore` `[L]` |
| 6 | AE 缺失/空/identity/gzip/br | 缺失/空 → 请求 BYPASS；identity/gzip 为不同 canonical AE；br 是否可存由 PD-02 决定 | D42；PD-02 `[L]` |
| 7 | 请求头重复字段/多字段行 | AE 多字段/重复/冲突 → BYPASS；不合并、不猜测 | D42/PD-13；当前 `requestAcceptEncoding` `[L]` |
| 8 | 响应 CE 与请求 AE 是否一致 | 存储前检查 CE 可接受性；HIT 时二次检查；不一致 → 拒绝存储或 MISS | D42b 五项契约 `[L]` |
| 9 | 同 Base Key 是否允许多个编码 Variant | **允许**；identity/gzip（及未来 br）各自独立 | D13/D42；AE-only 不是单对象 `[L]` |
| 10 | 304 如何保持 Variant 身份 | 304 不提供新 Body；CL 不通过 304 更新；CE 更新受项目完整性策略约束；同一 AE 保持同一 variant；若 Vary 新增非 AE → 旧对象不再参与 HIT（项目支持范围限制） | RFC 9111 §4.3.4；项目策略见 §7.5/§7.6 `[L]` |

**关键结论**

- **AE-only 不需要候选查找**：variant hash 只依赖请求 `aeCanonical`，请求阶段即可计算 `baseKey || variantHash`。
- **AE-only 仍然支持多个编码 Variant**：identity、gzip（若 PD-02 允许）等各自独立；不是一个 Base Key 只能一个对象。
- **AE-only 对非 AE Vary 的安全策略是“不存储”，不是“忽略 Vary”**：不会把不同语言/不同 Host 的内容错误共享。
- **没有 Vary 的响应仍按 AE 分区**：D13/D42 已要求；这会让同一 URL 在不同 AE 下产生多个对象，但这是已接受语义。

### 3.3 AE-only 是否满足当前项目目标

| 维度 | 判断 | 依据 |
| --- | --- | --- |
| GoToSocial `/assets` | 很可能满足 | 文档只记录 `no-cache` + ETag；未记录 `Vary: Accept-Language` 等。**[L]** `docs/gotosocial.md:7-25` |
| `/fileserver` 本地存储 | 很可能满足 | 无 Cache-Control/ETag/Last-Modified；通常不按语言/UA 变体。**[L]** `docs/gotosocial.md:26-54` |
| 通用静态站点 | 条件满足 | 若源站使用 `Vary: Accept-Language`/`User-Agent`，AE-only 会旁路，命中率下降但不错误。**[I]** |
| 证据充分性 | **不足** | 尚缺真实 Vary 分布采样；E-002/E-003 是证据工具，但本报告未看到已完成的分布结论。**[A]** |

**结论**：AE-only **在协议正确性上可行**，但“满足当前项目目标”目前是**有条件的**：需要真实响应采样证明主要目标路径没有非 AE Vary；否则只能保证安全，不能保证命中率。

### 3.4 协议语义反例

- **不会出现“错误共享”反例**，前提是严格执行“非 AE Vary → 不存储”。旁路不是协议违规；共享缓存可以选择不存储它无法安全变体的响应。
- **会出现“命中率损失”反例**：源站对同一 URL 按 `Accept-Language` 返回不同内容，AE-only 全部旁路；这是性能问题，不是正确性问题。
- **源站不发 Vary 但实际按其他头变化**：缓存无法知道，属于源站违反 HTTP 语义；不是 AE-only 特有的问题。**[A]**
- **`Vary: Host`**：不能简单归入“非 AE Vary → 旁路”之外；它需要单独确认，见 §6。
- **304 Vary 变化**：若 304 新增非 AE Vary，AE-only 应让旧对象不再参与 HIT（`[项目支持范围限制]`，非 RFC 强制失效），否则旧 AE 对象可能被继续使用；这是本项目的保守策略，不是可选优化。**[L]**

### 3.5 是否与 D42 冲突

**不冲突。**

- D42 要求隐式 AE、完整协商指令、CE 独立可接受性检查、存储 wire 表示、HIT 二次检查；AE-only 全部保留。
- D42 没有要求支持非 AE Vary；PD-01 B 是对 Vary 维度的缩小，不是对 AE 契约的改变。
- 但 `requirements.md` CACHE-003 写“支持 `Vary`”；若按字面理解为完整 Vary，AE-only 需要 PD-01 Accepted 或 RCP 明确“v1 只支持 AE，其他 Vary 旁路”。**[L]** 不得静默把 CACHE-003 解释为 AE-only。

### 3.6 对现有 Variant 设计的调整

**保留**

- `acceptencoding.go` 的严格解析与 canonical form。
- `vary.go` 的 `parseVaryNames`（仍用于检测非 AE Vary 并拒绝）。
- `variantKeyForCanonicalAE` 的 Hash 结构；AE-only 时 `explicitNames` 始终为空。
- `variantHashVersion` 字段；但需定版/必要时升级。

**缩小**

- 不再为任意 Vary 名称维护候选索引/manifest。
- T3a/T3c 增加策略：解析出的显式 Vary 名称（去掉 AE 后）非空 → 不存储。
- `Vary: Host`、`Vary: *`、非法 Vary 一律不存储。
- 304 时 Vary 变化检测：若新增非 AE Vary，旧对象不再参与 HIT（项目策略）；不更新为新的 AE 对象。

**新增（必须）**

- CE 可接受性检查（PD-02）和 HIT 二次检查。
- 304 Vary 变化处理。
- 每 Base Key 的 AE 变体数量上限/轻量计数（即使不需要候选扫描）；设计见 §5.7。

---

## 4. PD-02 支持范围分析

### 4.1 当前事实

- 当前 T3a：`Content-Encoding` 缺失才继续；任何非空（含 `identity`/`gzip`/多字段/链）→ `undecidable`。**[L]** `cache/response_admission.go:181-195`
- 当前 T3c：过滤前发现 CE 或 `resp.Uncompressed` → 不产生快照。**[L]** `cache/response_snapshot.go:104-114`
- 因此**当前实现实际只可能缓存无 CE 的响应**；任何 gzip/br 响应都不会成为候选。**[L]**

### 4.2 候选支持集合

| 方案 | 支持 | 拒绝/旁路 | 优点 | 缺点 | 推荐度 |
| --- | --- | --- | --- | --- | --- |
| CE-0：仅无 CE | 无 CE（identity 表示） | 任何 CE 头，包括 `identity`/`gzip` | 最简单、最安全 | gzip 静态资源几乎无法缓存，命中率可能很低 | 最低 |
| CE-1：无 CE + gzip | 无 CE（identity 表示）；单值 `gzip` | `br`/`deflate`/`zstd`/未知/多值/链/显式 `Content-Encoding: identity`（BYPASS，见 §4.4） | 覆盖常见压缩；Go/Transport 对 gzip 事实已调查（D42a） | 需要 CE 可接受性检查、HIT 二次检查；gzip wire 字节存储 | **建议 PD-02 优先评估** |
| CE-2：identity + gzip + br | 同上 + 单值 `br` | deflate/zstd/未知/多值/链 | 覆盖现代浏览器/Edge br | 需要 br 存储/回放验证；无本地实测；实现支持范围扩大 | 暂不推荐 v1 |
| CE-Full：任意合法链 | 任意可解析 CE 链 | 非法/未知策略 | 理论最完整 | 需要完整 CE 链解析、逐编码可接受性、测试矩阵爆炸 | 不推荐 |

> 注意：登记册 PD-02 的推荐是 CE-1（无 CE + gzip，br/deflate/zstd 旁路）；该推荐**未 Accepted**。本报告与推荐方向一致。显式 `Content-Encoding: identity` 不属于“identity 表示”，按 RFC 9110 §8.4 一律 BYPASS（见 §4.4）。**[D]**

### 4.3 与 Variant 身份的关系

**必须区分两件事：**

1. **Variant Key**：回答“这个响应能否与另一个请求共享”。按 D42，AE-only 下由请求的 canonical AE 决定，**不由响应 CE 决定**。
2. **Response CE 可接受性**：回答“这个响应能否返回给当前客户端”。由响应 CE 与请求 AE 的匹配决定。

因此：

- 存储元数据必须记录 **representation**（wire CE，例如 `identity`/`gzip`）和 Body 字节数/哈希。
- HIT 时必须二次检查存储 CE 是否被当前请求 AE 接受；不接受则 MISS/旁路。
- 不能因为“Key 相同”就跳过 CE 检查。**[L]** D42b 五项契约。

### 4.4 CE 检查规则（建议，待 PD-02）

| 情况 | 建议 |
| --- | --- |
| 无 `Content-Encoding` | 视为 identity 表示；允许（前提 AE 接受 identity，默认接受） |
| `Content-Encoding: identity` 显式单值 | **旁路（BYPASS）**；**不等于“无 CE”**。RFC 9110 §8.4：`identity` 保留给 Accept-Encoding，SHOULD NOT 出现在 Content-Encoding。当前代码为 `undecidable`，与建议一致 |
| `Content-Encoding: gzip` 单值 | 若 PD-02 允许 gzip，且请求 AE 接受 gzip → 可存储；否则拒绝 |
| `Content-Encoding: br` 单值 | 若 PD-02 不允许 br → 旁路；若允许，需 HIT 可接受性检查 |
| 多值/链（`gzip, br`） | 未完整实现链语义前一律旁路 |
| 未知 token | 实现策略旁路；不能仅因“未知”断言客户端不接受（D42 区分协议可接受性与实现支持范围） |
| `resp.Uncompressed=true` | Transport 已解压，表示头不可信；不缓存，除非重新证明表示 |
| `Content-Length` 与实际 Body 字节数不符 | 拒绝存储，不得回放（见 §8 V-21a） |
| 缺失 `Content-Length` | **不构成拒绝理由**；按实际 Body 完整性与消息定界判断（见 §8 V-21b） |

### 4.5 304 与 CE

- 304 没有 Body，不能用 304 创建新 Body；`Content-Length` 不通过 304 更新（RFC 9111 §3.2）。对 `Content-Encoding`：RFC 未一概禁止更新，但若更新会使存储 Body 与元数据不一致，本项目拒绝该更新或让对象退出 HIT（**项目完整性策略**）。**[D]/[L]**
- 304 合并只更新允许的元数据头；Body 不由 304 提供。
- 若 304 的 Vary 变化导致表示/变体身份变化，不能仅靠 304 创建新表示；本项目让旧对象不再参与 HIT（**项目支持范围限制**，非 RFC 强制失效），但**不因此删除旧对象**；后续请求 MISS/200 是项目预期路径，不是 RFC 唯一允许路径（见 §7.5/§7.6）。

---

## 5. Variant Lookup 方案对比

### 5.1 方案 1：Base Key 主记录 + Variant 二次匹配（Nginx）

```text
Request
  -> Base Key lookup
  -> Read stored Vary definition
  -> Calculate request Variant
  -> Match existing Variant / reopen variant key
```

**索引结构**

- `baseKey` 主对象：文件头存 `vary` 名称与 `variant` hash；
- variant 对象：以 `variant` hash 为独立 key；
- 内存索引可有 base/variant 节点。

**并发/候选**

- 主对象是锚点；并发更新需锁/updating 状态；
- 候选只有一个主对象 + 二次键；无需遍历大量候选；
- 但主对象被淘汰时，variant 可能变成不可发现的孤儿；需要 `update_variant`/清理策略。**[I]**

**元数据更新成本**

- 304 更新主对象或 variant 头；Nginx `update_header` 已有成熟做法；
- Vary 变化时需 `update_variant`，逻辑有特例。

**适合**

- 希望尽量少引入独立 manifest、且能接受主记录锚点语义的项目；
- 有成熟 Nginx 行为可对照。

**不适合**

- 不愿处理“主记录淘汰→variant 孤儿”及 `update_variant` 特例的项目。

### 5.2 方案 2：独立 Variant Manifest

```text
Base Key
  -> Variant Manifest
       +-- Variant A
       +-- Variant B
       +-- Variant C
```

**两种形态**

- **持久化 manifest 文件**：Base Key 一个文件，内含 variant 列表；
- **派生 manifest（内存）**：每个 Variant 独立元数据；启动/运行中按 Base Key 聚合为内存列表。

**持久化 manifest 文件**

- 更新任一 Variant 都要重写整个文件 → 写放大/崩溃窗口扩大；
- 需要 Base Key 级写租约；
- 损坏可能丢失全部 variant；
- last-access 写入会放大；
- 与 R-01 方案 B 对应，**不推荐**。

**派生 manifest（推荐用于完整 Vary）**

- 每个 Variant 独立元数据（原子 rename），内存维护 `baseKey -> []variantRef`；
- 启动扫描重建列表；
- 损坏单个 variant 只影响该 variant；
- 并发用 per-Base-Key RWMutex / 分片锁；
- 候选上限：单 Base Key 只允许 N 个 variant；超限拒绝新存储或按 LRU 淘汰；
- Vary 变化：删除旧 variant ref，重新计算；304 不能创建新 Body，故只能失效。
- 这与 Varnish `objhead` 下多 objcore + `VRY_Match` 的形态最接近。**[L]** `cache_hash.c:510-586`

**代价**

- 需要内存候选列表、候选上限、重建逻辑；
- 比 AE-only 多很多测试；
- 但不引入 mutable 共享 manifest 文件，崩溃/并发较可控。

### 5.3 方案 3：其他成熟简化机制

| 机制 | 来源 | 评价 |
| --- | --- | --- |
| Vary marker 对象 | Squid `store.cc:665-737` | 功能可行，但把 marker 做成伪 HTTP StoreEntry；Go 项目要复制生命周期/锁/私有语义，过重 |
| alternate vector + quality | ATS `HttpTransactCache.cc:182-279,304-430` | 支持最完整；需要 cached request/response 头、quality 排序；对本项目过重 |
| objecthead + Vary string | Varnish `cache_hash.c:510-586`、`cache_vary.c:80-177` | 最适合完整 Vary 的借鉴：Base bucket + 每对象 Vary string；内存列表，磁盘对象自描述 |
| VaryAllowList | Envoy `cache_headers_utils.cc:375-412` | 不是查找机制，而是“只允许配置的 Vary 头”的策略；可与 AE-only 结合 |

### 5.4 推荐：AE-only 下不需要 Variant Lookup 结构

**核心结论：**

- AE-only 下，请求阶段已有 `aeCanonical`；
- `variantHash = Hash(baseKey, "accept-encoding", canonicalAE)`；
- 对象 key = `baseKey || variantHash`；
- 请求直接计算 key，**不需要读取存储的 Vary 定义，不需要 manifest，不需要候选扫描**；
- 没有 Vary 或只有 `Vary: Accept-Encoding` 的响应都落入该模型；
- 非 AE Vary 的响应在响应准入阶段直接 BYPASS，不会写入，因此不会出现“不知道 Vary”的对象。

这是本轮最重要的结论：**AE-only 不是“完整 Vary 的简化版查找”，而是“根本不需要 Variant Lookup 闭环”**。

但这只解决**对象定位**。必须把它与另外两层分开，否则会误以为 T4 完全不需要 Base Key 聚合能力：

| 层面 | 内容 | AE-only 下状态 |
| --- | --- | --- |
| 对象定位 | `Base Key + Variant Hash → 唯一对象` | **可直接由请求 AE 计算，无需查找结构** |
| 对象管理 | `Base Key → 所属 Variant 集合`：数量上限、统计、按 Base Key 清理、聚合淘汰 | **仍需设计**（见 §5.7） |
| 对象生命周期 | `Variant → generation / lease / recovery` | **仍需设计**（见 §7.8） |

### 5.5 若选择完整 Vary：推荐派生候选列表，而非 mutable manifest 文件

- 每个 Variant 独立元数据/Body 路径；
- 内存 `baseKey -> []variant`，启动扫描重建；
- 查找时对候选逐个用其存储的 Vary 名称计算 variant hash/比较；
- 候选上限（例如 8/16，需决策）；
- 304 Vary 变化：删除旧候选；不能创建新 Body；
- 损坏候选跳过；列表可重建；
- 不采用 Nginx 主记录锚点作为**唯一**发现入口，避免孤儿；若采用，必须定义主记录淘汰策略。**[I]**
- 不采用持久化 mutable manifest 文件，避免共享文件写放大/崩溃窗口。**[I]**

### 5.6 三方案结构化对比

| 维度 | 方案 1：Nginx 主记录 + 二次键 | 方案 2：派生候选列表（Varnish 式） | 方案 3：Squid marker / ATS alternate |
| --- | --- | --- | --- |
| 请求阶段是否需预知 Vary | 否（先读主记录） | 否（读 Base Key 候选列表） | 否（marker/vector 自带） |
| 索引结构 | Base Key 主对象 + variant 独立键 | 内存 `baseKey -> []variantRef` + 每 variant metadata | marker 对象 / alternate vector |
| 并发 | 主对象锁/updating 状态；variant 更新需协调 | per-Base-Key RWMutex；variant 独立提交 | StoreEntry 锁 / vector 写锁 |
| 候选数量 | 1 主对象 + 二次键，无需扫描 | 有界列表，必须设候选上限 | 有界 vector，必须设上限 |
| 元数据更新成本 | 304 可更新头；Vary 变化有 `update_variant` 特例 | 304 只更新该 variant；Vary 变化删旧候选 | marker/vector 需维护引用 |
| 损坏恢复 | 主对象缺失可能使 variant 不可发现 | 单 variant 损坏可跳过；列表可重建 | marker 损坏影响该 Base Key 发现 |
| 实现复杂度 | 中；Nginx 特例较多 | 中；列表/上限/重建需自研 | 高；复制对象生命周期/quality |
| 适合 | 完整 Vary 的备选 | **完整 Vary 推荐借鉴** | 功能完整但过重，不推荐照搬 |

**结论**：AE-only 不需要以上任何结构；完整 Vary 下优先方案 2，其次方案 1；方案 3 只作为概念参考。

### 5.7 Base Key 聚合管理（AE-only 仍需）

AE-only 消除了“候选扫描”，但没有消除“一个 Base Key 对应多个 Variant”这一事实（见 §7.1）。因此仍需设计 Base Key 级聚合管理。以下五项是闭环前提，缺一不可。

**1. 计数的对象：什么是“一个 Variant 名额”？**

- 计数对象是**已提交（committed）、仍在对象管理体系中登记、可被查找或可被重新验证**的 Variant。
- **freshness 变成 stale 不释放名额**：RFC 9111 定义 fresh / stale / validation，stale 仍可能 304 重新验证恢复；但“继续占用本项目 Variant 名额”是**项目账本策略**，不是 RFC 强制的计数规则。**[D]** 语义依据 RFC 9111 §4.3.4；**计数口径 `[L]`**。
- 名额只在**逻辑注销（从索引/可服务集合移除）**时释放；**物理删除（Body/metadata 文件移除）**只释放磁盘，不再次递减计数，避免重复扣减。
- 若对象已逻辑注销、但 Body 因 lease 暂留，**磁盘占用与“可查找对象数”分开统计**：它不再占 Variant 名额，但仍占磁盘，直到 lease 结束实际删除。

**2. 两种计数状态：`committed` 与 `reserved`（不能只存一个计数）**

- 只存 `uint32` 总计数无法正确并发：两个不同 AE 请求可能同时看到 `count = limit − 1` 而都开始写入，最终超限。
- 需在 per-Base-Key 结构中同时维护：
  - `committed`：已成功提交并登记的 Variant 数；
  - `reserved`：已批准、正在写入、尚未提交的名额数；
  - 判限条件：`committed + reserved < limit`。
- 预留/提交/回滚必须在**同一 per-Base-Key 锁**下原子完成：

```text
Acquire(BaseKey lock)
  if committed + reserved >= limit: reject (BYPASS)
  reserved += 1
Release(BaseKey lock)

write Body + metadata

commit success: reserved -= 1; committed += 1   (under lock)
commit fail:    reserved -= 1                    (under lock)
```

- **同一 Variant 的并发重复提交：同一 `baseKey || variantHash` 同时最多一个有效 reservation**。规则：
  - 重复写入**不得复用/转移**已有 reservation 的所有权；可以等待已有提交结果，或直接旁路；
  - reservation 只能由其所有者完成**一次**提交或**一次**回滚；
  - 禁止重复释放或重复转移名额。
  这样不提前引入 T6 singleflight，也不产生名额所有权歧义。**[L]**

**3. 运行时计数必须精确，不能用“短暂偏差”换性能**

- 运行期名额预留与提交必须在 Base Key 锁保护下保持**精确**；否则“短暂低估”即可被并发突破上限。
- 磁盘扫描只用于**启动重建**与**异常恢复**，不能替代运行时同步。

**4. 启动恢复与崩溃窗口（以 metadata rename 为提交点）**

- `reserved` 是内存态：进程崩溃即消失；`committed` 以**磁盘 metadata** 为真相，启动扫描重建。
- 现有存储提交顺序（与 architecture §8 一致）：① 写临时 Body → ② 完成 Body 校验 → ③ rename Body 到正式路径 → ④ 写临时 metadata → ⑤ rename metadata 到正式路径 → ⑥ 更新内存 index。
- **关键：只有 metadata rename（第 ⑤ 步）才是对象已提交、可计入 `committed` 的依据；Body rename（第 ③ 步）本身不代表提交。** 启动扫描据此判定：

| 崩溃位置 | 启动恢复行为 |
| --- | --- |
| ③ 之前 | 清理临时文件，不计数 |
| ③ 之后、⑤ 之前（Body 已就位、metadata 未提交） | 清理孤儿 Body，**不计数** |
| ⑤ 之后、⑥ 之前（metadata 已提交、index 未更新） | 校验 metadata 与 Body，纳入 `committed` 并重新登记 |
| ⑥ 之后 | 正常恢复 |

- 启动重建还需 metadata 中存在**可恢复的 Base Key 信息**（完整 Base Key，或由 key components + 固定规则可确定性重建）。当前架构摘要只说明保存 key components，**需核实 schema**：若不能确定重建，必须在存储设计中增加显式 `baseKey`/`baseKeyDigest` 字段或明确派生规则。
- **逻辑注销必须对恢复可见（防止“复活”）**：逻辑注销时 metadata 必须**立即**退出可恢复集合（例如原子 rename 到隔离区，或写入明确的 tombstone 状态），而不是等 Body lease 结束。Body 仅按 lease 延迟物理删除。否则崩溃后启动扫描会看到残留 metadata，把已注销对象重新计入 `committed` 甚至重新登记为可服务对象。

**5. 达上限策略：A 拒绝 / B 回收，不是只有“拒绝”**

| 策略 | 行为 | 评价 |
| --- | --- | --- |
| A：拒绝新 Variant | 达上限即旁路，不主动回收旧对象 | v1 最简单的默认值 |
| B：回收可回收 Variant | 先按淘汰条件安全逻辑注销一个旧 Variant，释放名额后再允许新建；遵守 lease/generation，不删正在使用的 Body | 后续优化项 |
| C：无条件淘汰旧 Variant | 达上限即删一个旧对象 | 不建议 |

- 之前“旧变体仍可能有客户端在用，所以不能淘汰”的理由不成立：lease/generation 本就应保护在用 Body。正确表述是：**A 是 v1 默认（实现最简），B 是后续可选（需超时/淘汰条件与 lease 配合）**。
- 上限数值需用户裁决（见 U-11）；B 的回收入口在 A 稳定后再设计。

**可借鉴的形态（只证明结构可行，不证明算法已验证）**：Varnish `objhead` 证明“每个 Base Key 可有一个受锁保护的聚合对象（持锁 + `objcore` 列表 + `waitinglist`）”是可行结构。**[L]** `references/varnish-cache/bin/varnishd/cache/cache_objhead.h:35-47`。但**不能据此声称本报告的 `reserved`/`committed` 记账、回收策略或崩溃重建已被 Varnish 实现验证**——那是本项目的自研逻辑，需自行测试。`waitinglist`（请求合并）属于 T6，可后续复用同一结构。

**结论**：AE-only 需要的是**带 `committed`/`reserved` 两种状态、受 Base Key 锁保护的轻量聚合账本**，而不是 Squid marker 或 ATS alternate vector 的候选匹配器。实现量小，但并发与恢复语义必须在 T4 设计中显式闭环。

---

## 6. `Vary: Host` 专项分析

### 6.1 Go 的实际语义

- Go 文档明确：**incoming requests 的 Host 头被提升到 `Request.Host`，并从 `Header` map 删除**。**[D]** `/usr/lib/go-1.24/src/net/http/request.go:161-162`
- Go server 在解析时 `delete(req.Header, "Host")`。**[D]** `/usr/lib/go-1.24/src/net/http/server.go:1081`
- `Request.Host` 的文档说明：server request 的 Host 来自 HTTP/1 `Host` 头或 URL host，HTTP/2 来自 `:authority`；可能含 `host:port`，可能是 Punycode 或 Unicode。**[D]** `request.go:226-237`

因此：

- 当前 `headerField(h http.Header, "host")` 一定找不到 Host；
- 当前 `Vary: Host` 会被当作 **missing** 参与 variant hash；
- 这不是“Host 已包含在 Base Key 所以自动正确”的证明。

### 6.2 Base Key 是否已经覆盖 Host

Base Key 当前包含：

- 小写 host（去尾点、IP 规范化）；
- canonical port（默认端口 443 折叠为空）；
- 固定 scheme token；
- escaped path、raw query。

`Vary: Host` 的 HTTP 语义是“按请求的 Host 字段值变化”。它与 Base Key 的重合是**部分的**：

| 场景 | Base Key | raw Host / Vary Host | 是否可证明等价 |
| --- | --- | --- | --- |
| `example.com` vs `example.com:443` | 同键（默认端口折叠） | raw 值不同 | **否**；origin 可能按 raw Host 变化 |
| `Example.com` vs `example.com` | 同键（小写） | raw 值不同 | **否**；origin 可能大小写敏感（虽然不应） |
| `httpHostHeader` 配置 | 用公网 Host | origin 收到固定 hostHeader；`Vary: Host` 指 origin 收到的 Host | **否**；Base Key 与 origin 看到的 Host 不同 |
| 无 `httpHostHeader` | 公网 Host | origin 也收到公网 Host（可能 raw） | 仍需证明大小写/端口等价 |
| IDN/Punycode | 可能规范化 | raw 可能是 Unicode/Punycode | **否** |

cloudflared `ingress/origin_proxy.go:47-52`：若配置 `httpHostHeader`，会把原始公网 Host 放入 `X-Forwarded-Host`，并把 `req.Host` 改成固定 `hostHeader`；`Vary: Host` 的 origin 语义因此与缓存层看到的公网 Host 不一致。**[L]**

补充边界：

- **重复/异常 Host**：HTTP/1 重复 Host、非法 authority、未加方括号 IPv6 等应直接 BYPASS；不得进入 Key/Vary。
- **`X-Forwarded-Host`**：它不是 Host 字段；`Vary: Host` 不覆盖 XFH，不能把两者混同。
- **代理转发**：即使 `httpHostHeader` 为空，origin 看到的也可能是原始 Host；大小写/端口/IDN 差异仍可能被 origin 用于变体。
- **D50 固定 scheme**：Base Key 的 scheme 是命名空间 token，不改变 Host 语义；不能拿固定 scheme 证明 `Vary: Host` 等价。

### 6.3 结论

- **不能把 `Vary: Host` 当普通 Header**：当前代码会当作 missing，可能错误共享。
- **不能未经证明认为“Host 已在 Base Key，所以安全忽略”**：raw Host/端口/大小写/IDN/`httpHostHeader` 都会破坏等价性。
- **v1 推荐：任何 `Vary` 含 `Host` → BYPASS/不存储**（AE-only 与完整 Vary 都适用），直到有专门决策定义：
  1. 取 `req.Host` 还是 origin 实际收到的 Host；
  2. 是否使用与 Base Key 相同的规范化；
  3. `httpHostHeader` 场景如何处理；
  4. 重复/异常 Host 如何处理。
- 若未来完整 Vary 要支持 Host，必须特殊取值并记录规范化版本；不能直接用 `Header.Get("Host")`。
- `Vary: Host` 不应被 `Vary: *` 混淆；`Vary: *` 一律不存储。

---

## 7. 对 T4 存储设计的影响

本节只列 **PD-01/PD-02 对本轮决策的必要影响**，不重新设计 T4，也不接受 R-01 方案 A 或审计报告的单文件对象建议。

### 7.1 一个 Base Key 是否对应多个 Variant

- **是，AE-only 也对应多个**：不同 canonical AE 可产生不同 variant hash；PD-02 支持 gzip 后至少 identity/gzip 两类。
- 完整 Vary 下更多：不同 Vary 集合/值可产生更多 variant。
- 因此 T4 必须支持多 variant，不能假设“一 Base Key 一对象”。

### 7.2 Metadata 形态

| 方案 | AE-only | 完整 Vary |
| --- | --- | --- |
| 每 Variant 独立 metadata | **自然**：key 可由请求 AE 直接算出；独立替换/恢复 | 推荐；配合内存候选列表 |
| Base Key 共享 manifest 文件 | 不必要；AE key 确定，不需要共享文件 | 不推荐持久化可变 manifest；可用内存派生列表 |
| Base Key 共享只读聚合信息 | 可选（统计/PURGE） | 可选；不能作为唯一发现入口 |

### 7.3 Body 路径

- 必须 **variant-aware**；Body 与 metadata 按 `baseKey || variantHash` 对齐。
- 具体是 `bodies/<key>/<variant>/<generation>.body` 还是单文件对象，**本轮不裁决**；这是 T4/R-01 的后续决策，不是 PD-01 的直接结论。**[L]**
- 若选择完整 Vary，variant hash 需包含候选的 Vary 集合；若 AE-only，variant hash 只含 AE。

### 7.4 `variantHashVersion`

- 当前 `variantHashVersion = "v1"`。**[L]** `cache/vary.go:42-43`
- 必须在 metadata 记录，并与磁盘 schema 版本分开。
- 若 PD-01 从完整 Vary 缩为 AE-only，或 AE canonical 语义变化，必须 **显式定版/升级**；不能静默让旧对象被新代码误读。
- PD-02 支持集合变化不一定改变 variant hash（因为 hash 基于请求 AE），但必须改变 representation metadata schema/兼容性；必要时提升磁盘 schema。

### 7.5 304 更新

- **304 不提供 Body，不能用 304 创建新 Body。** 304 只合并允许更新的元数据。**[D]** RFC 9111 §3.2（合并语义为“添加/替换”）。
- **validator 选择规则（与 PD-01 无关，T7 必须实现）**：**[D]** RFC 9111 §4.3.4
  - 304 含强 validator：只更新具有相同强 validator 的存储响应；**无匹配 → MUST NOT 更新**；
  - 无强 validator、但有弱 validator：在**匹配的存储响应**中选择最新一份（前提是存在匹配者）；
  - 没有任何 validator：仅当初始候选集合恰好只有一个响应、且该响应也没有 validator 时，才选择它更新。
- **`Content-Length` 不通过 304 更新**：RFC 9111 §3.2 明确 `Content-Length` 不参与 304 合并。**[D]**
- **`Content-Encoding` 的更新“RFC 未一概禁止”，这是本项目的完整性策略**：`Content-Encoding` 是与存储 Body 表示相关的元数据，RFC 未将其列为一律不可更新字段，但特别指出“若存储的是已解码内容，更新 Content-Encoding 可能导致不一致”。因此：**若拒绝更新、且无法证明存储 Body 与更新后的 `Content-Encoding` 一致，就不能继续把旧 metadata 对象当作可 HIT 对象——必须让对象退出 HIT 并按生命周期规则注销。** 否则会返回与源站当前表示不一致的内容。**`[项目完整性策略]`**（不是 RFC 对 Content-Encoding 的强制禁止）。
- AE-only：
  - 304 仍含 AE-only Vary 或无 Vary → 保持同一 AE variant；更新 metadata。
  - 304 新增非 AE Vary → **旧对象立即退出可服务集合、释放 Variant 名额**（逻辑注销），但**不因此立即删除 Body**；Body 可因 lease 暂留、物理删除另行完成（见 §7.6）。**`[项目支持范围限制]`**：RFC 9111 §4.1 要求 Vary 指定字段与原始请求匹配；本项目未保存非 AE 请求字段、无法证明旧 Body 对新 Vary 条件仍适用，故选择不再服务旧对象。这是项目支持范围限制，**不是 RFC 规定“304 一变 Vary 就必须删除对象”**。
- 完整 Vary：
  - Vary 名称/值变化 → 旧 variant 不再参与 HIT；304 无 Body，不能创建新 variant，后续 200 才能创建。**`[项目支持范围限制]`**，理由同上。

### 7.6 删除 / 过期 / 淘汰

先区分三种状态，避免把 HTTP 新鲜度与存储生命周期混为一谈：

| 状态 | 含义 | 是否释放 Variant 名额 |
| --- | --- | --- |
| freshness stale | 对象过期，但仍可能 304 重新验证恢复 | **否**（仍在册；占用名额是项目账本策略 `[L]`；stale/validation 语义见 RFC 9111 §4.3.4 `[D]`） |
| 逻辑注销 | 从索引/可服务集合移除（Vary 变化、PURGE、淘汰决策） | **是**（此时递减 `committed`） |
| 物理删除 | 移除 Body/metadata 文件，释放磁盘 | 否（已在注销时递减，避免二次扣减） |

- 按 Variant 独立管理；Base Key 聚合账本不能依赖会被并发改写的共享文件（见 §5.7）。
- **lease**：对象逻辑注销后，Body 可因在途读取（lease）暂留磁盘；此时已不占 Variant 名额，但仍占磁盘，lease 结束再物理删除。
- **逻辑注销的持久化（与 §5.7 共同条件，防止启动复活）**：
  - 注销必须先使 metadata **不再被启动恢复视为有效对象**（隔离 rename 或 tombstone）；
  - Body lease 只保护 Body，不能延迟 metadata 的可服务资格退出；
  - 物理删除失败可留下垃圾文件，但**不能让对象重新进入 index**；
  - 启动恢复**不得把已注销对象重新注册**。
- **AE-only**：`committed`/`reserved` 账本见 §5.7；启动扫描只重建 `committed`。
- 完整 Vary 的内存候选列表在逻辑注销时同步移除；启动恢复重建。
- **PURGE/BAN 按 Base Key**：AE-only 无内存候选列表，只能目录扫描定位该 Base Key 的所有 Variant；这是**成本**，不是“免费能力”。完整 Vary 可用内存列表降低扫描成本。

### 7.7 与 R-01 方案 A/B 的关系

- R-01 是存储布局选择，PD-01 是 HTTP 语义选择。
- **AE-only**：每 Variant 独立 metadata/Body 是自然结果，但这不是“接受 R-01 方案 A”；只是 AE key 确定的实现后果。
- **完整 Vary**：R-01 方案 A（每 Variant 独立）更适合原子性；方案 B（共享 manifest）会引入写放大/Base Key 级租约。本报告倾向 A，但**不代替 R-01 裁决**。
- 无论 A/B，候选发现机制必须与存储布局一起设计；不能只改 metadata 路径而不定义 lookup。

### 7.8 generation / lease / recovery

- 仍需按 Variant 维护 generation/lease；AE-only 不会消除多 variant，只是让 key 确定。
- 恢复时按 Variant metadata 校验 Body/metadata 配对；完整 Vary 额外重建 Base Key 候选列表。
- T4 不应在 PD-01/PD-02 未决时冻结 metadata 字段（Vary 集合、CE representation、variantHashVersion）。

---

## 8. 边界测试矩阵

说明：

- “当前”指当前代码在 HIT/MISS 关闭时的可见行为（多数是 candidate/BYPASS，不会真正 HIT）。
- “推荐目标”指 AE-only + PD-02（暂按“无 CE + gzip”，显式 `CE: identity` 旁路，待裁决）+ T6 后的目标行为。
- 依据标记：`[L]` 本地代码/文档；`[D]` 官方资料；`[I]` 推论；`[A]` 待验证。

| ID | 输入条件 | 当前行为 | 推荐目标结果 | 依据 |
| --- | --- | --- | --- | --- |
| V-01 | GET `/a`，AE `gzip`；200，无 Vary，无 CE | eligible，计算 AE variant；不 HIT | 首次 MISS + 存储；同 canonical AE 再次 HIT；不同 AE MISS | D13/D42；`vary.go` 隐式 AE `[L]` |
| V-02 | 同上；第二次 AE `identity` | 不同 variant hash | MISS；不得用 gzip/identity 对象跨 AE 共享 | D42 隐式 AE `[L]` |
| V-03 | 200，`Vary: Accept-Encoding`，无 CE | `parseVaryNames` 去掉 AE，names 空；AE variant | 与 V-01 相同：同 AE HIT，不同 AE MISS | `vary.go:50-91` `[L]`；D42 |
| V-04 | AE 缺失 | T2 BYPASS | BYPASS/不存储；不产生 lookup | D42 请求准入 `[L]` |
| V-05 | AE 空值 `""` | T2 BYPASS | BYPASS/不存储 | D42 `[L]` |
| V-06 | AE 多字段行/重复字段（`["gzip","br"]` 或重复 token） | T2 BYPASS | BYPASS；不合并、不猜测 | D42/PD-13 `[L]` |
| V-07 | AE `identity`；200 无 CE | eligible；identity variant | 存储为 identity 表示；同 identity HIT；gzip 请求 MISS（保守） | D42；当前 canonical AE `[L]` |
| V-08 | AE `gzip`；200 `Content-Encoding: gzip` | T3a CE 非空 → undecidable，不候选 | 若 PD-02 允许 gzip：同 canonical AE 存储/HIT；不同 AE MISS；HIT 二次检查 CE 可接受 | PD-02 proposed；D42 `[L]` |
| V-09 | AE `br`；200 `Content-Encoding: br` | T3a undecidable | 若 PD-02 仅无 CE+gzip：BYPASS；若未来支持 br：存储/HIT 且 HIT 二次检查 | PD-02 proposed `[L]` |
| V-10 | 200，`Vary: Accept-Encoding, Accept-Language` | 计算含 language 的 variant；不 HIT | **AE-only：BYPASS/不存储**；完整 Vary：存储并需要候选列表，language 不匹配 MISS | PD-01 A/B `[L]` |
| V-11 | 200，`Vary: Host` | Host 不在 Header → 当作 missing；可能同 variant | **BYPASS/不存储**，直到专门决策；不得当普通 Header/missing | Go Host 语义 `[D]`；`vary.go:270-275` `[L]` |
| V-12 | 200，`Vary: *` | `varyNeverStore`；T3a not admissible | 永存储；所有请求 BYPASS | CACHE-003；`vary.go:86-90` `[L]` |
| V-13 | 200，`Vary: a*b` 或非法成员 | `varyUnsupported`；not admissible | 永存储；BYPASS | `vary.go:71-73` `[L]` |
| V-14 | 同 Base Key，多 AE 变体（identity/gzip） | 可能产生不同 variant hash | 直接按请求 AE 计算 key；各自独立存储/HIT；不得跨 AE | D42；AE-only `[L]` |
| V-15 | 同 Base Key，请求 AE 与已存 variant 不匹配 | 无 HIT（HIT 关闭） | MISS；不得返回不兼容对象；完整 Vary 可尝试下一候选 | D42；CACHE-003 `[L]` |
| V-16 | 完整 Vary，候选数达到上限 | 当前无候选索引 | 拒绝新变体存储或按 LRU 淘汰；不进行无界扫描 | F-010/PD-01；`[I]` |
| V-17 | 源站从 `Vary: Accept-Encoding` 改为 `Vary: Accept-Language` | 可能计算 language variant | AE-only：新响应 BYPASS，不主动删除旧对象（旧对象按自身新鲜度自然过期）；完整 Vary：逻辑注销旧 variant 后重新候选；不得复用旧对象 | `[I]`；CACHE-003 安全性 |
| V-18 | 304，Vary 未变化，Body 存在 | T7 未实现 | 保留 Body；不通过 304 更新 CL；CE 更新受项目完整性策略约束；合并允许头；REVALIDATED；不重建 variant | RFC 9111 §3.2；`architecture.md` §10 `[L]` |
| V-19 | 304，新增非 AE Vary | T7 未实现 | AE-only：旧对象不再参与 HIT（**项目支持范围限制**，非 RFC 强制失效；不因此删除对象）；完整 Vary：不能仅凭 304 创建新 variant；后续 MISS/200 为项目预期路径 | RFC 9111 §4.3.4/§4.1 `[D]` + 项目支持范围限制 `[L]` |
| V-20 | AE `gzip;q=0`；响应 CE gzip | T3a CE undecidable | 拒绝存储（响应不被请求 AE 接受）；已存 gzip 对 `gzip;q=0` 请求 MISS/BYPASS | RFC 9110 §12.5.3；D42 `[L]` |
| V-21a | `Content-Length` 与 Body 实际字节数不符 | T3a/T3c undecidable/不候选 | 拒绝存储；不得回放；已知 CL 不正确不得转发；若已向客户端发送部分响应，必须按错误终止而非宣称消息完整 | RFC 9110 §8.6；STORE-002 `[D][L]` |
| V-21b | 缺失 `Content-Length`；有明确协议定界（HTTP/1.1 chunked 正常终止 / HTTP/2-3 流正常结束） | 现状可能 undecidable | **不得仅因缺 CL 拒绝**；需同时满足：① 定界正常完成 ② Body 完整读取 ③ 无读错误 ④ 声明的 Trailer 已完成接收或可证明不存在 ⑤ 无未决 Trailer 不确定性。`resp.Trailer == nil` 不足以证明无 Trailer | HTTP/1.1 定界 RFC 9112 §6.3；HTTP/2 RFC 9113、HTTP/3 RFC 9114 各自流结束语义；RFC 9110 §8.6（SHOULD 非 MUST）；STORE-002 `[D][L]` |
| V-22 | AE `gzip;q=1, br;q=0.5` vs `gzip;q=0.5, br;q=1` | canonical AE 不同 | 不同 variant；MISS；不按“可接受集合”合并 | D42 已裁决 `[L]` |
| V-23 | AE `*` / `identity;q=0` | canonical 保留 q/wildcard/identity | variant 只为同一 canonical AE 命中；不跨指令共享 | D42 `[L]` |
| V-24 | HEAD 请求 | T3a HEAD not admissible | 不写；只读 GET 元数据；不得用空 Body 覆盖 | CACHE-001/HTTP-005 `[L]` |
| V-25 | `httpHostHeader` 配置；响应 `Vary: Host` | 缓存层看公网 Host，origin 看固定 hostHeader | BYPASS；不能假设 Base Key 等价 | `origin_proxy.go:47-52` `[L]` |
| V-26 | 响应无 Vary，但 origin 实际按其他头变化 | 缓存无法知道 | 仍按 AE 存储；这是源站未声明 Vary 的假设风险，不因此引入全 Vary | `[A]`；HTTP 语义 |
| V-27 | 200，`Content-Encoding: identity`（显式） | T3a CE 非空 → undecidable | **BYPASS**；不与“无 CE”等同 | RFC 9110 §8.4；PD-02 `[D]` |
| V-28 | 并发预留与崩溃：limit=1 两变体同时申请；limit=2 三变体同时申请；同一 Variant 两并发写；一个 reservation 失败回滚后另一变体再申请；reservation 成功后 metadata rename 前崩溃；reservation 期间崩溃 | 无计数 | `committed + reserved` 达上限即拒绝；并发预留不超限；同一 Variant 至多一个有效 reservation 且不重复释放；metadata rename 前崩溃不计入 committed、事后由启动扫描纳入 | 项目数量保护策略 `[L]`；提交点见 §5.7 |
| V-29 | 协议层可检测的不完整：CL 未满足 / chunked 无终止块 / HTTP/2-3 流异常终止 / Body 读取错误 | 可能已被 T3c 过滤 | 拒绝提交；不得注册半成品。close-delimited 响应按 RFC 9112 §6.3 以连接关闭为结束，但 EOF 不能证明源站已发完全部数据；不能把所有连接关闭都当截断 | RFC 9112 §6.3；STORE-002 `[D][L]` |

**测试覆盖判断**

- AE-only 的核心测试应集中在 V-01..V-09、V-11、V-12、V-14、V-18..V-23、V-27..V-29。
- 存储提交边界必须显式区分 V-21a（长度不符→拒绝）与 V-21b/V-29（缺 CL/截断→按完整性判断），不能合并成“缺 CL 即拒绝”。
- 完整 Vary 才需要 V-10、V-15、V-16、V-17、V-19 的候选列表/上限/重建测试。
- `Vary: Host` 在两种方案下都应有独立测试；不能只测“Host 在 Base Key 中”。

---

## 9. 推荐方案及理由

### 9.1 推荐结论

1. **推荐 PD-01 选择 B（AE-only + 非 AE Vary 旁路）作为 v1 范围**，条件：
   - 用户正式接受 PD-01 B；
   - 真实采样证明主要目标路径没有必须支持的非 AE Vary（E-002/E-003 或等价证据）；
   - 非 AE Vary 一律 BYPASS，不允许“忽略 Vary 后仍用 AE key”。
2. **推荐 Variant Lookup 采用确定性复合键**：
   - `baseKey || variantHash(request.aeCanonical)`；
   - 请求阶段直接计算，无需读取存储 Vary、无需 manifest、无需候选扫描；
   - 这是 AE-only 的核心收益。
3. **推荐 PD-02 先支持“无 CE + gzip”，br/deflate/zstd/未知/多值链旁路**，但必须由用户裁决：
   - **“identity”按“无 CE”理解**，可缓存；
   - **显式 `Content-Encoding: identity` 直接 BYPASS**，不与“无 CE”等同（RFC 9110 §8.4：identity 保留给 Accept-Encoding，SHOULD NOT 出现在 Content-Encoding）；
   - 当前代码任何 CE 都 `undecidable`，在 PD-02 前不得开放 gzip 存储/HIT。
4. **Vary: Host v1 一律 BYPASS**，直到专门决策；不得按普通 Header 或直接忽略。
5. **如果用户坚持完整 Vary**：
   - 不采用 mutable manifest 文件；
   - 采用“每 Variant 独立元数据 + 内存 Base Key→候选列表（派生 manifest）”；
   - 候选上限、304 Vary 变化、恢复重建必须一起设计；
   - 可参考 Varnish objecthead+VRY_Match，而不是 Squid marker/ATS alternate 的完整实现。

### 9.2 保留哪些现有设计

- `cache/key.go` 的 Base Key/D50 固定 scheme token。
- `cache/acceptencoding.go` 的严格解析与 canonical form。
- `cache/vary.go` 的 `parseVaryNames`（用于拒绝非 AE Vary）与 Hash 编码。
- `cache/response_admission.go` 的三态、CE/Trailer/CL 严格检查。
- `cache/freshness.go` / `response_snapshot.go` / `pipeline.go` 的 fail-closed 结构。
- `variantHashVersion` 字段（需定版/升级）。

### 9.3 建议缩小哪些设计

- 非 AE Vary：从“完整支持”缩为“检测并 BYPASS”。
- T4 候选索引/manifest：AE-only 下不需要。
- CE：从“全部 undecidable”推进到“明确支持无 CE + gzip（待裁决）”，显式 `identity` 及其余编码旁路。
- 304：只维护同一 variant 的元数据；不支持 Vary 变化创建新 variant。
- 每 Base Key 的变体数量：需要上限 + `committed`/`reserved` 账本（见 §5.7），防止 q 值/编码组合导致对象膨胀；默认策略 A（达上限拒绝新变体），回收策略 B 后续再做。

### 9.4 可以直接复用哪些机制

- 请求 AE 规范化/Hash：现有代码。
- Nginx `ngx_http_file_cache_vary` 的“Vary 名称+值”思想（若完整 Vary）。
- Nginx `ngx_http_file_cache_read`/`reopen` 的二次键思想（若采用主记录锚点）。
- Squid `assembleVaryKey` 的 `name="value"` 匹配串思想（若完整 Vary）。
- Varnish `objhead + VRY_Match` 的“Base bucket + 每对象 Vary 串”候选列表（若完整 Vary）。
- ATS alternate vector 的“Base 对象自带候选”概念（不照搬 quality 体系）。
- Go 标准库 `net/http`、`net/textproto`、`mime`、`crypto/sha256`。

### 9.5 哪些机制确实需要自研

- AE-only 的请求/响应准入策略切换（T3a/T3c 拒绝非 AE Vary）。
- per-Base-Key 的 `committed`/`reserved` 记账、原子预留/回滚、数量上限与启动重建（以 metadata rename 为提交点；逻辑注销须对恢复可见；可借鉴 Varnish `objhead` 结构，但记账/回收算法需自研测试）。
- CE 可接受性与 HIT 二次检查（D42b 契约）。
- 304 的 variant 身份保持；Vary 变化后按项目策略让旧对象不再参与 HIT。
- 若完整 Vary：候选列表/上限/恢复。
- 失败关闭、诊断日志、版本兼容。

### 9.6 为什么推荐方案不会破坏 HTTP 缓存正确性

- **不共享不同表示**：AE-only 对非 AE Vary 一律不存储，避免语言/Host/UA 串用。
- **AE 分区**：D13/D42 已要求；不同 canonical AE 不共享对象。
- **CE 检查**：存储前和 HIT 时都检查响应 CE 是否被请求 AE 接受；不兼容则 MISS/旁路。
- **Vary: Host**：BYPASS，不假设 Base Key 等价。
- **304**：保留 Body；`Content-Length` 不通过 304 更新；`Content-Encoding` 更新受项目完整性策略约束；Vary 变化时旧对象不再参与 HIT（**项目支持范围限制**，非 RFC 强制），不用 304 创造新表示。
- **版本**：metadata 记录 `variantHashVersion`/representation；不静默复用旧语义。

---

## 10. 未解决问题和需要用户裁决的事项

| ID | 问题 | 影响 | 建议 |
| --- | --- | --- | --- |
| U-01 | PD-01 选 A（完整 Vary）还是 B（AE-only） | 决定是否需要候选索引/manifest/T4 复杂化 | 推荐 B；需用户正式接受 |
| U-02 | PD-02 支持集合：仅无 CE / 无 CE+gzip / +br | 决定 gzip/br 能否缓存、HIT 率与测试范围 | 推荐无 CE+gzip；br 暂 BYPASS |
| U-03 | 确认 PD-02 的 `identity` 口径：仅“无 CE”算 identity，显式 `CE: identity` 一律 BYPASS | 影响兼容性与测试边界 | 按 RFC 9110 §8.4 直接 BYPASS；需用户确认 PD-02 立项 |
| U-04 | `Vary: Host` 是否永远 BYPASS，或未来特殊处理 | 影响 Host/`httpHostHeader` 场景正确性 | v1 BYPASS；未来需专门决策 |
| U-05 | 完整 Vary 的候选上限（如 8/16） | 影响内存/扫描/攻击面 | 若选 A，需明确数值与超限策略 |
| U-06 | 304 遇到 Vary 变化如何处理（失效 vs 尝试重建） | 影响 T7 正确性 | 无 Body 不能建新 variant；建议失效/MISS |
| U-07 | `variantHashVersion` 定版/升级策略 | 影响持久对象兼容性 | PD-01/PD-02 裁决后固定；不静默复用 |
| U-08 | 真实 Vary/CE/AE 分布证据 | 影响 AE-only 是否“满足目标”而非仅“安全” | 用 E-002/E-003 或真实采样；未完成前不得声称命中率 |
| U-09 | R-01 存储方案 A/B | 影响 T4a metadata/Body 布局 | 本轮不裁决；AE-only 也不消除多 Variant |
| U-10 | 是否采用单文件对象/稳定 Body 路径 | 审计建议，不是本轮结论 | 由 T4 后续独立决策；本报告不采纳 |
| U-11 | 每 Base Key 的变体上限数值与超限策略（拒绝新变体 vs 淘汰旧变体） | 影响对象膨胀与命中率 | 需定数值；建议超限拒绝新变体；计数见 §5.7 |
| U-12 | 确认 304 Vary 变化采用“项目支持范围限制”（不服务旧对象，不删除对象）而非照搬 RFC 失效流程 | 影响 T7 实现表述 | 建议采用保守策略并明确标注为项目策略 |

### 10.1 未验证假设

- **[A]** GoToSocial `/assets`/`/fileserver` 的主要响应没有非 AE Vary；需要真实采样。
- **[A]** Edge→cloudflared 的 AE 分布足够支持 AE-only 命中；未见分布报告。
- **[A]** 源站不会在不发 Vary 的情况下按未声明头变化；这是 HTTP 源站应遵守的前提。
- **[A]** 304 的 Vary 变化不会频繁发生；仍需保守处理。
- **[A]** gzip 是主要压缩表示，br 在目标部署中占比不足以抵消 v1 支持成本。

### 10.2 需要用户明确授权后才能继续的事

1. 正式裁决 PD-01（B 或 A）。
2. 正式裁决 PD-02（无 CE/gzip/br 范围及显式 `CE: identity` 一律 BYPASS）。
3. 决定 `Vary: Host` 策略。
4. 决定完整 Vary 的候选上限/304 变化策略/`variantHashVersion`。
5. 之后再修订 T4/R-01/R-02 文档并进入编码；本轮不启动 T4。

---

## 11. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-11 | 初版专项审查：核对 D42/D50、PD-01/PD-02/PD-13、R-01、T4 计划/测试矩阵与 T2b/T3a/T3c 代码；比较完整 Vary 与 AE-only；给出 AE-only 下确定性复合键、完整 Vary 下的派生候选列表、`Vary: Host` BYPASS 建议、PD-02 identity+gzip 条件建议、T4 影响与边界测试矩阵。未修改任何源码/测试/补丁/既有文档。 |
| 2026-12-11 | 补强：区分对象定位/管理/生命周期三层（§5.4、§5.7）；新增 Base Key 聚合计数（上限、重启重建、并发提交、超限策略，参考 Varnish `objhead`）；§4.4/§9.1 明确显式 `Content-Encoding: identity` 一律 BYPASS（RFC 9110 §8.4）；§7.5/V-19 把 304 Vary 变化标注为项目安全策略并补 RFC 9111 §4.3.4 validator 规则；§8 拆分 V-21 为 V-21a/b 并新增 V-27..V-29；§10 增补 U-11/U-12。未修改源码/测试/补丁/既有决策文档。 |
| 2026-12-11 | 定点修订：§5.7 重写为 `committed`/`reserved` 两态账本、Base Key 锁下原子预留/回滚、stale 不释放名额、逻辑注销 vs 物理删除、策略 A/B、启动重建需可恢复 baseKey；§7.5 补强 validator 前提并把 `Content-Encoding` 更新限制标为项目完整性策略、区分“不参与 HIT”与“删除”；§7.6 区分 stale/逻辑注销/物理删除与 lease；V-21a 补流式错误终止，V-21b/V-29 改引 RFC 9112 §6.3 并区分可检测截断与 close-delimited；V-28 补并发预留测试。仍未修改源码/测试/补丁/既有决策文档。 |
| 2026-12-11 | 最终定点修订：§5.7 明确 metadata rename（非 Body rename）为提交点及四段崩溃恢复表；逻辑注销须使 metadata 立即退出可恢复集合（隔离/tombstone），Body 按 lease 延迟删除；收紧同一 Variant reservation 所有权；stale 不释放名额标为项目策略 `[L]`；§7.5 明确 CE 更新无法保证 Body 一致时对象必须退出 HIT；§7.6 补逻辑注销持久化条件；V-21b 补 Trailer 完成条件与 H1/H2/H3 规范适用；V-28 补预留失败回滚与崩溃恢复用例。仍未修改源码/测试/补丁/既有决策文档。 |
