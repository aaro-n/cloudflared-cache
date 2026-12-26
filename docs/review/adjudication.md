# 问题裁决记录（Adjudication）

- 建立日期：2026-12-08
- 输入：`docs/audits/` 5 份报告 + `docs/architecture-review/` + 当前代码/文档 + RFC 9110/9111/6265/8246
- 对应台账：`docs/review/findings.md`
- 未决事项：`docs/review/pending-decisions.md`
- 性质：**裁决记录，不是新的 ADR。** 需要长期遵守的结论应写入 `docs/decisions.md`（Proposed→维护者批准→Accepted）；本文件只记录本次审计如何区分事实、规范与建议。

## 1. 方法与证据级别

### 1.1 证据优先级

1. RFC 原文（9110/9111/6265/8246）与锁定版本上游源码。
2. `docs/decisions.md` 中 Accepted 的 ADR。
3. `docs/requirements.md` 的验收条件（与 Accepted ADR 冲突时先改需求）。
4. 当前项目代码与测试。
5. 审计报告的事实陈述；报告中的建议只有在核实后才进入裁决。
6. 未实测的推断标为 `F`/`Needs-Evidence`，不得当作事实。

### 1.2 本次实际核实的范围

- 静态核对：`cache/` 当前源码、`patches/`、`docs/` 关键章节、上游 `proxy/proxy.go` 与 `ingress/origin_proxy.go`。
- 运行验证：在既有 `.build/2026.3.0` 执行 `go build ./...`、`go test -count=1 ./cache/...`、`go test -race`、`go test -cover`（77.5%）、`go vet`、补丁边界、文件规模门禁；详见 `baseline-verification.md`。
- **未执行**：干净 `assemble.sh`、完整上游测试、GoToSocial E2E、Edge AE 探针、XFP 实验、性能基准。未运行的检查不得标为通过。

### 1.3 六类标记

`A` RFC MUST/MUST NOT；`B` RFC SHOULD/SHOULD NOT；`C` RFC MAY；`D` 项目主动策略（可更严格）；`E` cloudflared 版本特定实现约束；`F` 尚未证实的推测。

---

## 2. 裁决摘要

| 裁决 | 主题 | 结论 | 关联 F | 性质 |
| --- | --- | --- | --- | --- |
| ADJ-01 | 审计报告地位 | 报告是证据，不是需求；统一台账只记录问题，不替代 ADR | F-001/F-003 | 方法 |
| ADJ-02 | 请求 `no-store` | 写侧不存储是 RFC 语义（建议 v1 实现）；读旁路是项目策略，不是 RFC MUST | F-021 | A + D |
| ADJ-03 | 304 更新/回放 | 先按 §4.3.4 选对象，再按 §3.2 添加/替换+例外；客户端无条件下返回 200+Body；Set-Cookie 不持久化是 D | F-027/F-030/F-031/F-032/F-033 | A + D |
| ADJ-04 | HIT CL / 204 | 非 204 HIT 写 CL 到 Header 是 cloudflared 接入约束（E）；1xx/204 不得发送 CL 是 RFC MUST | F-034/F-035 | E + A |
| ADJ-05 | Age/新鲜度 | 无验证复用必须生成 Age（A）；s-maxage 隐含 proxy-revalidate（A）；Date/Expires/Age 异常分别定义 | F-036/F-037/F-038 | A/B/C |
| ADJ-06 | Vary / AE | 提名头 absent/empty 匹配是 A；候选索引是 D；Vary 支持范围需维护者裁决；多行 AE 需实测/收窄 | F-010/F-011/F-012/F-013/F-014/F-015 | A + D + E |
| ADJ-07 | 不安全方法失效 | 目标 URI 全部变体 MUST 失效；跨源 MUST NOT；同源 Location MAY；用 generation bump 防复活 | F-020/F-023 | A + D |
| ADJ-08 | Cache-Control/头 | 请求指令 advisory、响应指令 MUST；未知指令忽略；非法语法可旁路（D）；§3.1 全量头/Proxy-* 排除；no-transform 需看 Transport | F-024/F-025/F-039/F-040/F-041/F-042/F-043/F-049 | A/B/C/D/E |
| ADJ-09 | D42b 表示契约 | 固定内部 CE 支持范围、未知 BYPASS、保留 q/wildcard、HIT 二次校验；不新增用户 allowlist | F-013/F-014 | D + E |
| ADJ-10 | 配置/D43 | D43 严格性必须落到活跃路径；主配置用 ConfigLayer；未实现功能 D55：禁用 Cache + Warn；JSON/YAML 语义一致 | F-050～F-064 | A/项目契约 |
| ADJ-11 | 再验证请求 | 快照 key 输入，每次 origin 调用构造新请求；保留 proxy 设置的字段与 hostHeader/SNI | F-026 | E |
| ADJ-12 | 并发/范围 | leader/waiter 生命周期独立；CONC-001 验收拆分；后台刷新/Admin/metrics 移出首个闭环 | F-048/F-070/F-083 | 正确性/范围 |
| ADJ-13 | 存储/容量 | per-key 提交线性化；容量账本含在途；tee fail-open；先简单 LRU，后分片 | F-071～F-076/F-091 | 正确性/工程 |
| ADJ-14 | 测试/验证 | 先矩阵后实现；分阶段透明性；临时 worktree 验证；覆盖率不等于正确性 | F-002/F-003/F-077 | 方法 |
| ADJ-15 | 文档真值 | 一次性修订状态与契约；`decisions.md` 唯一状态源；不改变 Accepted 决策 | F-001/F-047/F-063 | 文档 |
| ADJ-16 | 安全/观测 | Location 是代理边界；XFP 需实测；GET Body 旁路；日志字段/哈希修正 | F-044/F-045/F-046/F-080/F-081 | D/F |
| ADJ-17 | 实验/性能 | Edge AE、GTS 采样、性能基准先行；无数据不承诺命中率/优化 | F-015/F-090/F-100 | 证据 |

---

## 3. 关键裁决详述

### ADJ-02 请求 `no-store`：写侧 MUST，读侧是项目策略

**来源**：dsf H-05；dp C1/N3；errata E-01/MD-05；kimi AUD-H04；sub A-03；AR-06；F-021。

**事实**：

- RFC 9111 §5.2.1 把请求缓存指令整体定义为 advisory：缓存 MAY 实现，不要求全部实现。
- §5.2.1.5 的 `no-store` 语义是：缓存 MUST NOT store any part of the request or any response to it；并明确“若请求由缓存中的响应满足，no-store 不适用于已存储的响应”。
- 因此“不得用该请求的响应供其他请求复用”是“不存储”的推论；它不是与“不存储”并列的第二条独立 MUST，也不能把 §5.2.2.5（响应 no-store）直接搬到请求侧。

**裁决**：

1. 建议 v1 选择实现请求 `no-store`（待 PD-05 批准）；若实现，必须遵守写侧 MUST：
   - 不新建共享对象；
   - 不用本次 304 更新已有对象；
   - 不参与会导致响应被其他请求共享的 singleflight 填充；
   - 转发后尽力清理易失副本。
2. 读旁路（完全禁止用已存响应满足当前请求）是 **D**，不是 RFC MUST。v1 建议采用读旁路以简化实现，但必须在需求/ADR 标注为项目策略。写侧是否实现、读侧是否旁路，统一由 PD-05 批准。
3. 审计报告中“请求 no-store 读写均旁路是 RFC MUST”的表述 **驳回**（见 §5）。

**影响**：请求准入、singleflight、304 更新路径都要检查该指令；测试必须拆成“不存储 MUST”与“读旁路策略”两条。

### ADJ-03 304：更新、客户端响应、合并与 Set-Cookie 是四件事

**来源**：dsf H-07；dp C2/N2/A1；errata E-04/E-05/MD-04/MD-19；kimi AUD-H05；sub A-06；F-027/F-030/F-031/F-032/F-033。

**事实**：

- RFC 9111 §3.2：更新存储响应时 MUST add/replace each header，例外为 §3.1 不存储字段、存储响应依赖字段、接收方自动处理并移除的字段、`Content-Length`。
- RFC 9111 §4.3.4：强 validator 不匹配 → MUST NOT 更新；弱 validator → 取最近匹配；无 validator → 仅当候选集只有一个且该响应也无 validator；无匹配 → MUST NOT 更新。
- RFC 9111 §4.3.2：若 304 的 ETag 不在客户端 `If-None-Match` 列表中，缓存 MUST 生成 200，复用存储 Body；客户端条件匹配才可返回 304。
- RFC 9110 §8.6：1xx/204 MUST NOT 发送 CL；304/HEAD MAY 发送 CL，但值必须等于同请求 200/GET 应有的表示长度，否则 MUST NOT。
- `Set-Cookie` 不在 §3.2 通用例外列表；D12“共享缓存不持久化”是项目策略（D），不是 RFC 强制。

**裁决**：

1. **对象选择**：严格按 §4.3.4；v1 先限定 ETag/Last-Modified 两条路径；为 304 写独立纯函数，不做泛化 `mergeHeaders`。
2. **存储更新**：默认添加/替换；不更新 `Content-Length`；不更新存储响应依赖的表示头（如 wire 表示的 `Content-Encoding`）；Vary 变化必须重建变体索引；存储 Body 缺失/损坏 → 视为 MISS，回源完整 GET。
3. **客户端响应**：无客户端条件 → 200 + 存储 Body；客户端条件匹配 → 可 304；ETag 不在客户端列表 → 200。不能把源站 304 无条件转发。
4. **304 的 CL**：不得用它更新存储对象的 CL；但 304 本身可以携带 CL（值等于同请求 200 的表示长度）。审计中“304 MUST NOT 发送 CL”的绝对表述 **驳回**（dp A1 已纠正）。
5. **Set-Cookie**：不写入共享元数据（D12）；本次客户端是否转发按 origin 304 头处理为建议默认，待 PD-04。若选择丢弃，必须在安全文档明确并测试。
6. **三份输出分开定义**：更新后的对象元数据、本次客户端响应头、本次客户端最终状态码与 Body。

### ADJ-04 HIT `Content-Length` 与 204

**来源**：dsf H-11/M-03/M-04；dp C3/A4；errata E-06；kimi AUD-H06；sub A-04/A-07；AR-05/AR-08/AR-21；F-034/F-035。

**事实**：

- `proxy/proxy.go` 只把 `resp.Header` 复制给 `WriteRespHeaders`；HTTP/2 writer 只对 Header 中的 `content-length` 特殊处理；`shouldFlush` 在缺少 CL 时把响应当作流式。
- 因此只设置 `resp.ContentLength` 而不写 `Header["Content-Length"]`，客户端可能收不到 CL。这是 **E（cloudflared 版本特定实现约束）**，不是 HTTP 通用要求。
- RFC 9110 §8.6：1xx/204 MUST NOT 发送 CL；204 无 Body。

**裁决**：

1. 非 204 HIT（200/203 等有 Body）：`Header["Content-Length"] = stored size`，同时 `ContentLength = size`；设置 `StatusCode`/`Status`/`Proto`/`Request`；深拷贝 Header 并剥离 hop-by-hop；Body Close 释放租约。
2. 204 HIT：不设 CL/TE，`Body = http.NoBody`，`ContentLength = 0`。
3. 304/HEAD：不要求发送 CL；若发送，值必须等于同请求 200/GET 的表示长度；v1 可选择不发送。
4. 不得把“所有 HTTP 响应都必须有 CL”写成需求；审计中该泛化表述 **驳回**。

### ADJ-05 Age、Date、Expires 与 s-maxage

**来源**：dp C4/N1；dsf M-01/M-02；errata MD-18；kimi AUD-H06/AUD-M01；AR-09/AR-10；F-036/F-037/F-038。

**事实**：

- RFC 9111 §4：无验证复用存储响应时，缓存 MUST generate an Age header field。
- RFC 9111 §4.2.3/§5.1：Age 计算、解析与多值处理。
- RFC 9110 §6.6.1：无 Date 的接收方 MUST record receipt time，并在缓存/转发时追加 Date；非法 Date 是 C/B（可替换/视作 stale）。
- RFC 9111 §5.3：非法 Expires 视为过去（A）。
- RFC 9111 §5.2.2.10：`s-maxage` 隐含 `proxy-revalidate`；§5.2.2.2：`must-revalidate` 过期后不得 stale。

**裁决**：

1. HIT（无验证复用）必须生成 Age，值 = current_age；`X-Cache` 仍可选。`requirements.md` OBS-001 的“可选 Age”必须修正。
2. Date 缺失 → 用接收时间并追加 Date（A）；Date 非法 → 替换为接收时间或视作 stale（C/B，待 PD-17）；Expires 非法/`0` → 已过期（A）；Age 多值取首、非法忽略（B）；使用 `http.ParseTime` 与单调时钟。
3. `s-maxage` 过期后不得 stale；`must-revalidate`/`proxy-revalidate` 过期后不得 stale；这些规则进入同一 freshness/stale 判定。
4. 不得把 Age 与 X-Cache 并列标为“可选”。

### ADJ-06 Vary、AE 与候选索引

**来源**：dsf H-02/H-03；dp A4/C6；errata E-03/MD-01/MD-02/MD-03；kimi AUD-H01/AUD-H02；sub A-01/A-09；AR-01/AR-02；F-010/F-011/F-012/F-013/F-014/F-015。

**事实**：

- RFC 9111 §4.1：Vary 提名的请求头 absent 只能匹配 absent；`Vary:*` 必失败；多候选默认选择 Date 最新（A）；qvalue 偏好排序是 C。
- `baseKey || variantHash` 没有 baseKey→候选变体索引，无法在请求时知道响应曾用哪些 Vary 头。
- D42b 已裁决变体 Key 保留 q 值与 wildcard 的规范化完整协商指令，**不做可接受编码集合归并**；缺失/空 AE 一律 BYPASS；非空 AE 严格解析，无法解析则旁路。
- 多行 AE 首空值可能被 Transport 追加 gzip 并透明解压；kimi 的实测报告为 `["", "identity"]` → 源站线上 `["", "identity", "gzip"]`。

**裁决**：

1. Vary 提名头匹配（absent/empty、`Vary:*`）是 **A**；候选索引结构是 **D**，不是 RFC MUST。
2. v1 支持范围二选一，待 PD-01：
   - **完整 Vary**：baseKey→有界候选列表 + 逐头规范化 + 304 Vary 重建；或
   - **AE-only**：隐式 AE + `Vary: Accept-Encoding`，其他 Vary 整体旁路。
   无论哪种，存储与查找必须使用同一支持范围；启动恢复必须隔离不支持的旧对象；未来扩展需 schema 版本/迁移。
3. 隐式 AE 与 `Vary: Accept-Encoding` 必须去重，使用同一规范化函数。
4. 多行 AE 建议 v1 只接受恰好一个非空字段行，其他 BYPASS；需真实 Transport 测试固化（PD-13）。
5. 审计中“候选索引是 RFC MUST”的表述 **驳回**；D42b 的“保留 q/wildcard、不集合归并”不得重开。
6. Edge 入站 AE 分布是产品可行性实验（F-015），不推翻 D42b 的协议方向，但决定收益与是否调整缺失 AE 策略。

### ADJ-07 不安全方法失效与缓存关闭窗口

**来源**：dsf H-04；dp C5/A5/A6；errata E-02/MD-06；kimi AUD-H03；sub A-02；AR-03；F-020/F-023。

**事实**：

- RFC 9111 §4.4：非安全方法收到 2xx/3xx 后 MUST invalidate target URI；“invalidate”=删除所有匹配存储响应或标记必须验证；同源 Location/Content-Location 是 MAY；跨源 MUST NOT；“non-error”=2xx/3xx。
- 所有方法都经过 `p.roundTrip` → `Engine.RoundTrip`，引擎必然看到 unsafe 方法。
- 失效必须覆盖同一 target URI 下所有 Vary 变体；用 generation bump 使在途 MISS 提交因 generation 不匹配而放弃。
- 缓存关闭窗口无失效簿记；重启恢复对象可能包含关闭期间被 invalidate 的内容。

**裁决**：

1. 目标 URI 失效是 **A**；覆盖全部 Vary 变体；2xx/3xx 触发，4xx/5xx 不触发。
2. 跨源 Location/Content-Location **MUST NOT** 触发失效；同源是 **MAY**，v1 是否实现待 PD-06。
3. unsafe write-through：CACHE-001 已旁路非 GET/HEAD，满足 §4 的 write-through；不改变原请求/响应。
4. 失效必须与 generation/lease 协调，防止旧任务复活对象。
5. 缓存关闭窗口：不改 STORE-004/LIFE-001；三个方案 a/b/c，建议 c（恢复对象一律先验证/视为 stale），待 PD-11。必须文档化该已知限制。

### ADJ-08 Cache-Control、响应头与 no-transform

**来源**：dp N4/A2/A7；errata E-13/E-14/MD-17；dsf M-19；kimi AUD-M05；sub A-24/A-25；F-024/F-025/F-039/F-040/F-041/F-042/F-043/F-049。

**事实与裁决**：

1. **方向**：请求指令（§5.2.1）整体 advisory，缓存可选择不完全实现；响应指令（§5.2.2）是必须遵守的约束。不得用一个不分方向的解析表。
2. **未知指令**：RFC 9111 §5.2.3 MUST ignore unrecognized directives；不得因为不认识就旁路或改写其他指令。非法语法/重复冲突/参数无法确定 → 项目可选择保守旁路（D），但与“未知指令”分开记录。
3. **响应 no-store/unqualified private**：A，不得存储。`Set-Cookie` 不存储是 D12（更严格），不是 RFC 禁止缓存。
4. **qualified `private="f"`**：RFC 9111 §5.2.2.7 对共享缓存是 MUST NOT store listed fields（A）。v1 保守地把任何 `private` 整条不存，满足该 MUST，且不需要字段级剥离；若未来存储 qualified-private 响应却不剥离字段，才构成 RFC 兼容性缺口。待 PD-12 确认保守路径。
5. **qualified `no-cache="f"`**：§5.2.2.4 是 MAY；v1 暂按无参数 `no-cache`（每次验证）是更严格的项目策略，合法。
6. **`must-understand`**：§5.2.2.3 要求理解对应状态码的缓存要求；不理解的状态码不得存；不能把“状态码在白名单”当作“理解语义”。v1 只存 200/203/204 时需状态码能力表。
7. **`no-transform`**：响应侧 §5.2.2.6 是 MUST NOT transform（A）；请求侧 §5.2.1.6 受 advisory 限定。缓存层自身不重编码不证明整条代理链符合；Go Transport 在缺失 AE 时自动 gzip/解压是 E，需独立实验（F-025）。未获批准不得设置 `DisableCompression`。
8. **§3.1 存储头**：MUST 存全量接收头（含未识别）；Proxy-Authenticate/Proxy-Authorization/Proxy-Authentication-Info MUST NOT 存（除非代理身份纳入 key）；Connection 点名字段可先删；Trailer 不与 header 合并。
9. **hop-by-hop**：RFC 9110 §7.6.1；补 `Proxy-Connection`、`Proxy-Authentication-Info`；动态 Connection 点名始终过滤；保留未知端到端头。
10. **`ignore_origin_no_cache`**：只忽略 `no-cache`，不得绕过 `private`/`no-store`/`must-revalidate`；规则 TTL 只在无显式新鲜度时回退。

### ADJ-09 D42b 的 CE 支持范围

**来源**：dp C6；errata MD-02/MD-03；dsf M-19；D42 Accepted；F-013/F-014。

**裁决**：

1. D42 的“显式编码 allowlist”= **固定内部支持范围**，不是用户可配置项；v1 不需要新增配置字段。
2. 未知编码一律 BYPASS 是 **D（实现策略）**，不是 RFC 结论；不得写成“客户端不接受未知编码”。
3. 响应 CE 可接受性按 RFC 9110 §12.5.3：identity 默认接受；`identity;q=0` 排除；`*;q=0` 排除 identity（除非更具体指令覆盖）；显式编码仅 q>0 接受；多字段按列表解析并完整检查编码链。
4. 变体 Key 保留 q 值与 wildcard，按 D42 规范化；不按可接受集合归并；隐式 AE 与显式 Vary 去重。
5. 存储 Transport 交付的原样字节；HIT 按元数据重建并二次检查可接受性；失败按 MISS 回源（含正常存储规则），不得返回不兼容对象。
6. `Content-Length` 必须与实际存储字节数一致；源站声明不符 → 拒绝存储。
7. 具体允许的 CE 集合（identity/gzip 是否加 br/zstd/deflate）待 PD-02；以 GoToSocial/真实流量数据为依据。

### ADJ-10 配置、D43 与未实现功能

**来源**：dsf H-08/H-09/H-10/H-15/M-11/M-13/M-14/M-15/M-16/M-21/M-22/M-24/M-25/M-26/M-27；errata MD-07/MD-08/MD-09/MD-12；kimi AUD-H10/AUD-M02/AUD-M03/AUD-M04；sub A-08/A-10/A-11/A-13/A-20/A-21/A-22/A-23；AR-13/AR-16/AR-17；F-050～F-064。

**事实与裁决**：

1. D43 已 Accepted：字段级覆盖 + rules 整体替换；泛型 `Optional[T]`/`ConfigLayer` + 前置严格校验 + 独立合并器；JSON 重复键拒绝、严格小写键名、null 拒绝、空缓存文件视为 `{}`；严格性限定在缓存配置子树。
2. **JSON 活跃路径必须补前置 token 扫描**；仅靠结构体解码无法拒绝重复键/大小写/null。
3. **YAML 必须统一到 `ParseYAMLLayer`**；独立缓存文件只允许 `cache` 顶层键；空文件按 `{}`；单文档；大小限制；Anchor/Alias/merge key 按 yaml.v3 实际节点行为分别测试与裁决（PD-20）。未使用 Anchor 不应仅因未使用而报错。
4. **主配置 `cache:` 使用 `*cache.ConfigLayer`**（或等价 presence 结构），不是 `*cache.Config`；在 CLI/主配置接线前修正 0002。
5. **未实现功能**：D55 Accepted（2026-12-13）——所有 Cache 专属配置错误（含显式启用未实现能力）禁用 Cache + Warn，Tunnel 继续；不保留 fail-fast 例外；`metrics` 采用显式设置标记，不改默认值。PD-07 已 Accepted。
6. **hosts 默认 `*`**：v1 要求显式 hosts（首选）或至少文档醒目标注 + 遮蔽测试；待 PD-08。
7. **request_headers**：定义头名大小写、缺失 vs 空、多值合并/任一匹配、value 大小写策略；YAML/JSON 一致。
8. **Validate 纯净性**：token 文件 I/O 移到初始化；`Validate` 只做纯值校验。
9. **环境变量存在性**：用 `LookupEnv` 区分未设置/显式空；CLI 仅显式传入才覆盖。
10. **Warnings**：未实现/被忽略配置按 D55 产生 Warn（禁用 Cache），不得静默接受安全相关配置。
11. **数字尺寸**：不是确认缺陷；补测试/文档，不为此改实现。

### ADJ-11 再验证请求重建

**来源**：dsf H-06；sub A-05；AR-07；F-026。

**裁决**：

- 在调用 origin 之前快照 key 输入（scheme/host/port/path/query/headers/method）。
- 每次 origin 调用从快照构造**新请求**；不保留被 `httpService.RoundTrip` 改写后的 URL/Host。
- 保留原始公网 Host/URL/Header，以及 `proxyHTTPRequest` 设置的 `Connection`、空 UA、`Cf-Warp-Tag-*`、`disableChunkedEncoding` 的 `TransferEncoding`/`ContentLength`。
- 让 `httpService.RoundTrip` 重新执行 hostHeader/SNI 改写。
- 后台刷新使用引擎级 Context（不是客户端 Context），单任务超时。
- 验收：捕获第二次 origin 请求的 URL/Host/Header，与首次对照；覆盖 hostHeader、matchSNI、disableChunkedEncoding、tag 头。

### ADJ-12 并发、范围与验收

**来源**：dsf H-14/M-10；errata MD-10/MD-16；sub A-12；kimi AUD-H07 部分；F-048/F-070/F-083。

**裁决**：

1. **FlightGroup**：leader 使用独立有界 Context；等待者取消不得取消 leader；leader 失败/不可缓存 → 等待者各自回源（有界）；等待者上限满 → 直接回源，不默认 503。
2. **CONC-001 验收拆分**：
   - 成功且可缓存的 100 并发同 Key → origin 恰好一次；
   - leader 失败/不可缓存 → 等待者各自回源，origin 次数 = 等待者数（有界）；
   - 队列满 → 等待者直接回源，不默认 503（或明确可选 503 策略）。
3. **后台刷新/use_stale**：M0 明确关闭；完整 v1 若包含，先定义触发、单对象一个 refresh、引擎 Context、超时、失败保留旧对象、指标；否则修改 requirements/STATIC。待 PD-09。
4. **Admin/metrics/CF 头注入**：移出第一个 MISS/HIT 闭环；配置显式启用按 D55 禁用 Cache + Warn；实现时独立验收。

### ADJ-13 存储、提交与容量

**来源**：kimi AUD-H07/AUD-H08/AUD-M08；dsf M-17/M-18；sub A-14/A-15/A-16；AR-11；errata E-11；F-071～F-076/F-091。

**裁决**：

1. **提交契约**：临时写入 → 完整性校验 → Generation/失效复核 → 原子发布 → 索引可见；定义 per-key 线性化点；不能靠更多锁掩盖竞态；文件失败补偿与 tombstone 明确。
2. **容量契约**：可见对象 + 临时文件 + trash + 在途预留 ≤ `max_size`；写入前原子预留，完成/失败/取消释放；不同 Key 并发不能绕过预算；实际 Body 超声明时更新/中止；预留不足只透传。
3. **tee/故障**：写失败立即放弃临时对象并继续完整转发 origin Body；客户端断开中止缓存写入；HIT 先打开+校验再发 Header；中途读失败返回错误/关闭；明确 panic recover；故障注入。
4. **淘汰**：先容量账本与安全上限；简单 LRU/近似 LRU 足够；不预做 64 分片/后台淘汰器/复杂访问时间；由性能数据驱动。
5. **持久性**：`durability=full` 对父目录 fsync；`none` 明确可能丢对象但不得命中半成品；跨平台语义待 PD-18。
6. **路径规范化**：Key 与规则匹配使用同一规范形式；测试 `%2f`、`..`、大小写。
7. **透明性**：按阶段做 disabled/BYPASS、tee、HIT、并发的 A/B 对照，不要求第一天完成全部场景。

### ADJ-14 测试与验证方法

**来源**：dsf H-12/H-16；errata E-07/E-08/MD-13；kimi AUD-H09；sub 第七节；F-002/F-003/F-077。

**裁决**：

1. 先建测试矩阵，再按功能逐项“先写失败测试”；不要求在写任何数据路径代码之前完成全部测试。
2. 每个阶段验收只覆盖已实现范围；未实现项标 N/A/Deferred，不标通过。
3. 验证在仓库外临时 worktree/副本执行；记录 commit、Go 版本、命令、退出码、关键输出；不污染被审计工作区。
4. 覆盖率 77.5% 是配置骨架覆盖率，不是缓存协议正确性；不得用覆盖率替代行为测试。
5. 本次审计的实际运行记录见 `baseline-verification.md`；未运行的检查（干净组装、E2E、实验）不得写成通过。

### ADJ-15 文档真值与需求修正

**来源**：dsf H-01/M-23/L-15；kimi AUD-M07；sub A-19/A-20/A-21/A-22；dp 第五节；F-001/F-047/F-063。

**裁决**：

1. 阶段 A 一次性修订 `README.md`、`docs/README.md`、`architecture.md`、`implementation-plan.md`、`schedule.md`、`testing.md`、`phase0-recon.md`、`config-reference.md`、`gotosocial.md`、`decisions.md` 中过期状态/旧 AE/旧 304/旧 D1-D43 表述。
2. `decisions.md` 是唯一状态源；其他文档只引用，不复制状态词；历史记录标明“当时状态”。
3. `requirements.md` 需修正/新增：Age MUST、unsafe invalidation、请求 no-store、Vary 匹配、304 更新规则、204 CL、CONC-001 验收、404/410 负缓存承诺；新增编号需维护者确认。
4. `gotosocial.md` 的“默认返回 304”必须改为“无客户端条件 200+Body；条件匹配可 304”。
5. 不改变任何 Accepted 决策的状态；需要改变行为的，走 Proposed→维护者批准。
6. 文档修订不等于实现；实现状态单独记录。

### ADJ-16 安全边界与观测

**来源**：dsf M-05/M-06/M-07/L-02/L-07/L-08；errata E-10；kimi AUD-M05/AUD-M06/AUD-L01；sub A-17；AR-12/AR-14/AR-15/AR-22；F-044/F-045/F-046/F-080/F-081。

**裁决**：

1. **Location/Content-Location**：这是代理/源站安全边界，不是缓存独有。默认对指向非公网 Host 的响应旁路（D，建议）；记录源站真实行为；不把“重写所有内部地址”当缓存层默认职责。
2. **X-Forwarded-Proto**：D50 已 Accepted（固定 scheme token，XFP/URL.Scheme 不决定身份）；E-001 保留为信息性证据。不得无条件信任客户端 XFP。
3. **GET/HEAD Body**：非空 Body 一律 BYPASS（D）；不改变原代理转发。
4. **日志**：`cache_key_hash` 改名或使用真实对象 key 哈希；补 OBS-003 字段；不记录 Body/Cookie/Authorization/完整 query/token；host 脱敏可选但生产建议默认；不输出冲突的 Age/Cache-Status 头。

### ADJ-17 实验与性能

**来源**：dsf H-13/M-30；errata E-09/MD-14/MD-15；F-015/F-090/F-100。

**裁决**：

1. Edge AE 分布与 GoToSocial 响应/条件请求采样是**阶段 A/C 前的产品可行性实验**，不能由单元测试替代。
2. 性能基准在数据路径实现后采集；无数据不承诺命中率、RSS、恢复时间，也不预先增加 worker/分片/异步队列。
3. 实验只记录脱敏分类/头字段，不记录用户内容；结果写入 `verification.md` 或独立实验记录，不写入审计原文。

---

## 4. RFC 条款分类矩阵

| 主题 | 条款 | 等级 | 项目处理 | 关联 F |
| --- | --- | --- | --- | --- |
| Vary 提名头 absent 只能匹配 absent | RFC 9111 §4.1 | A | 不同标记；存储/查找同范围 | F-011 |
| `Vary:*` 必失败 | RFC 9111 §4.1 | A | 不存不命中 | F-011 |
| 多候选默认选择 Date 最新 | RFC 9111 §4.1 | A | 有候选时的默认 | F-010 |
| qvalue 偏好排序 | RFC 9111 §4.1 | C | D42 保留 q 值，不做集合归并 | F-013 |
| Vary 候选索引结构 | 项目实现 | D | 有界候选/或 AE-only | F-010 |
| unsafe 方法 target URI 失效 | RFC 9111 §4.4 | A | 全部变体；2xx/3xx；generation bump | F-020 |
| 同源 Location/Content-Location 失效 | RFC 9111 §4.4 | C | 可选项，待 PD-06 | F-020 |
| 跨源失效 | RFC 9111 §4.4 | A（MUST NOT） | 永不触发 | F-020 |
| 请求 no-store 不存储 | RFC 9111 §5.2.1.5 | A（若实现；待 PD-05） | 写侧 MUST；读旁路 D | F-021 |
| 请求 no-cache（未验证不复用） | RFC 9111 §5.2.1.4（advisory） | C | v1 按语义执行：强制同步再验证（复用 T7）；无 validator 则无条件 MISS | F-022 |
| 请求 max-age/max-stale/min-fresh/only-if-cached | RFC 9111 §5.2.1 | C/advisory | v1 不支持，标准差异表文档化 | F-022 |
| 304 添加/替换+例外 | RFC 9111 §3.2 | A | CL/表示依赖头/§3.1 例外 | F-033 |
| 304 validator 选择 | RFC 9111 §4.3.4 | A | strong/weak/none 三支 | F-030 |
| 304 客户端 200/304 | RFC 9111 §4.3.2 | A | 无条件下 200+Body | F-031 |
| 304 Set-Cookie 不持久化 | 项目 D12 | D | 项目策略，非 RFC 例外 | F-032 |
| 1xx/204 不发送 CL | RFC 9110 §8.6 | A | NoBody，无 CL/TE | F-035 |
| 304/HEAD 发送 CL | RFC 9110 §8.6 | C（有条件） | MAY，值须等于 200/GET 表示长度 | F-033/F-034 |
| HIT 写 CL 到 Header | cloudflared 接入 | E | 非 204 HIT 必须写 Header | F-034 |
| 无验证复用生成 Age | RFC 9111 §4 | A | HIT 必须生成 | F-036 |
| Date 缺失用接收时间 | RFC 9110 §6.6.1 | A | 记录并追加 Date | F-037 |
| Date 非法 | RFC 9110 §6.6.1 / RFC 9111 §4.2 | C/B | 替换或视作 stale，待 PD-17 | F-037 |
| Expires 非法→过去 | RFC 9111 §5.3 | A | 视为已过期 | F-037 |
| Age 多值/非法 | RFC 9111 §5.1 | B | 取首/忽略 | F-037 |
| s-maxage 隐含 proxy-revalidate | RFC 9111 §5.2.2.10 | A | 过期不 stale | F-038 |
| must-revalidate 过期不 stale | RFC 9111 §5.2.2.2 | A | 统一 freshness 判定 | F-038 |
| 响应 no-store/private | RFC 9111 §5.2.2.5/§5.2.2.7 | A | 不存 | F-043 |
| qualified private 字段级 | RFC 9111 §5.2.2.7 | A（MUST NOT store listed） | v1 整条不存（保守满足） | F-041 |
| qualified no-cache | RFC 9111 §5.2.2.4 | C | 暂按无参数 no-cache（更严格） | F-041 |
| must-understand | RFC 9111 §5.2.2.3 | A（理解时） | 状态码能力表；不理解不存 | F-041 |
| 未知 Cache-Control 指令 | RFC 9111 §5.2.3 | A（ignore） | 忽略，不影响已知指令 | F-024 |
| 非法/重复冲突 Cache-Control | 项目策略 | D | 保守旁路 | F-024 |
| 响应 no-transform | RFC 9111 §5.2.2.6 | A（MUST NOT transform） | 缓存不重编码；Transport 行为另测 | F-025 |
| 请求 no-transform | RFC 9111 §5.2.1.6 | C/advisory | 项目策略 | F-025 |
| immutable | RFC 8246 | B | 仅新鲜期跳过验证；过期再验证 | F-042 |
| §3.1 全量头存储 | RFC 9111 §3.1 | A | 存全量含未识别 | F-039 |
| Proxy-* 不存储 | RFC 9111 §3.1 | A（MUST NOT） | 排除 Proxy-Authenticate/Authorization/Authentication-Info | F-039 |
| hop-by-hop 删除 | RFC 9110 §7.6.1 | A | 固定清单+动态 Connection | F-040 |
| Location 内部地址 | 项目安全策略 | D | 默认旁路非公网 Location | F-044 |
| GET/HEAD Body | 项目策略 | D | 非空 Body 旁路 | F-045 |
| X-Forwarded-Proto | 项目假设 | F | 需 Edge 实验；无法证明则固定 https | F-046 |

---

## 5. 被驳回或纠正的审计结论

| 结论 | 来源 | 裁决 | 理由 |
| --- | --- | --- | --- |
| 请求 `no-store` 读写均旁路是 RFC MUST | dsf H-05 原表述；AR-06 | Rejected | §5.2.1 请求指令 advisory；§5.2.1.5 只强制不存储；读旁路是 D |
| 304 的 `Set-Cookie` 是 RFC §3.2 通用例外 | dsf/早期 review | Rejected | §3.2 例外不含 Set-Cookie；不持久化是 D12 |
| 304 MUST NOT 发送 Content-Length（绝对） | dp 第六节 A4 原表述 | Rejected/Corrected | §3.2 禁止用 304 的 CL 更新存储对象；RFC 9110 §8.6 允许 304 在值等于 200 表示长度时发送 CL |
| HIT 必须写 CL 是 HTTP 通用 MUST | dsf H-11/AR-08 的泛化读法 | Corrected | 是 cloudflared `WriteRespHeaders` 接入约束（E）；204/1xx 才是 RFC MUST NOT |
| Vary 候选索引是 RFC MUST | dp 第六节原表 | Rejected | §4.1 匹配是 A；索引结构是 D |
| Age 是可选诊断头 | `requirements.md` OBS-001 | Rejected | RFC 9111 §4 MUST generate Age |
| 未知 Cache-Control 指令可保守旁路 | dsf M-19 早期混写 | Rejected | §5.2.3 MUST ignore；旁路只适用于非法/冲突（D） |
| qualified private 只是 SHOULD/MAY | dp 第六节原表 | Corrected | §5.2.2.7 是 MUST NOT store listed；保守“整条不存”满足 |
| 先设计复杂 LRU/64 分片/后台淘汰 | dsf M-17 倾向 | Rejected | 先容量账本；复杂结构由数据驱动 |
| “标准库足够”= 所有功能都应自研 | dsf E-12 早期读法 | Corrected | 分别评估解析器/原子提交/FlightGroup；可用库但需覆盖评估 |
| 内部 Location 泄漏是缓存造成的 | dsf M-05 早期归因 | Corrected | 未修改的 cloudflared 也可能透传；缓存改变留存时间/复用范围 |
| Edge 入站 AE 未测是协议缺陷 | dsf H-13 早期读法 | Corrected | 是产品可行性实验；不推翻 D42b 协议方向 |
| 所有 High 都是运行时故障 | dsf 早期分级 | Corrected | 数据路径未实现；多数是设计缺口/待办 |
| 304/HEAD 绝不能有 CL | dp 第六节原表述 | Rejected | MAY，但值须等于 200/GET 表示长度；1xx/204 才是 MUST NOT |
| 请求 no-store 的“不得供其他请求复用”是独立 RFC MUST | 早期 review | Corrected | 是“不存储”的推论；不得把 §5.2.2.5 搬到请求侧 |

---

## 6. 与 Accepted ADR 的关系（不得重开）

以下决策已 Accepted，本次审计不得改变；若发现冲突，先记录 Proposed 决策，由维护者批准：

- **D42**（含 D42b）：保留 Transport 默认行为；缺失/空 AE 旁路；变体 Key 保留 q 值与 wildcard 的规范化完整协商指令，**不按可接受集合归并**；响应 CE 整链校验；存储 Transport 交付字节；HIT 二次校验失败按 MISS 回源；`Content-Length` 一致性；`representation` 属 schema 版本。
- **D43**：ConfigLayer + 字段级覆盖 + rules 整体替换 + 前置严格校验；JSON 重复键/严格小写/null 拒绝；空缓存文件 `{}`；CLI 仅显式 flag；反射同步测试。
- **D44**：v1 规则匹配仅请求阶段属性；响应头规则条件 v2；响应头安全准入由 T3 独立执行。
- **D6/D12/D13/D17/D32/STORE-004/LIFE-001**：generation、Cookie 旁路、隐式 AE、singleflight 语义、配置重启、恢复/关闭语义不得被审计建议绕过。

本次审计**不新增 ADR**、不修改 Accepted 状态；需要长期遵守的新结论先进入 `pending-decisions.md`，由维护者批准后再写 `decisions.md`。

---

## 7. 未决与证据缺口

| 编号 | 问题 | 状态 | 影响 |
| --- | --- | --- | --- |
| PD-01 | v1 完整 Vary 还是 AE-only | 待裁决 | F-010/F-011/F-014 |
| PD-02 | CE 固定支持集合 | 待裁决 | F-013 |
| PD-03 | AE 语法子集/q 规范形式 | 部分已由 D42 决定，残留待确认 | F-013 |
| PD-04 | 304 Set-Cookie 客户端策略 | 待裁决 | F-032 |
| PD-05 | 请求 no-store v1 范围（写侧实现 + 读旁路） | 待裁决（建议实现写侧 + 读旁路） | F-021 |
| PD-06 | 同源 Location/Content-Location 失效 | 待裁决 | F-020 |
| PD-07 | 未实现功能 fail-fast vs warning | 已由 D55 Accepted 解决（禁用 Cache + Warn） | F-053/F-054 |
| PD-08 | JSON/YAML 是否要求显式 hosts | 待裁决 | F-057 |
| PD-09 | background refresh/use_stale 是否进 v1 | 待裁决（建议 M0 关闭） | F-048 |
| PD-10 | 是否引入 pquerna/cachecontrol | 待裁决（建议先不引入） | F-013/F-042 |
| PD-11 | 缓存关闭窗口方案 a/b/c | 待裁决（建议 c） | F-023 |
| PD-12 | qualified private 保守路径确认 | 待确认 | F-041 |
| PD-13 | 多行 AE 是否只接受单非空字段行 | 待裁决（建议是） | F-012 |
| PD-14 | 客户端条件请求 v1 是否全旁路 | 待裁决（建议是） | F-027 |
| PD-15 | 已由 D50 解决（固定 scheme token） | Accepted（2026-12-11） | F-046 |
| PD-16 | CONC-001 验收拆分 | 待确认 | F-070 |
| PD-17 | 非法 Date 替换 vs 视作 stale | 待裁决 | F-037 |
| PD-18 | Windows/平台范围 | 待裁决 | F-075/F-082 |
| PD-19 | 404/410 负缓存承诺 | 待裁决 | F-047 |
| PD-20 | YAML Anchor/Alias/merge key 策略 | 待测试/裁决 | F-051 |

**证据缺口**：Edge 入站 AE（F-015）、D42b 第二层（F-014）、no-transform 链路（F-025）、XFP（F-046）、GTS 采样（F-100）、性能（F-090）。

---

## 8. 冻结声明

- 本文件只裁决**本次审计范围内**的问题；不扩大审计范围、不新增参考项目、不改 `STORE-004`/`LIFE-001`/`D42`/`D43`/`D44`。
- 审计报告中的 High 不等于必须立即改代码；本文件已把“RFC MUST/项目策略/实现约束/未验证风险”分开。
- 未在 `docs/review/baseline-verification.md` 记录的运行，不得声称通过。
- 下一步不是直接写缓存数据路径，而是：阶段 A 文档真值 + 未决裁决；阶段 B 配置/验证基线；阶段 C 协议纯函数；阶段 D 数据路径。见 `implementation-order.md`。
