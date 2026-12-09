# cloudflared-cache 独立审计报告（第二轮定点复核修订版）

> 本轮为**只读定点复核**，修正第一轮报告中的标准分类错误、证据不足的推断与问题分级。未修改任何代码、测试、配置、文档、ADR、依赖或补丁。
> 复核依据：RFC 9111 全文（`rfc-editor.org/rfc/rfc9111.txt`，已拉取核对）、锁定版本 cloudflared 源码（`.build/2026.3.0/`）、仓库当前文档与代码。
> 本文件为修订结论，取代 `dp.md` 首版。

---

## 〇、复核方法说明

- 每项修正均给出：RFC 条款或源码路径、项目证据、原报告结论、修订结论、是否影响 v1、是否需要测试、是否需要维护者裁决。
- 标准符合性按六类标记：**A = RFC MUST/MUST NOT；B = RFC SHOULD/SHOULD NOT；C = RFC MAY；D = 项目主动选择的更严格策略；E = cloudflared 版本特定实现约束；F = 尚未证实的推测**。
- 问题分级按五类区分：**缺陷（已实现代码中的实际缺陷）/ 设计缺口（已批准设计中的缺口）/ 待办要求（尚未实现功能的必需行为）/ 可选增强 / 未验证风险**。缓存数据路径尚未实现，故所有 HTTP 语义项均属「设计缺口/待办要求」，**不描述为已发生的运行时故障**。

---

## 一、必须纠正的原报告结论

### C1 — 请求 `no-store` 被错误描述为「读写均旁路」的 RFC MUST

| 项 | 内容 |
| --- | --- |
| RFC/源码依据 | RFC 9111 §5.2.1.5；末尾注：「if a request containing this directive is satisfied from a cache, the no-store request directive does not apply to the already stored response」 |
| 项目证据 | `requirements.md` CACHE-001 / RULE-002 无请求侧 `no-store`；`architecture.md` §6.1 请求准入未含 `no-store` |
| 原报告结论 | §4.1 表把「请求 no-store」标为 A（§5.2.1.5 MUST NOT store），问题 H4 写「请求含 no-store 读写均旁路」 |
| 修订结论 | RFC 9111 §5.2.1.5 的 MUST 仅针对**写侧**：不得存储该请求及其响应（非易失 + 尽快清易失）。**读侧不在 MUST 范围内**——RFC 明确允许用已存响应满足该请求。故：写侧 = A；读侧旁路 = D（项目可更严格，但非 RFC） |
| 是否影响 v1 | 是。最低要求是「请求含 no-store 时该响应不落盘」；「是否也旁路读」是产品取舍 |
| 是否需要测试 | 是：请求 no-store 的 MISS 不写盘（写侧，MUST）；读侧行为单独测试并标为项目策略 |
| 是否需要裁决 | 是：读侧是否旁路（建议保守旁路，但须在文档中标注为项目策略而非 RFC 要求） |

### C2 — 304 合并把 Content-Length / Set-Cookie / Vary 笼统标为「A（RFC MUST）」是错的

| 项 | 内容 |
| --- | --- |
| RFC/源码依据 | RFC 9111 §3.2、§4.3.4、§7.3；RFC 6265 §3 |
| 项目证据 | `architecture.md` §10（只写「按 RFC 合并允许更新的头」）；`requirements.md` FRESH-001 |
| 原报告结论 | §4.1 表「304 头合并例外（Content-Length/Set-Cookie/Vary）| 不完整 | A（§3.2/§4.3.4）」 |
| 修订结论 | 三者性质不同，不得笼统归 A：<br>1. **Content-Length**：§3.2 明确列为更新时的唯一具名例外「The Content-Length header field」，MUST NOT 用 304 的 CL 覆盖存储值 = **A**。<br>2. **Set-Cookie**：§3.2 未列为例外；§7.3 与 RFC 6265 §3 明确「Set-Cookie 的存在不禁止缓存」。项目 D12 不存 Set-Cookie 响应是**更严格策略 = D**，非 RFC 要求。<br>3. **Vary**：§3.2 通用规则「MUST add/replace each header field」，Vary 是正常头，被更新是 **A（通用规则）**；更新后重建变体索引是**项目内部一致性**，非 RFC MUST。<br>4. 另缺 §4.3.4 的**验证器匹配规则**（见 N2）。 |
| 是否影响 v1 | 是（T7 再验证） |
| 是否需要测试 | 是：304 带不同 CL / Set-Cookie / Vary / 不匹配 strong validator |
| 是否需要裁决 | 是：304 中 Set-Cookie 是「转发给客户端但不写入存储」还是「整体不缓存」 |

### C3 — HIT 写 Content-Length 应重标为 cloudflared 实现约束（E），并已核实（非推断）

| 项 | 内容 |
| --- | --- |
| 源码依据（已核实） | `proxy/proxy.go:248-257` 只复制 `resp.Header` 给 `WriteRespHeaders`，不传 `resp.ContentLength`；`connection/http2.go:250-254` 仅当 header map 含 `content-length` 才转发该头；`connection/quic_connection.go:297-303` 仅遍历 header map 写 metadata。二者**均不读 `resp.ContentLength`** |
| 项目证据 | `architecture.md` §6.2、`implementation-plan.md` T6 未写明该约束 |
| 原报告结论 | H6/AR-08 将「HIT 必须写 Content-Length 头」列为问题，但未区分 RFC 与实现约束，未给最终源码行号 |
| 修订结论 | HIT 仅设 `resp.ContentLength` 而不在 `Header["Content-Length"]` 写值，客户端/Edge **收不到** CL 头。这是 **cloudflared 版本特定实现约束（E）**，不是 RFC 要求。RFC 侧的真实 MUST（A）是 204/1xx 不得发送 CL（RFC 9110 §8.6） |
| 是否影响 v1 | 是（T6 HIT） |
| 是否需要测试 | 是：HIT 的 Header 含正确 CL、204 无 CL |
| 是否需要裁决 | 否（实现约束，无歧义） |

### C4 — Age 被笼统并入「Date/Expires/Age 回退」，且 requirements 把 Age 标为「可选」是错的

| 项 | 内容 |
| --- | --- |
| RFC/源码依据 | RFC 9111 §4（「When a stored response is used to satisfy a request without validation, a cache MUST generate an Age header field...」）、§4.2.3、§5.1、§5.3 |
| 项目证据 | `requirements.md` OBS-001 写「可选 X-Cache 和 Age」；`architecture.md` §7 有 Age 公式并写「返回缓存响应时重算 Age」，但未写 MUST |
| 原报告结论 | M3 把「Expires/Date/Age 缺回退与非法值策略」合并，未单独指出 HIT Age 生成的 MUST |
| 修订结论 | **Age 输出**（无验证复用存储响应时必须生成 Age）= **A（MUST，§4）**；`requirements.md` 把 Age 与 X-Cache 并列标「可选」**不正确**——X-Cache 是项目可选，Age 是 RFC MUST。<br>**Age 解析**（§5.1 list 取首值、非法忽略）= **B（SHOULD）**。<br>**Age 计算**（§4.2.3 公式，architecture §7 正确）+ 「Date 缺失用接收时间」「非法 Date/Expires 视为 stale」回退策略未写入 |
| 是否影响 v1 | 是（T3/T6 必须生成 Age；OBS-001 措辞须改正） |
| 是否需要测试 | 是：HIT 无验证时含正确 Age；Age 多值取首、非法忽略 |
| 是否需要裁决 | 否（§4 MUST 明确；只需改文档措辞） |

### C5 — 非安全方法失效：补充「engine 必经」「无匹配规则请求」「跨源 MUST NOT」「在途竞态」四点

| 项 | 内容 |
| --- | --- |
| RFC/源码依据 | RFC 9111 §4.4（MUST invalidate target URI；MAY invalidate Location/Content-Location；origin 不同则 MUST NOT invalidate）；`proxy/proxy.go:201-236` + patch 0001 |
| 项目证据 | `requirements.md` CACHE-001 只写「POST 等永不读写缓存」；`architecture.md` §17 无失效路径 |
| 原报告结论 | H3 只写「非 GET/HEAD 的 2xx/3xx 后失效目标 URI」，未回答四点 |
| 修订结论 | 1. **engine 必经**：已核实 `proxyHTTPRequest` 对所有方法（含 POST/PUT/DELETE）都走 `p.roundTrip` → `Engine.RoundTrip`，engine 必然看到不安全方法。<br>2. **无匹配规则请求**：失效按 target URI（baseKey）删除已存对象，与该不安全请求本身是否命中缓存规则无关；无已存对象时是廉价 no-op。故「无规则请求」也应走失效检查。<br>3. **跨源**：Location/Content-Location 失效是 MAY（C），但 origin 不同则 MUST NOT（A）。<br>4. **在途竞态**：失效必须走 D6 generation bump，使在途 MISS 填充提交因 `generation != expected` 放弃（architecture §8.3/§12.2 已设计，失效路径尚未接线） |
| 是否影响 v1 | 是（T2 增加不安全方法失效入口） |
| 是否需要测试 | 是：POST 200 后 GET 不命中；POST 5xx 不失效；跨源 Location 不失效；在途 MISS + 失效竞态 |
| 是否需要裁决 | 否（MUST 明确）；「是否实现 MAY 的 Location/Content-Location 失效」可维护者裁决 |

### C6 — D42b 未知编码：明确「固定支持范围 + 未知 BYPASS」即可，不新增可配置 allowlist

| 项 | 内容 |
| --- | --- |
| RFC/源码依据 | RFC 9110 §12.5.3；`decisions.md` D42（「单独维护显式编码 allowlist」） |
| 项目证据 | `decisions.md` D42 响应 CE 可接受性段 |
| 原报告结论 | D42b 遗漏写「未知编码的显式 allowlist 及与 wildcard 的交互测试未定义」，易被读成需可配置 allowlist |
| 修订结论 | D42 的「显式编码 allowlist」= **固定内部支持范围**（identity/gzip/deflate/br 等），非用户可配置。**固定支持范围 + 未知编码 BYPASS 足以满足 v1** 的正确性与安全；无需新增可配置 allowlist，也无需为未来预留配置项 |
| 是否影响 v1 | 是（T3 实现固定编码集合纯函数） |
| 是否需要测试 | 是：已知编码通过、未知 token→BYPASS、`*` 与固定集合交互 |
| 是否需要裁决 | 否（遵循既有 D42 裁决即可） |

---

## 二、新发现的遗漏

**N1 — Age 输出 MUST（RFC 9111 §4）未进入需求，OBS-001「可选 Age」措辞错误。**
- 证据：`requirements.md` OBS-001；RFC 9111 §4。
- 影响：T3/T6 若无 Age 生成，HIT 违反 MUST。
- 处理：OBS-001 改为「HIT（无验证复用）必须生成 Age，值 = current_age；X-Cache 仍可选」。属 A，P0。

**N2 — 304 侧验证器匹配规则（§4.3.4）未定义。**
- 证据：RFC 9111 §4.3.4（strong validator 不匹配则 MUST NOT 更新；weak validator 取最近匹配；无 validator 仅限单对象且双方无 validator）；`requirements.md` FRESH-001 只写「304 保留 Body 合并头」。
- 影响：T7 若不校验 304 的 ETag 是否匹配存储对象，可能用不相关 304 覆盖正确对象。
- 处理：FRESH-001 补验证器匹配；测试 304 不匹配 ETag 时不得更新。属 A，P0。

**N3 — 请求 no-store 的「读侧可命中」未被区分（与 C1 同一事实，作为独立遗漏登记）。**
- 影响：若未来实现把「读写都旁路」当成 RFC 义务，会不必要地牺牲命中率，且混淆 RFC 与项目策略。

**N4 — §3.1 存储头字段规则未完整覆盖。**
- 证据：RFC 9111 §3.1「MUST include all received header fields（含未识别）」，但 Proxy-Authenticate/Proxy-Authorization/Proxy-Authentication-Info 不得存储。
- 影响：T5 存储时可能丢弃未识别头（违反 §3.1 MUST），或误存代理专属头。
- 处理：`architecture.md` §8.2 补「存全量头 + 代理专属头排除」。属 A（存全量）/ 项目策略，P1。

**N5 — 请求 no-cache（§5.2.1.4）语义措辞可更准。**
- 证据：§5.2.1 总述「advisory; MAY implement」；§5.2.1.4 定义 no-cache 请求「未经成功验证不得复用」。
- 原报告归「advisory」可保留；若 v1 实现请求 no-cache，须按 §5.2.1.4 强制验证。属 C，P3。

**N6 — s-maxage 还允许共享缓存复用带 Authorization 的响应（§5.2.2.10 末句）。**
- 项目 D12 选择更严格旁路，属 D；原报告只说 s-maxage 隐含 proxy-revalidate，未提 Authorization 效应。属 D，无强制影响，登记备忘。

---

## 三、可以保留的原结论

以下结论经复核仍成立，予以保留（均已在首版给出证据，此处不重复展开）：

1. **总体判断**：架构合理、方向正确；缓存数据路径未实现，缓存正确性无法验证；无 Critical；D42a 事实成立、D42b 契约自洽；D43 未接线导致双解析/双合并漂移；PROBE 配置被接受却无实现。
2. **Vary 匹配 absent vs 空值（H1）**：A，RFC 9111 §4.1「absent can only match absent」。保留。
3. **Vary 候选变体查找缺失（H2）**：A（§4.1「if multiple stored responses match, choose one」的必然推论）。保留。
4. **再验证复用被 origin 改写的请求（H7）**：E，已核实 `origin_proxy.go:35-59` 原地改写。保留。
5. **s-maxage 隐含 proxy-revalidate（M2）**：A，§5.2.2.10。保留。
6. **两套 YAML 解析 + 两套合并逻辑（M4）**：已实现代码中的实际缺陷（漂移风险）。保留，重新分级见第四节。
7. **PROBE 配置被接受/校验却无实现（M5）**：已实现代码（配置）+ 未实现（运行时）的缺陷。保留。
8. **X-Forwarded-Proto 信任边界未实测（M6）**：F（未验证）。保留。
9. **GET 带 Body 未旁路（M7）**：D（项目策略，非 RFC；键不含 Body 的健壮性考虑）。保留，重标为 D。
10. **磁盘写失败/慢盘错误路径未定义（M8）**：待办要求（故障注入）。保留。
11. **Location/Content-Location 内部地址泄漏（M9）**：D（安全加固）。保留。
12. **参考项目/通用库结论**：Nginx/Varnish/Caddy/Souin 对照、标准库/自研 FlightGroup/pquerna 评估。保留。
13. **D42/D43/D44 决策审查结论**。保留。

---

## 四、修订后的优先级清单

统一定义：

- **P0**：RFC MUST/MUST NOT 级契约缺口，进入 T2/T3/T6/T7 前必须写入需求并落地为失败测试（阻塞实现正确性）。
- **P1**：v1 内必须解决的正确性/一致性缺口（不含 P0 的 MUST，含已实现代码缺陷与已核实实现约束）。
- **P2**：可 v1 后解决或需明确接受的项目策略/未验证风险/加固项。
- **P3**：可选增强或仅登记备忘。

| 优先级 | 项 | 类别标记 | 性质（缺陷/设计缺口/待办/可选/未验证） | 是否改架构 | 是否改外部行为 | 是否增依赖 | 是否需要维护者裁决 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| P0 | 请求 no-store 写侧不落盘（§5.2.1.5）+ 读侧策略（C1） | A + D | 设计缺口/待办 | 否 | 是（缓存写行为） | 否 | 是（读侧） |
| P0 | 304 更新拆分：CL 不更新 + 验证器匹配（§3.2/§4.3.4，C2/N2） | A | 设计缺口 | 否 | 是 | 否 | 是（Set-Cookie 处理） |
| P0 | 204 无 Content-Length（RFC 9110 §8.6） | A | 待办 | 否 | 是 | 否 | 否 |
| P0 | 非安全方法失效 + 跨源 MUST NOT + 在途竞态（§4.4，C5） | A | 设计缺口 | 是（失效入口） | 是 | 否 | 否 |
| P0 | Vary absent/空值 + 候选索引（§4.1，H1/H2） | A | 设计缺口 | 是（索引） | 是 | 否 | 否 |
| P0 | HIT 生成 Age（§4，C4/N1） | A | 待办 | 否 | 是 | 否 | 否（改文档措辞） |
| P1 | HIT 写 Content-Length 到 Header（E，C3） | E | 待办（已核实约束） | 否 | 是 | 否 | 否 |
| P1 | s-maxage 隐含 proxy-revalidate（§5.2.2.10） | A | 待办 | 否 | 是 | 否 | 否 |
| P1 | Date/Expires/Age 回退与非法值 + 单调时钟（§4.2.1/§4.2.3/§5.1/§5.3） | A/B | 待办 | 否 | 是 | 否 | 否 |
| P1 | D42b 固定编码范围 + 未知 BYPASS 纯函数（C6） | A/D | 待办 | 否 | 是 | 否 | 否 |
| P1 | ConfigLayer 统一（删手写覆盖，M4） | — | 已实现代码缺陷 | 否 | 否 | 否 | 否 |
| P1 | probe.enabled 拒绝或 warning（M5） | D | 已实现代码缺陷 | 否 | 是 | 否 | 是 |
| P1 | 真实 httptest + newHTTPTransport 验证（非 mock） | — | 测试方法 | 否 | 否 | 否 | 否 |
| P2 | GET 带 Body 旁路（M7） | D | 项目策略 | 否 | 是 | 否 | 是 |
| P2 | Location/Content-Location 内部地址（M9） | D | 安全加固 | 否 | 是 | 否 | 否 |
| P2 | 磁盘写失败/慢盘错误路径 + 故障注入（M8） | — | 待办 | 否 | 否 | 否 | 否 |
| P2 | X-Forwarded-Proto 信任（M6） | F | 未验证风险 | 否 | 是 | 否 | 是（需实验） |
| P2 | 一致性小项：JSON/YAML `allow_cookie_public`、`cache_key_hash` 口径、单次读 env、`probe.interval` 来源（L1/L6/L7/L8） | — | 已实现代码缺陷 | 否 | 部分 | 否 | 否 |
| P3 | 请求 no-cache/max-age（N5） | C | 可选 | 否 | 部分 | 否 | 否 |
| P3 | 客户端条件请求/HEAD 更新（§4.3.2/§4.3.5） | C | 可选 | 否 | 部分 | 否 | 否 |
| P3 | RFC 5861/9211 | D | 可选 | 否 | 部分 | 否 | 否 |

**重新分级要点**：原报告把 7 项标为 High，其中只有「已实现代码缺陷」是 M4、M5、L1/L6/L7/L8（均为 Medium/Low）；其余 HTTP 语义项（Vary、304、204、no-store、非安全失效、Age、HIT CL）因数据路径未实现，均为**设计缺口/待办要求**，不是已发生的运行时故障。故 High 数量应从「运行时缺陷」语义上归零，统一落入 P0/P1 的契约缺口清单。

---

## 五、对下一阶段实施顺序的影响

1. **T1（配置 + 引擎骨架）**：除既定的 ConfigLayer 统一（P1）外不变；`probe.enabled` 拒绝/warning 的裁决应在 T1 定案，避免带病进入 T2。
2. **T2（键 + 规则 + 请求准入）**：新增三件事——请求 no-store 写侧 MUST（P0/C1）、不安全方法失效入口（P0/C5）、Vary absent/空值语义（P0/H1）。失效入口需复用 generation bump（D6）。
3. **T3（响应准入 + 响应头 + Vary + 新鲜度）**：新增 204 无 CL（P0）、Age 生成 MUST（P0/N1）、固定编码范围 + 未知 BYPASS（P1/C6）、Vary 候选索引（P0/H2）、Date/Expires/Age 回退（P1）。
4. **T6（HIT + singleflight）**：新增 HIT 写 Content-Length 到 Header（P1/C3，已核实为 E）+ Age 生成（P0/N1）。
5. **T7（条件再验证）**：新增 304 验证器匹配（P0/N2）+ Content-Length 不更新 + Set-Cookie/Vary 处理（P0/C2）；再验证必须用新构造请求（原 H7，E，保留）。
6. **文档先行**：`requirements.md` 应新增/修正编号——非安全方法失效（CACHE-006）、请求 no-store 写侧（CACHE-007）、Vary 匹配与候选查找（CACHE-008）、304 更新规则（FRESH-001 修订）、204 无 CL（HTTP 项）、Age 生成 MUST（OBS-001 修正）。`OBS-001` 的「可选 Age」必须改为「HIT 必须生成 Age」。

**结论**：本轮修正不推翻首版总体判断，但显著收窄了「RFC MUST」的边界（no-store 读侧、304 的 Set-Cookie/Vary、HIT CL 均从「A」降为「D/E/待办」），并把「High 运行时缺陷」纠正为「P0/P1 契约缺口」。据此，进入 T2/T3 前的最低动作是：先在需求与测试中冻结上述 6 项 P0 契约，再做实现，避免在未定义契约上直接写缓存逻辑。

---

## 六、第三轮最终校准（定点复核，2026-12-06）

> 本节为最后一次定点校准，**取代**第二节（四）优先级表中已列错误条目：Vary 候选索引的 A 标记、s-maxage 的 P1 归级、Date/Expires/Age 的合并归类、D42b 的 A/D 标记。以下为最终结论。

### A. 必须修订的内容

**A1 — Vary：候选索引不是 RFC MUST，选择语义分层**
- 原（第二节）：P0 表「Vary absent/空值 + 候选索引（§4.1）」整体标 A。
- 修订：§4.1 的 MUST 只有「Vary 提名头未匹配不得复用」（含 absent 只能匹配 absent、`Vary:*` 必失败）。「baseKey + 候选列表/索引」是项目自选数据结构，属 **D**。
- 分层：匹配 = A；多匹配默认选择（Date 最新）= A（规范性默认）；qvalue 偏好排序 = C；「存在省略 Vary 的响应时选最新带有效 Vary 者」= B；候选索引结构 = D。

**A2 — 304：§3.2 有四类更新例外，Content-Length 不是唯一例外**
- §3.2 更新例外四类：①§3.1 排除存储的头（Connection 及点名字段、Proxy-*）；②存储响应所依赖的头（如变换表示下的 Content-Encoding/Content-Type）；③接收方自动处理并移除的头（如 Content-Range）；④Content-Length（唯一被点名的头）。
- 验证器测试须覆盖 §4.3.4 三支：strong（不匹配则 MUST NOT 更新）、weak（取最近匹配）、无 validator（仅限单对象且双方无）+ 多候选 + 不匹配对象。
- Set-Cookie 与 D12：D12「Set-Cookie 响应不存储」是响应准入，RFC §7.3 / RFC 6265 §3 明确 Set-Cookie 不禁止缓存；304 携带 Set-Cookie 须在「转发但不并入存储」与「整体不缓存」间二选一（D，需裁决）。

**A3 — no-store：写侧还须禁止「用本次 304 更新已有对象」**
- §5.2.1.5「MUST NOT store any part of either this request or any response to it」中「any response」含 304。写侧 MUST 覆盖：①不新建对象；②不用本次 304 的头字段 freshen/更新已有对象。读侧非 MUST，属 D。

**A4 — Content-Length：只在适用语义下重建，不无条件添加**
- 普通 200/203 等有 Body 的 HIT → 重建 CL（E，已核实 `proxy/proxy.go:248-257` 只传 Header）；204 → MUST NOT 写 CL（A，RFC 9110 §8.6）；304 → 无 Body，MUST NOT 写 CL；HEAD → CL 为「若 GET 应有的表示长度」，无 Body，按 HTTP-005 复用 GET 元数据。

**A5 — 非安全失效：区分两套规则，补入口/关闭窗口/write-through**
- cloudflared `FindMatchingRule`（origin）与项目缓存规则（可缓存性）独立；引擎仅覆盖 `HTTPOriginProxy`，`StreamBasedOriginProxy`/`HTTPLocalProxy` 不经缓存。
- 失效按 target URI（baseKey）删除项目缓存规则曾存储的对象，与 unsafe 请求是否命中缓存规则无关。
- unsafe write-through：§4「MUST write through unsafe methods」，CACHE-001 已旁路非 GET/HEAD，天然满足。
- generation bump 使在途 MISS 提交因 `generation != expected` 放弃（D6 已设计，失效接线未实现）。
- 缓存关闭窗口：本地配置变更需重启（D32），关闭期间无失效簿记；重启后 STORE-004 恢复对象可能含关闭期间被 invalidate 的内容。属已知限制（E，不阻止 v1），应文档化。

**A6 — 优先级一致性：同级 MUST 不得散落 P0/P1；D42b 不是 RFC MUST**
- `s-maxage` 隐含 proxy-revalidate = A（§5.2.2.10）→ P0。
- `Expires` 非法→过去 = A（§5.3）→ P0；`Date` 缺失用接收时间 = 规范（§4.2.1）；`Age` 多值取首/非法忽略 = B（§5.1）→ P1。
- D42b 固定编码 + 未知 BYPASS = **D**（decisions.md D42 已明言「实现策略而非 RFC 结论」），不得标 A。
- 候选索引（Vary）= D，不标 A。
- 统一定义：P0 = v1 范围内 RFC MUST/MUST NOT；P1 = SHOULD + D + E + 非 MUST 正确性；P2 = 健壮性/未验证；P3 = MAY/可选。

**A7 — §3.1 响应头存储例外清单不完整**
- 完整规则：①MUST 存全量头（含未识别）；②Connection 及点名字段可先删再存（MAY）；③§7.6.1 需删除字段可先删再存（MAY）；④qualified no-cache/private 字段名参数可阻止特定头存储（no-cache 对所有缓存、private 对共享缓存）；⑤Proxy-Authenticate/Proxy-Authorization/Proxy-Authentication-Info MUST NOT 存（除非代理身份纳入 key）；⑥Trailer MAY 单独存或丢弃，MUST NOT 与 header 合并。
- 项目当前只计划 unqualified private/no-store 响应级准入 + hop-by-hop 过滤；qualified no-cache/private 字段级限制与 Proxy-* 排除未覆盖。

### B. 可保留的内容

总体结论（架构合理、数据路径未实现、无 Critical、D42a 成立、D42b 自洽、D43 漂移、PROBE 未实现）；C1「写侧 MUST + 读侧 D」框架；C2「Content-Length 禁更 = A」部分；C3「CL 须入 Header（E，已核实）」事实；C5 四点；H7、M4、M5、M7/M8/M9、L1/L6/L7/L8、参考项目/通用库结论、D42/D43/D44 决策审查结论。

### C. 最终 P0/P1/P2/P3 表（取代第二节表）

| 级别 | 项 | 标记 | 依据 |
| --- | --- | --- | --- |
| P0 | Vary 匹配（absent/空值、规范化、`Vary:*` 必失败） | A | §4.1 |
| P0 | 多匹配默认选择（Date 最新） | A | §4.1 |
| P0 | 非安全方法失效 + 跨源 MUST NOT | A | §4.4 |
| P0 | unsafe write-through | A | §4 |
| P0 | 请求 no-store 写侧（含 304 更新） | A | §5.2.1.5 |
| P0 | 响应 no-store/private 不存 | A | §5.2.2.5/§5.2.2.7 |
| P0 | 204 无 Content-Length | A | RFC 9110 §8.6 |
| P0 | 304 不更新 CL + 验证器匹配 | A | §3.2/§4.3.4 |
| P0 | s-maxage 隐含 proxy-revalidate | A | §5.2.2.10 |
| P0 | must-revalidate 过期不 stale | A | §5.2.2.2 |
| P0 | HIT 生成 Age | A | §4 |
| P0 | Expires 非法→过去 | A | §5.3 |
| P0 | 逐跳头删除 | A | RFC 9110 §7.6.1 |
| P0 | §3.1 全量头存储 + Proxy-* 排除 | A | §3.1 |
| P1 | Date 缺失用接收时间、Age 多值取首/非法忽略、单调时钟 | A/B | §4.2.1/§5.1 |
| P1 | HIT 写 CL 到 Header（按语义分情形） | E | 已核实源码 |
| P1 | D42b 固定编码 + 未知 BYPASS | D | D42 |
| P1 | Vary 候选索引（实现结构） | D | 项目自选 |
| P1 | §3.1 qualified no-cache/private 字段级限制（若实现） | B/D | §3.1 |
| P1 | 请求 no-store 读侧旁路（需裁决） | D | §5.2.1.5 |
| P1 | ConfigLayer 统一（缺陷） | — | 代码 |
| P1 | probe.enabled 拒绝/warning（缺陷） | — | 代码 |
| P1 | 真实 httptest + newHTTPTransport 验证（方法） | — | 测试 |
| P2 | GET 带 Body 旁路 | D | 项目 |
| P2 | Location/Content-Location 内部地址 | D | 项目 |
| P2 | 磁盘写失败/慢盘 + 故障注入 | — | 待办 |
| P2 | X-Forwarded-Proto 信任 | F | 未验证 |
| P2 | 一致性小项（L1/L6/L7/L8） | — | 代码 |
| P2 | 缓存关闭窗口旧对象（文档化限制） | E | 已知限制 |
| P3 | 请求 no-cache/max-age | C | §5.2.1 |
| P3 | 客户端条件请求/HEAD 更新 | C | §4.3.2/§4.3.5 |
| P3 | RFC 5861/9211 | D | 可选 |

### D. T1–T7 实施前置条件

- **T1**：ConfigLayer 统一；`probe.enabled` 拒绝/warning 裁决。
- **T2** 前置：P0 的请求 no-store 写侧、非安全失效入口、unsafe write-through、Vary 匹配语义 → 先写失败测试再实现。
- **T3** 前置：204 无 CL、Age 生成 MUST、Expires 非法→过去、逐跳头、§3.1 全量头/Proxy-* 排除 → 先写失败测试。
- **T6** 前置：HIT 写 CL（按语义分情形）+ Age 生成。
- **T7** 前置：304 不更新 CL + 验证器匹配（strong/weak/无）+ Set-Cookie/Vary 处理。
- **T3/T8**：s-maxage、must-revalidate 属 P0 MUST，随新鲜度/grace 一并落地，不得后置。

### E. 尚未证实但不阻止 v1 的事项

- X-Forwarded-Proto 信任边界（F，需 Edge 行为实验）。
- 缓存关闭窗口 + 重启恢复的对象一致性（E，文档化限制）。
- 性能/内存/磁盘开销（无基准数据）。
- D42b 第二层契约（MISS 存储表示 / HIT 回放）尚未实验，但契约文字已定。
- qualified no-cache/private 字段级限制的实际影响（多数源站用 unqualified 形式，v1 可不实现，文档化）。

---

## 七、最终勘误（定点校准，冻结）

> 本节为最终勘误，**取代**第六节 C 表中仍不准确的条目（Content-Length 的 304 表述、qualified private 归类、Date 合并归类、Vary absent/空值表述、缓存关闭窗口、优先级一致性）。以下 A–E 为冻结结论。

### A. 本轮修正清单

**A1 — Content-Length：修正「304 MUST NOT 写 CL」的错误表述**
- 错误（第六节 A4）：写「304 → 无 Body，MUST NOT 写 CL」。
- 修正为两件不同的事：
  1. **更新规则（RFC 9111 §3.2）**：304 不得用其 CL **更新存储对象**的 CL（A）。对象 Body 长度不变，禁止覆盖。
  2. **发送规则（RFC 9110 §8.6）**：
     - 304：MAY 发送 CL，但其值必须等于同请求 200 响应应有的表示长度（否则 MUST NOT）；
     - HEAD：MAY 发送 CL，但其值必须等于同请求 GET 应有的表示长度（否则 MUST NOT）；
     - 1xx/204：MUST NOT 发送 CL。
- 保留：cloudflared HIT 重建 200/203 时须把**适用**的 CL 写入 `Header`（E，已核实 `proxy/proxy.go:248-257` 只读 Header）。204/1xx 不写 CL。

**A2 — qualified no-cache/private：按 §3.1/§5.2.2.4/§5.2.2.7 重分类**
- 错误（第六节 C 表）：把「qualified no-cache/private 字段级限制」标为 B/D。
- 修正：
  - **qualified `private`（字段列表）**：§5.2.2.7「shared cache MUST NOT store the listed header fields」= **A（MUST NOT）**，不得降为 SHOULD/MAY。
  - **qualified `no-cache`（字段列表）**：§5.2.2.4「cache MAY use the response … if the listed fields are excluded or revalidated」= **C（MAY，许可性）**，不是 MUST。
- 合规路径（不引入复杂索引/元数据）：
  - qualified `private`：v1 保守地把**任何** `private`（含带字段参数的 qualified 形式）当「不存储整响应」处理（D，更严格），从而满足「MUST NOT 存所列字段」；无需字段级剥离。
  - qualified `no-cache`：v1 保守地当 unqualified `no-cache` 处理（每次验证），合法且简单。
- 登记：**仅当 v1 选择「存储 qualified-private 响应却不剥离所列字段」时**才构成 RFC 兼容性缺口；保守「不存整响应」路径不存在缺口。不得把该 MUST 称为普通可选增强。

**A3 — Date：区分缺失/非法/Expires 非法**
- 错误（第六节 C 表）：把「Date 缺失/非法、Age、单调时钟」合并为 A/B。
- 修正并分别定义测试：
  - **Date 缺失** = A（RFC 9110 §6.6.1 MUST：无时钟的接收方「MUST record the time it received the message and append a corresponding Date header field … if it is cached or forwarded downstream」）。测试：origin 无 Date → 用接收时间算 age，缓存/转发时追加 Date。
  - **Date 非法** = C（RFC 9110 §6.6.1 MAY replace with receipt time）+ B（RFC 9111 §4.2 SHOULD 视为无效、鼓励视作 stale）。测试：非法 Date → 项目选定「替换为接收时间」或「丢弃并视作 stale」。
  - **Expires 非法** = A（RFC 9111 §5.3 MUST：invalid date formats，尤其「0」，视为过去/已过期）。测试：`Expires: 0` 或垃圾值 → 视为已过期。

**A4 — Vary：absent/empty 指提名请求头字段，非 Vary 响应头本身**
- 澄清：RFC 9111 §4.1「a header field is absent from a request … can only match … also absent」中的 header field 是 **Vary 提名的请求头字段**（如 `Accept-Encoding`），不是 Vary 响应头。
- 区分两件独立的事：
  - 提名请求头 absent vs present-empty（如 `Accept-Encoding` 缺失 vs `Accept-Encoding: ""`）→ 匹配语义不同（A）。
  - Vary 响应头本身缺失（无 Vary，不参与变体匹配）vs `Vary:` 空值 → 另一回事，单独测试。
- 候选索引继续标 **D**；qvalue 排序继续标 **MAY（C）**，不得写成 MUST。

**A5 — 非安全失效必须覆盖同一 target URI 的所有 Vary 变体**
- 补充：RFC 9111 §4.4「Invalidate」= 移除**所有** target URI 匹配的存储响应；同一 baseKey 下的所有 Vary 变体共享同一 target URI，必须一并失效。
- 新增测试：同一 baseKey 多 Vary 变体（如 gzip/identity 两种 AE），POST 2xx 后所有变体均不命中。
- 不改变已定设计：unsafe write-through（§4，CACHE-001 已旁路）与 generation bump（D6）不变。

**A6 — 缓存关闭窗口：给出最小可验证处理方案，而非仅「文档化限制」**
- 背景：本地配置变更需重启（D32），关闭期间无失效簿记；重启后 STORE-004 恢复对象可能含关闭期间被 invalidate 的内容。
- 三个候选方案（**不改 STORE-004 决策**，需维护者选择）：
  - **方案 a**：重新启用（启动）时清理全部旧对象（最简单、数据全丢、重启即回源）。
  - **方案 b**：关闭期间仍运行最小失效簿记（与 LIFE-001「关闭时零 lookup/写入」冲突，需放宽或定义「仅追踪」模式，最复杂）。
  - **方案 c**：对无法证明有效的旧对象（重启恢复的、无 validator 或仍在 TTL 内的对象）强制重新验证——即把 STORE-004 的「过期对象恢复为 stale」外推到「恢复对象一律先验证/视为 stale」（改动小、保留缓存收益、牺牲部分命中）。
- 建议默认方案 c；标记为维护者裁决（见 D）。

**A7 — 优先级一致性：统一 P0/P1 定义，MUST 不因难度降级，不机械全塞 P0**
- 统一定义：**P0 = v1 声明支持范围内必须实现的 RFC MUST/MUST NOT**；**P1 = RFC SHOULD + 项目策略(D) + cloudflared 约束(E) + 非 MUST 正确性**；**P2 = 健壮性/未验证/加固**；**P3 = MAY/可选**。
- RFC MUST 不得因实现困难降级；只有**明确不属于 v1 声明支持范围**的行为，才作为「已知兼容性缺口」单独登记（本项目的保守旁路/不存策略已满足多数 MUST，故缺口集近空；唯一候选是「存储 qualified-private 响应却不剥离字段」，保守「不存」可消除）。
- 不把所有 RFC 条款机械塞进 P0：SHOULD/MAY（Age 解析、请求 no-cache/max-age、qvalue 排序、304/HEAD MAY 发送 CL）归 P1/P3。

### B. 最终 P0/P1/P2/P3 表（冻结，取代第六节 C 表）

| 级别 | 项 | 标记 | 依据 |
| --- | --- | --- | --- |
| P0 | Vary 匹配（提名请求头 absent/empty、规范化、`Vary:*` 必失败） | A | §4.1 |
| P0 | 多匹配默认选择（Date 最新） | A | §4.1 |
| P0 | 非安全失效（target URI 全部 Vary 变体）+ 跨源 MUST NOT | A | §4.4 |
| P0 | unsafe write-through | A | §4 |
| P0 | 请求 no-store 写侧（不新建 + 不用 304 更新） | A | §5.2.1.5 |
| P0 | 响应 no-store/unqualified private 不存；qualified private 保守不存 | A | §5.2.2.5/§5.2.2.7 |
| P0 | 1xx/204 不发送 CL | A | RFC 9110 §8.6 |
| P0 | 304 不更新存储对象 CL + 验证器匹配 | A | §3.2/§4.3.4 |
| P0 | s-maxage 隐含 proxy-revalidate | A | §5.2.2.10 |
| P0 | must-revalidate 过期不 stale | A | §5.2.2.2 |
| P0 | HIT 生成 Age | A | §4 |
| P0 | Expires 非法→过去 | A | §5.3 |
| P0 | Date 缺失→记录接收时间 | A | RFC 9110 §6.6.1 |
| P0 | 逐跳头删除 | A | RFC 9110 §7.6.1 |
| P0 | §3.1 全量头存储 + Proxy-* MUST NOT 存 | A | §3.1 |
| P1 | HIT 写适用 CL 到 Header（按语义分情形） | E | 已核实源码 |
| P1 | D42b 固定编码 + 未知 BYPASS | D | D42 |
| P1 | Vary 候选索引（实现结构） | D | 项目自选 |
| P1 | Date 非法→MAY 替换/视作 stale | C/B | §6.6.1/§4.2 |
| P1 | Age 多值取首/非法忽略 + 单调时钟 | B | §5.1 |
| P1 | 请求 no-store 读侧旁路（需裁决） | D | §5.2.1.5 |
| P1 | qualified no-cache 字段排除（可作 unqualified 处理） | C | §5.2.2.4 |
| P1 | 缓存关闭窗口处理（方案 a/b/c，需裁决） | E | D32/STORE-004 |
| P1 | ConfigLayer 统一（缺陷） | — | 代码 |
| P1 | probe.enabled 拒绝/warning（缺陷） | — | 代码 |
| P1 | 真实 httptest + newHTTPTransport 验证（方法） | — | 测试 |
| P2 | GET 带 Body 旁路 | D | 项目 |
| P2 | Location/Content-Location 内部地址 | D | 项目 |
| P2 | 磁盘写失败/慢盘 + 故障注入 | — | 待办 |
| P2 | X-Forwarded-Proto 信任 | F | 未验证 |
| P2 | 一致性小项（L1/L6/L7/L8） | — | 代码 |
| P3 | 请求 no-cache/max-age | C | §5.2.1 |
| P3 | 客户端条件请求/HEAD 更新 | C | §4.3.2/§4.3.5 |
| P3 | 304/HEAD MAY 发送 CL（若实现） | C | §8.6 |
| P3 | RFC 5861/9211 | D | 可选 |

### C. T1–T7 前置条件变更

- **T1**：ConfigLayer 统一；`probe.enabled` 拒绝/warning 裁决；**缓存关闭窗口处理方案（A6 方案 a/b/c）裁决**。
- **T2** 前置：请求 no-store 写侧（含 304 更新）、非安全失效（含多 Vary 变体）、unsafe write-through、Vary 提名请求头匹配 → 先写失败测试。
- **T3** 前置：1xx/204 无 CL、HIT 生成 Age、Expires 非法→过去、Date 缺失用接收时间、逐跳头、§3.1 全量头/Proxy-* 排除、qualified private 保守不存 → 先写失败测试。
- **T6** 前置：HIT 写适用 CL（200/203 有 Body）+ Age 生成。
- **T7** 前置：304 不更新存储 CL + 验证器匹配（strong/weak/无）+ Set-Cookie/Vary 处理；304/HEAD 发送 CL 属 P3，不阻塞。
- **T3/T8**：s-maxage、must-revalidate 属 P0 MUST，随新鲜度/grace 一并落地。

### D. 仍需维护者裁决的事项

1. 请求 no-store 读侧：旁路（保守）还是允许命中（RFC 允许）——A3/C1。
2. 304 携带 Set-Cookie：转发客户端但不并入存储 vs 整体不缓存——A2（第二轮）。
3. 缓存关闭窗口处理：方案 a（清理）/ b（关闭期追踪）/ c（恢复即验证）——A6，建议 c。
4. qualified `private` 合规路径：确认采用「保守不存整响应」（消除字段剥离需求）。
5. `probe.enabled=true`：启动失败 vs warning。
6. 请求 no-cache/max-age、客户端条件请求：是否纳入 v1（当前归 P3）。

### E. 最终冻结结论

- 缓存数据路径仍未实现，HTTP 语义项均为「设计缺口/待办」，非已发生运行时故障；无 Critical。
- 进入 T2/T3 前必须冻结的 P0 契约：Vary 匹配、非安全失效（多变体）、请求 no-store 写侧、响应 no-store/private、1xx/204 无 CL、304 不更新 CL + 验证器匹配、s-maxage、must-revalidate、HIT 生成 Age、Expires/Date 缺失处理、逐跳头、§3.1 存储。
- 不在本轮扩大范围、不新增参考项目、不改 STORE-004/LIFE-001 决策、不把可选机制转成 v1 必需。
- 审计至此冻结；不再发起新一轮全面审计。
