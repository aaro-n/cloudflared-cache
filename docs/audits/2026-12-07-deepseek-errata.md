# DeepSeek 审计勘误与维护者决策清单

- 文件性质：对 `dsf.md`（cloudflared-cache 全面独立审计报告）的**独立勘误与裁决清单**
- 生成日期：2026-12-07
- 原则：`dsf.md` 保留原始结论与证据框架；本文件记录修订点、RFC/项目策略区分与维护者决策清单，并已在 `dsf.md` 中落成对应修订。
- 使用方式：`dsf.md` 已按本文件完成修订；本文件保留修订记录、RFC/项目策略区分与维护者决策清单。若仍有冲突，以本文件为准。

---

## 一、勘误摘要

本次（第二轮独立复核）后，需要修订的条目共 14 项：E-01～E-06 为实质修正，E-07～E-13 为分级/表述/方法调整，E-14 为 `Cache-Control` 已知指令覆盖补充。第二轮复核另对 E-01、MD-02、MD-07、MD-12、MD-14、MD-15、MD-17、阶段 B/C 做了收紧，已在对应条目内标注“复核二”。第三轮最小勘误又收紧：E-01/MD-05（请求指令 advisory 限定）、E-14（`no-transform` 方向与 Transport 集成边界、`immutable` 归 RFC 8246）、MD-12 与 M-25（统一 YAML Anchor/Alias/merge key 策略），标注“复核三”。

| 编号 | 主题 | 原报告问题 | 修订结论 | 性质 |
| --- | --- | --- | --- | --- |
| E-01 | 请求 `Cache-Control: no-store` | 把“读写全部旁路”整体标成 RFC MUST | **RFC 强制的是“不存储请求及其响应”**；读旁路是项目策略 | RFC 与项目策略混淆 |
| E-02 | 不安全方法失效 | P0-7 只写“目标 URI 失效” | 目标 URI 失效是 MUST；同源 `Location`/`Content-Location` 是 MAY；跨源禁止；需定义“非错误”=2xx/3xx | 建议不完整 |
| E-03 | `Vary` 的 AE-only 简化 | 边界不够严谨 | 必须明确“无 Vary / 仅 AE / 含其他 Vary / `Vary: *` / AE+其他”五种情形，且存储与查找使用同一支持范围 | 简化方案需补边界 |
| E-04 | 304 合并 | 写成“排除 CL/CE/Set-Cookie”的黑名单 | 应按 RFC 9111 §3.2 的“添加/替换 + 例外”处理；还需 §4.3.4 的 validator 选择；v1 先限定 ETag/Last-Modified | 建议不严谨 |
| E-05 | 304 的 `Set-Cookie` | 把“不存储”与“不转发”混在一起 | **不持久化是项目策略**；是否向本次客户端转发必须单独定义；不能默认丢弃 | RFC 与项目策略混淆 |
| E-06 | HIT `Content-Length` | 容易被读成“所有 HTTP 响应都必须有 CL” | 这是 **cloudflared `WriteRespHeaders` 接入契约**，不是 HTTP 通用要求；204 仍 MUST NOT 有 CL | 接入契约表述 |
| E-07 | H-16 测试缺失 | 要求在 T2/T3 前完成全部缓存测试 | 应先建立**测试矩阵**，再按功能逐项“先写失败测试”；不要求实现前完成全部测试 | 分级/排期调整 |
| E-08 | H-12 验证基线 | 建议在原工作区直接组装 | 应在**临时 worktree/副本**中检出目标 commit 并跑完整门禁，保留证据，不污染审计对象 | 方法调整 |
| E-09 | H-13 Edge AE | 容易读成协议缺陷 | 这是**产品可行性实验**，不是 D42b 协议方向的错误；先测量真实流量，再决定 AE 策略 | 性质调整 |
| E-10 | M-05 内部 `Location` | 容易把代理原有行为归咎于缓存 | 源站返回内部 `Location` 时，未修改的 cloudflared 也可能透传；缓存改变的是留存/复用时间，不是泄漏起因。应作为代理安全边界单独判断 | 归因修正 |
| E-11 | M-17 淘汰策略 | 倾向先设计复杂 LRU/分片/后台淘汰 | 先定义**容量账本与安全上限**；复杂 LRU/分片/后台淘汰等有性能数据后再引入 | 复杂度调整 |
| E-12 | “标准库足够” | 容易被读成“所有功能都应自研” | “足够”不等于“必须自研”；Cache-Control 解析、文件原子提交、并发等待应分别评估测试/故障模型/候选库 | 表述修正 |
| E-13 | 未知 `Cache-Control` 指令 | 把“未知指令”和“非法/冲突”混成“保守旁路” | RFC 要求忽略未知指令；非法/冲突旁路是项目策略 | 建议不严谨 |
| E-14 | `Cache-Control` 已知指令覆盖（复核二） | MD-17 只列指令名，未覆盖 `no-cache="..."`/`private="..."`/`must-understand`/`no-transform`，且未区分请求/响应方向 | 补全已知指令矩阵与 qualified 形式的保守处理；请求指令 advisory、响应指令 MUST；见 E-14 | 覆盖不完整 |

另外两项已在 `dsf.md` 中直接修正，本文件确认：

- **M-12（数字尺寸）**：不是确认缺陷。yaml.v3 会把 `!!int 1024` 强制转换为字符串 `"1024"`，当前 `FlexByteSize` 路径可接受数字尺寸；需要补测试和文档说明，不需要改实现。
- **D42a 表 12 例 vs 9 行**：属于证据呈现问题，不影响 D42a 结论；建议补全 HEAD 和多行 AE 行。

---

## 二、逐项勘误

### E-01 请求 `Cache-Control: no-store`：RFC 强制“不存储”，不是“禁止读取”

**原报告表述（`dsf.md`）：**

- 第四节矩阵第 2 行：“请求 `no-store` 读写旁路，属于 RFC MUST”。
- H-05：“未处理请求 `Cache-Control: no-store`（MUST NOT）”；建议“请求含 `no-store` 时读写都旁路”。

**规范适用范围（必须明确）：**

RFC 9111 §5.2.1 将请求缓存指令整体定义为 advisory：缓存 MAY 实现这些指令，但 RFC 不要求缓存必须实现全部请求指令。因此 §5.2.1.5 中 `no-store` 的 MUST NOT store 是该指令在被实现、遵守时的具体语义，不能脱离 §5.2.1 的整体限定，表述成所有缓存都必须实现请求 `no-store` 的无条件要求。

本项目主动选择实现请求 `no-store`，并严格遵守其 MUST NOT store 语义。这是项目选择实现该请求指令，不是 RFC 要求所有缓存都必须支持该指令。

- RFC：请求指令整体为 advisory。
- RFC：若遵守请求 `no-store`，不得存储请求及其响应。
- 项目决策：本项目实现请求 `no-store`。
- 项目决策：本项目是否对请求执行读旁路，单独决定。

**RFC 原文（RFC 9111 §5.2.1.5）：**

> The no-store request directive indicates that a cache MUST NOT store any part of either this request or any response to it.
>
> "MUST NOT store" in this context means that the cache MUST NOT intentionally store the information in non-volatile storage and MUST make a best-effort attempt to remove the information from volatile storage as promptly as possible after forwarding it.
>
> Note that if a request containing this directive is satisfied from a cache, the no-store request directive does not apply to the already stored response.

**修正后的结论：**

| 行为 | 规范依据 | 规范性质 | 说明 |
| --- | --- | --- | --- |
| 不存储该请求及其响应；转发后尽快从易失存储清除 | RFC 9111 §5.2.1.5 | **指令语义为 MUST NOT store；请求指令整体为 advisory** | 项目选择实现该指令；写路径必须检查 |
| 不把该请求的响应用作可存储对象、供其他请求复用 | §5.2.1.5 + §4.2（stored/storable 复用规则） | **MUST（由“不存储”导出）** | 不写入共享对象即满足；不是与“不存储”并列的第二条独立 MUST |
| 完全禁止用已有缓存响应满足当前请求（读旁路） | 无（§5.2.1.5 明确保留例外） | **项目策略** | RFC 明确说“请求由缓存满足时 no-store 不适用于已存储响应”；项目可选更严格读旁路，但不能标成 RFC 强制 |

**请求侧 vs 响应侧（复核二）：** §5.2.1.5（请求 no-store）只要求“不存储请求及其响应”，并明确保留“已有缓存响应可满足当前请求”的例外；“不得用该响应满足其他请求”是 §5.2.2.5（**响应** no-store）的明确要求。两者不能混为一谈：上表第二行的 MUST 是“不存储”的推论，不是把 §5.2.2.5 直接搬到请求侧。

**项目决策：**

- v1 选择实现请求 `no-store`，严格遵守其不存储语义。
- 请求带 `no-store` 时，MISS 响应不得写入持久存储。
- 该请求不得参与会导致响应被其他请求共享的 singleflight 填充。
- 不得将该响应写入任何共享缓存对象。
- v1 继续采用读写全部旁路，但读旁路明确标注为**项目策略**，不是 RFC 强制要求。
- 已有缓存响应在 RFC §5.2.1.5 所述条件下可以满足请求；项目选择读旁路属于主动收紧行为。

**测试：**

- `TestRequestNoStoreDoesNotStore`：项目选择实现该指令后的不存储行为。
- `TestRequestNoStoreReadBypassPolicy`：项目读旁路策略。

**对 P0 的影响：** H-05 保留为“数据路径前必须实现不存储”，但“读旁路”降为项目策略决策（MD-05）。

---

### E-02 不安全方法失效：目标 URI 是 MUST，同源 `Location`/`Content-Location` 是 MAY

**原报告表述：**

- H-04 建议“可选使同源 `Location`/`Content-Location` 失效（MAY，注意跨源 DoS）”。
- P0-7 只写“POST/PUT/DELETE 成功后删除目标 URI”。

**RFC 原文（RFC 9111 §4.4）：**

> A cache MUST invalidate the target URI when it receives a non-error status code in response to an unsafe request method (including methods whose safety is unknown).
>
> A cache MAY invalidate other URIs when it receives a non-error status code in response to an unsafe request method (including methods whose safety is unknown). In particular, the URI(s) in the Location and Content-Location response header fields (if present) are candidates for invalidation; ... However, a cache MUST NOT trigger an invalidation under these conditions if the origin of the URI to be invalidated differs from that of the target URI.
>
> "Invalidate" means that the cache will either remove all stored responses whose target URI matches the given URI or mark them as "invalid" and in need of a mandatory validation before they can be sent in response to a subsequent request.
>
> A "non-error response" is one with a 2xx (Successful) or 3xx (Redirection) status code.

**修正后的结论：**

1. **目标 URI**：MUST 失效；不是可选。
2. **非错误响应**：明确为 2xx/3xx。
3. **同源 `Location`/`Content-Location`**：MAY；v1 可以选择实现，也可以明确不实现，但不能把“只失效目标 URI”描述成完整符合 §4.4。
4. **跨源 URI**：MUST NOT 因该响应触发失效（防止 DoS）。
5. **失效语义**：删除匹配对象，或标记为 invalid 并要求后续请求必须验证；不能只“记一个日志”。
6. **目标 URI 规范化**：必须与缓存键的 URI 身份一致；至少包含 scheme/host/port/path/query 的规范化规则；不能只按 path 删除。
7. **竞争**：必须与在途 MISS、再验证、refresh、PURGE 的 generation/lease 协调，避免旧任务复活对象。

**建议：**

- P0-7 改为：“实现目标 URI 失效（MUST）；同源 `Location`/`Content-Location` 作为可选项（MAY），若不实现必须在文档中明确”；不要写“只做目标 URI 即完整符合 §4.4”。
- 测试：`TestUnsafeMethodInvalidatesTarget`（2xx/3xx）、`TestUnsafeMethodErrorDoesNotInvalidate`（4xx/5xx）、`TestCrossOriginLocationNotInvalidated`、`TestSameOriginLocationInvalidated`（若实现）、`TestInvalidationRaceWithInFlightRefresh`。

---

### E-03 `Vary` 的 AE-only 简化：必须定义五种情形和同一支持范围

**原报告表述：**

> v1 只支持隐式 `Accept-Encoding` 变体，遇到除 `Accept-Encoding` 之外的 `Vary` 一律旁路。

**修正后的边界：**

| 响应 `Vary` | 存储 | 查找/命中 | 说明 |
| --- | --- | --- | --- |
| 无 `Vary` | 可存储（仍受 D13 隐式 AE 变体约束） | 按隐式 AE 变体查找 | 不能把“无 Vary”解释成“无变体”，除非同时修改 D13 |
| `Vary: Accept-Encoding` | 可存储 | 按 D42b 的 AE 契约查找 | 隐式 AE 与显式 AE 必须去重，使用同一规范化函数 |
| `Vary` 含其他字段（单独或与 AE 同时） | **不存储** | **不命中** | 整体旁路；不能只忽略不支持的字段 |
| `Vary: *` | 不存储 | 不命中 | RFC 9111 §4.1 |
| `Vary` 字段名大小写/多行/重复 | 按字段语义解析 | 同左 | 头名大小写不敏感；多行按字段列表规则合并 |

**关键要求：**

- **存储与查找必须使用同一套“支持的 Vary 集合”**。不能在写入时拒绝其他 Vary，却在 HIT 查找时允许旧元数据命中。
- 若采用 AE-only，启动恢复时必须跳过/隔离“包含不支持 Vary”的旧对象；不能因为旧 schema 对象存在就回放。
- 若未来从 AE-only 扩展到完整 Vary，必须有 schema 版本或迁移策略。
- 隐式 AE 与 `Vary: Accept-Encoding` 不能重复计入 variantHash。

**对报告的影响：**

- 若维护者选择 AE-only，H-02/H-03 的“完整 Vary 候选索引”可以关闭，但 H-03 仍保留“AE 缺失/空值/非法语法旁路”和“其他 Vary 整体旁路”的验收。
- 若维护者选择完整 Vary，则 H-02/H-03 原样保留，且必须补候选索引和逐头规范化。

### E-04 304 合并：按 RFC 9111 §3.2 的“添加/替换 + 例外”，不是简单黑名单

**原报告表述：**

> 304 合并白名单/黑名单；建议排除 `Content-Length`、`Content-Encoding`、`Set-Cookie`。

**RFC 原文（RFC 9111 §3.2）：**

> When doing so, the cache MUST add each header field in the provided response to the stored response, replacing field values that are already present, with the following exceptions:
>
> * Header fields excepted from storage in Section 3.1,
> * Header fields that the cache's stored response depends upon, as described below,
> * Header fields that are automatically processed and removed by the recipient, as described below, and
> * The Content-Length header field.

进一步：

> In some cases, caches ... store the results of processing the received response, rather than the response itself ... updating header fields that affect that processing can result in inconsistent behavior and security issues. ... For example, a browser might decode the content coding ... Updating that stored metadata with a different Content-Encoding header field would be problematic.

**修正后的结论：**

1. **默认动作是“添加/替换”**，不是“只允许白名单里的几个头”。白名单思路会漏掉合法的新头字段，也容易与 RFC 的“存储所有头字段”原则冲突。
2. **例外**：
   - §3.1 中不存储的字段（hop-by-hop、Connection 点名字段、qualified no-cache/private 指定字段、Proxy-Authenticate/Proxy-Authentication-Info/Proxy-Authorization 等）。v1 不实现 qualified 字段级例外，整条处理（见 E-14）。
   - 存储响应依赖的字段（例如本项目存储 wire 表示时，`Content-Encoding` 是表示的一部分，不能随意更新）。
   - 接收方自动处理并移除的字段。
   - `Content-Length`（RFC 明确例外）。
3. **`Set-Cookie` 不是 §3.2 的通用例外**。它是项目策略（共享缓存不持久化）；不能把它写成 RFC 强制排除。见 E-05。
4. **必须先按 §4.3.4 选择要更新的存储响应**：
   - 304 含强 validator → 只更新具有相同强 validator 的存储响应；
   - 否则含弱 validator → 更新匹配的最近响应；
   - 无 validator → 只有在候选集只有一个且该响应也无 validator 时才更新；
   - 无匹配 → **MUST NOT** 用该 304 更新任何存储响应。
5. **客户端响应**：
   - 若 304 的 ETag 不在客户端 `If-None-Match` 列表中，缓存 **MUST** 生成 200，复用存储 Body（RFC 9111 §4.3.2）；
   - 若客户端条件匹配，可以返回 304；
   - 不能把源站 304 无条件转发给客户端。
6. **三份输出必须分开定义**：
   - (a) 更新后的缓存对象元数据；
   - (b) 本次客户端应收到的响应头；
   - (c) 本次客户端最终状态码与 Body。
7. **v1 建议**：先只支持 ETag / Last-Modified 两种验证路径；为 304 写独立纯函数和表驱动测试；不要先写一个泛化 `mergeHeaders` 再期待它自然符合 RFC。

**测试：**

- `Test304StrongValidatorMatch`、`Test304WeakValidatorMatch`、`Test304NoMatchingValidatorDoesNotUpdate`；
- `Test304ClientNoConditionalReturns200`、`Test304ClientConditionalReturns304`；
- `Test304DoesNotMergeContentLength`、`Test304DoesNotChangeWireContentEncoding`；
- `Test304VaryChangeReindex`（若支持完整 Vary）；
- `Test304SetCookieStorageAndForwardingPolicy`（见 E-05）。

---

### E-05 304 的 `Set-Cookie`：不持久化是项目策略；是否转发必须单独决定

**原报告表述：**

> 304 合并排除 `Set-Cookie`；`Test304SetCookieIgnored`。

**修正后的结论：**

- RFC 9111 §3.2 的例外是 `Content-Length`、§3.1 不存储字段、存储响应依赖字段、自动处理字段；**`Set-Cookie` 不在这个通用例外列表里**。
- 项目 D12 选择“共享缓存不存储 `Set-Cookie`”，这是**项目策略**，比 RFC 更严格，合理。
- 但“不写入持久缓存元数据”和“本次客户端是否收到 `Set-Cookie`”是两件事：
  1. **存储**：不持久化。
  2. **本次客户端响应**：必须显式选择一种策略：
     - 转发：如果 304 是 origin 对本次请求的验证响应，origin 可能希望设置 Cookie；
     - 不转发：共享缓存统一丢弃，但必须文档化并测试；
     - 遇到 304 带 `Set-Cookie` 时整体按不可合并/回源处理。
- 不能因为“不存储”就默认“从客户端响应中丢弃”，也不能因为“转发”就把它写进共享元数据。

**建议：**

- 由维护者裁决（MD-19）。默认建议：**不持久化；本次客户端响应按 origin 的 304 头处理，但不得写入共享对象**；如果实现选择丢弃，必须在 `security.md`/`config-reference.md` 明确写出，并提供测试。
- 测试：`Test304SetCookieNotPersisted`、`Test304SetCookieClientPolicy`（按裁决断言转发/丢弃）。

---

### E-06 HIT `Content-Length`：是 cloudflared 接入契约，不是 HTTP 通用要求

**原报告表述：**

> HIT 必须把 `Content-Length` 写入 `resp.Header`；204 除外。

**修正后的结论：**

- HTTP/2 允许在知道长度时省略 `Content-Length`；这不是所有 HTTP 响应的通用 MUST。
- 但对本项目，`proxy.proxyHTTPRequest` 只把 `resp.Header` 交给 `WriteRespHeaders`；`http2RespWriter.WriteRespHeaders` 只在 Header 中有 `content-length` 时把它作为 HTTP/2 响应头发送；`shouldFlush` 在缺少 `Content-Length` 时把响应当作流式。
- 因此：**为了让 cloudflared 的 HIT 响应保持非流式、正确的 CL 语义，非 204 HIT 应在 `resp.Header` 中设置 `Content-Length`，并同步 `resp.ContentLength`。**
- 204 仍然 MUST NOT 发送 `Content-Length`（RFC 9110 §8.6），Body 用 `http.NoBody`。
- 不应把这条写成“所有 HTTP 响应都必须有 CL”。

**测试：** `TestHITContentLengthHeader`、`TestHITNoContentLengthFor204`、`TestHITBodyClose`。

---

### E-07 H-16 测试缺失：先建测试矩阵，再按阶段逐项补

**原报告表述：**

> H-16 核心 HTTP 语义没有可证伪测试；建议按 7.2/9.2 建立测试矩阵，先写失败测试，再实现。

**修正后的结论：**

- 不应要求在写任何数据路径代码之前完成全部缓存功能测试；这会把“测试缺失”变成范围无限扩大的前置任务。
- 合理顺序是：
  1. 在阶段 A/B 建立**测试矩阵**（场景、输入、观察点、需求编号、是否已有）；
  2. 每个功能在实现前补对应的失败测试（TDD）；
  3. 每个里程碑按适用需求核对，不把未实现功能的测试标为“通过”；
  4. 在阶段 D 做故障注入、race、E2E。
- “已有测试”与“目标测试”必须分开标记，不能让配置骨架覆盖率冒充缓存覆盖率。

**对分级的影响：** H-16 的“High”应理解为**质量风险/阶段门禁**，不是“所有测试先于所有代码”的硬前置。

---

### E-08 H-12 验证基线：用临时 worktree/副本，不要污染审计对象

**原报告表述：**

> 在干净的 HEAD 上执行 `./scripts/verify.sh`；如果网络不可用，明确记录未验证。

**修正后的方法：**

1. 在仓库外创建临时 worktree 或副本，检出目标 commit；
2. 在副本中执行 `assemble.sh`、`go build ./...`、相关 `go test`、`-race`、`vet`、文件门禁、补丁边界；
3. 保存：commit、Go 版本、命令、退出码、关键输出、失败日志；
4. 不写入被审计工作区；
5. 将结果绑定到明确 commit 写入 `verification.md`。

这既遵守只读审计纪律，又能获得可复现证据。

---

### E-09 H-13 Edge 入站 AE：产品可行性实验，不是协议缺陷

**原报告表述：**

> H-13 是 High；Edge 入站 AE 未测，D42b 可能白做。

**修正后的结论：**

- D42b 的“缺失/空 AE 旁路、保留 q 值/wildcard”在协议方向上是正确的；Edge 入站 AE 分布只决定**收益大小**和**是否值得承担变体复杂度**，不推翻 D42b 本身。
- 应在冻结 AE 策略前完成实测；如果 Edge 入站 AE 大部分缺失，维护者可以选择：
  - 保持保守旁路（缓存收益低）；
  - 重新评估“缺失/空 AE”是否规范化为 identity 表示（新决策）；
  - 调整部署方式/入口，使 AE 能到达 cloudflared。
- 这是产品/部署决策（MD-14），不是协议实现缺陷。

---

### E-10 M-05 内部 `Location`：先分清代理原有行为与缓存留存

**原报告表述：**

> 缓存原样存储/回放内部 `Location`/`Content-Location` 会泄漏内部地址；建议旁路或重写。

**修正后的结论：**

- 如果源站本来就返回内部 `Location`，未修改的 cloudflared 透传路径也可能把它发给客户端；缓存不是泄漏的起因。
- 缓存改变的是**留存时间**和**复用范围**：一个原本只对单次响应可见的内部地址，可能被更多请求命中。
- 因此应作为**代理/源站安全边界**问题单独判断，至少做三件事：
  1. 记录源站返回内部 `Location` 的真实行为；
  2. 决定缓存是否对“指向非公网 Host 的 Location”旁路；
  3. 不要把“重写所有内部地址”当成缓存层默认职责。

**建议：** 默认旁路（比重写简单、安全），但把它标为项目策略/安全边界，不是 RFC MUST。

---

### E-11 M-17 淘汰策略：先容量账本，后复杂 LRU

**原报告表述：**

> 淘汰/max_size/访问时间/锁竞争未定义；建议定义并测试。

**修正后的结论：**

- 在实现前先定义**容量账本与安全上限**：
  - `max_size`、`max_object_size`；
  - 写入前/后如何记账；
  - 超限时先拒绝写入还是先淘汰；
  - 低磁盘水位阈值；
  - 并发写/读时的租约。
- **不需要**在 v1 先设计 64 分片索引、后台淘汰器、复杂访问时间持久化；这些应由性能数据和实际对象规模驱动。
- 简单 LRU/近似 LRU 足够时，不要引入更复杂的结构。

---

### E-12 “标准库足够”：不等于所有功能都应自研

**原报告表述：**

> v1 不需要新增第三方依赖；标准库足够。

**修正后的结论：**

- “标准库足够”是正确的工程判断，但不能推导出“所有功能都必须自研”。应分别评估：
  1. **Cache-Control/freshness 解析**：标准库无解析器；自定义解析合理，但必须有 RFC 级表驱动测试；`pquerna/cachecontrol` 可作为候选，先做覆盖矩阵，不急于引入。
  2. **文件原子提交/临时文件**：标准库 `os.CreateTemp`/`Rename`/`fsync` 足够，不需要库。
  3. **并发等待/FlightGroup**：`x/sync/singleflight` 不能表达 tee-to-disk 语义，自研合理；但应尽量小。
  4. **HTTP 日期/媒体类型/头字段**：用 `http.ParseTime`、`mime.ParseMediaType`、`http.Header`/`textproto`，不要手写。
- “是否引入库”应基于测试覆盖、故障模型、依赖成本和维护状态，而不是“零依赖”口号。

### E-13 未知 `Cache-Control` 指令：RFC 要求忽略，不是要求旁路

**原报告表述：**

> Cache-Control 语法错误、重复值冲突或“无法安全解释的指令”保守旁路。

**RFC 原文（RFC 9111 §5.2.3）：**

> A cache MUST ignore unrecognized cache directives.

**修正后的结论：**

- **未知指令**：RFC 要求忽略其语义，不能因为不认识就认定响应不可缓存，也不能据此改变其他指令的含义。
- **语法错误/重复冲突**：项目可以选择保守旁路，这是项目策略；不是“未知指令”的同义词。
- **实现建议**：解析器区分三类：
  1. 可识别且可安全解释的指令 → 应用；
  2. 未知但语法合法的指令 → 忽略；
  3. 语法非法、重复冲突、无法确定参数 → 保守旁路（项目策略）。
- 测试：未知指令不影响已知指令；非法语法旁路；重复冲突旁路。

**对 MD-17 的影响：** 把“未知指令”和“非法/冲突”分开写，不要把前者标成 RFC 允许的旁路。

---

### E-14 `Cache-Control` 已知指令覆盖与 qualified 形式（复核二新增，复核三收紧）

**问题：** MD-17 只列出指令名，未覆盖 `no-cache="字段名"`（qualified）、`private="字段名"`（qualified）、`must-understand`（§5.2.2.3）、`no-transform`（§5.2.1.6/§5.2.2.6）；而 E-04 已把 qualified `no-cache`/`private` 列为 §3.1 的“存储头字段例外”，解析器却没有对应规则，形成内部不一致。

**RFC 依据：**

- 请求指令（§5.2.1）是 advisory，缓存可以选择不完全实现；响应指令（§5.2.2）是必须遵守的约束。**不能用一个不分方向的解析表处理二者。**
- `no-cache`（§5.2.2.4，qualified）：可复用响应，但列出的字段不得在未成功验证时发送。
- `private`（§5.2.2.8，qualified）：共享缓存不得存储列出的字段，但可存储其余部分。
- `must-understand`（§5.2.2.3）：不理解其状态码缓存要求时，不得依赖它绕过 `no-store`。
- `no-transform`（§5.2.1.6/§5.2.2.6）：缓存/中间件不得转换表示内容（不重压缩、不改 CE）。

**修正后的结论（v1 保守处理）：**

| 指令 | 方向 | v1 处理 | 依据/性质 |
| --- | --- | --- | --- |
| `no-cache`（无参数） | 响应 | 未经成功验证不得复用 | §5.2.2.4，MUST |
| `no-cache="f1, f2"` | 响应 | 暂按无参数 `no-cache` 处理（更严格，避免错误复用） | 项目策略；字段级语义 v1 不实现 |
| `private`（无参数） | 响应 | 共享缓存不得存储 | §5.2.2.8，MUST |
| `private="f1"` | 响应 | 暂按无参数 `private` 处理（整条不存储） | 项目策略；不做字段级裁剪 |
| `must-understand` | 响应 | 明确支持范围；不理解时不得据此绕过 `no-store` | §5.2.2.3，MUST |
| `no-transform` | 请求 | v1 不主动转换表示内容；是否遵守该请求指令由项目策略决定 | §5.2.1.6；请求指令整体 advisory |
| `no-transform` | 响应 | 中间件不得转换响应表示内容 | §5.2.2.6；MUST NOT transform |
| `max-age`/`s-maxage`/`public`/`must-revalidate`/`proxy-revalidate` | 响应 | 见 freshness、M-01、s-maxage 隐含 proxy-revalidate | §5.2.2 |
| `immutable` | 响应 | 仅新鲜期内跳过再验证；过期后仍再验证 | RFC 8246（扩展，非 §5.2.2） |

**请求与响应方向必须分开处理：**

- 请求 `no-transform` 属于请求缓存指令，受 §5.2.1 的 advisory 总体限定；客户端是在请求中要求中间件避免转换。
- 响应 `no-transform` 属于响应缓存指令，中间件 MUST NOT 转换响应表示内容。
- 不得将两种方向合并成一个统一的 MUST 规则。

**说明：**

- “qualified 暂按无参数处理”是**保守的项目策略**：比 RFC 更严格（整条不存储/必须验证），不泄漏敏感字段、不改变 origin 语义；但必须在 config-reference/architecture 记录为 v1 限制（不支持字段级 no-cache/private）。
- 解析器必须区分方向：请求侧 `no-cache`/`no-store`/`max-age` 是 advisory（项目可选择更严格），响应侧是 MUST。

**Go Transport 与 no-transform 的集成边界：**

缓存层不主动重新压缩、不修改 Content-Encoding，并不自动证明整个代理链符合响应 `no-transform`。cloudflared 当前使用的默认 `http.Transport` 在满足条件时会自动添加 `Accept-Encoding: gzip`，并对 gzip 响应进行透明解压；此时缓存层取得的 Body 已不是源站在线路上传输的原始表示。

1. 必须区分缓存层是否主动转换，与 Transport 是否已经转换。
2. 必须将 Transport 自动解压作为独立的协议集成场景。
3. 对响应含 `no-transform` 的情况，不能仅凭缓存层不重编码就宣称整个代理链天然符合规范。
4. 必须由维护者明确选择 Transport 行为：
   - 保留默认自动压缩处理，并明确其与 no-transform 的兼容性边界；
   - 或调整 Transport 行为，并重新验证 Accept-Encoding、Content-Encoding、Content-Length、Body 和连接复用语义。
5. 在该决策完成前，不得将 `no-transform` 标记为已完整支持。

**对 MD-17 的影响：** MD-17 指令表按“方向 + qualified + RFC 性质”重写，并引用本条目。
**对 E-04 的影响：** v1 不实现 qualified 字段级例外，E-04 的 §3.1 例外仅保留 hop-by-hop/Connection/`Proxy-*` 等；qualified 情况整条处理。
**测试：** `TestNoCacheQualifiedTreatedAsNoCache`、`TestPrivateQualifiedNotStored`、`TestMustUnderstandWithNoStore`、`TestNoTransformNotRecompress`、`TestRequestVsResponseDirectiveDirection`。

---

## 三、严重度与阻塞性重分类

原报告的 H-01～H-16 不是同一种风险。按“是否阻塞数据路径、阻塞哪个阶段”重新分级如下：

| 编号 | 问题 | 性质 | 阻塞阶段 | 是否必须维护者裁决 |
| --- | --- | --- | --- | --- |
| H-01 | 文档状态冲突 | 设计真值/可执行性 | 阶段 A | 否（执行修订） |
| H-02 | Vary 候选查找缺失 | 架构缺口 | 阶段 A/C | 是（完整 Vary vs AE-only，MD-01） |
| H-03 | Vary absent/empty、逐头规范化 | 协议/设计缺口 | 阶段 A/C | 若 AE-only，缩小为 AE 解析 + 其他 Vary 旁路 |
| H-04 | 不安全方法失效 | RFC MUST | 阶段 C | 否（必须做；同源 Location 可选） |
| H-05 | 请求 no-store | 存储 MUST + 读旁路策略 | 阶段 C | 是（读旁路策略，MD-05） |
| H-06 | 再验证请求重建 | 核心正确性 | 阶段 C | 否（必须做） |
| H-07 | 304 语义 | 核心正确性 | 阶段 C | 部分（Set-Cookie 转发，MD-19） |
| H-08 | D43 严格解析 | 已接受配置契约 | 阶段 B | 否（必须做） |
| H-09 | 未实现功能静默接受 | 配置/安全边界 | 阶段 B | 是（拒绝 vs warning，MD-07） |
| H-10 | ConfigLayer presence | 配置架构 | 阶段 B | 是（主配置字段类型，MD-08） |
| H-11 | HIT 响应重建 | 上游接入契约 | 阶段 D | 否（按 E-06 实现） |
| H-12 | 验证证据未绑定 commit | 过程可信度 | 阶段 B | 否（用临时 worktree） |
| H-13 | Edge 入站 AE 未测 | 产品可行性 | 阶段 A/C 前 | 是（MD-14） |
| H-14 | 并发验收矛盾 | 测试契约 | 阶段 D | 是（验收定义，MD-16） |
| H-15 | allow_cookie_public | 未实现安全例外 | 阶段 B | 是（拒绝，MD-07） |
| H-16 | 核心 HTTP 测试缺失 | 质量风险 | 跨阶段 | 否（先矩阵，后逐项 TDD） |

**结论：**

- “阻塞数据路径”的是 H-02/H-03（若完整 Vary）、H-04/H-05/H-06/H-07、H-11、H-14。
- H-01/H-08/H-09/H-10/H-15 主要阻塞**配置接线**。
- H-12/H-13/H-16 是**过程/产品/质量门禁**，不应和数据正确性风险等量齐观。

---

## 四、维护者决策清单

> 每条给出：问题、选项、建议、阻塞阶段、所需证据。建议不是代替维护者裁决；是本审计的推荐。

### MD-01 v1 的 `Vary` 范围

- 问题：完整 Vary，还是 AE-only？
- 选项：
  - A. 完整 Vary：实现 baseKey→候选变体索引、逐头规范化、候选上限、304 Vary 重建。
  - B. AE-only：隐式 AE + `Vary: Accept-Encoding`；其他 Vary 整体旁路。
- 建议：**B**。它把 v1 的范围限制在可验证的静态资源场景，避免半套 Vary 索引。
- 阻塞：阶段 A 冻结契约；阶段 C 实现。
- 证据/前提：GoToSocial `/assets`、`/fileserver` 通常无其他 Vary；Edge AE 分布（MD-14）。

### MD-02 CE allowlist

- 问题：v1 允许哪些 `Content-Encoding`？
- 选项：无 `Content-Encoding`（即 `identity`）和 `gzip`；是否加 `br`/`zstd`/`deflate`。
- 建议：**v1 只允许“无 Content-Encoding（identity）”和 `gzip`**；其他 CE（含 `br`/`zstd`/`deflate`）即使客户端接受也 BYPASS（实现策略，不是 RFC 结论）。注意：`identity` 不是实际的 Content-Encoding 值，它表示“没有内容编码”，此时 CE 字段应为空；若真实流量显示 `br` 是主路径，再单独评估。
- 阻塞：阶段 C（D42b 纯函数）。
- 证据：D42a 数据、GoToSocial 实际响应（MD-15）。

### MD-03 AE 支持语法子集与 q 规范化

- 问题：严格解析到什么程度？
- 建议：明确支持子集：
  - token 列表、OWS、`;q=`；
  - q 值必须是 RFC qvalue 语法（0–1，最多 3 位小数）；
  - 规范形式统一（例如三位小数或去尾零）；
  - token 排序、保留 `*`/identity/q=0；
  - 重复/冲突/空元素/非法 q/未知参数 → BYPASS。
- 说明：项目不需要实现完整协商引擎；超出子集就旁路。
- 阻塞：阶段 C。

### MD-04 304 的客户端响应形态

- 问题：无客户端条件的 GET，源站 304 后返回什么？
- 建议：**200 + 存储 Body**（RFC 9111 §4.3.2 的 MUST 方向）；只有客户端条件匹配时才返回 304。
- 阻塞：阶段 C。
- 证据：RFC 9111 §4.3.2/§4.3.4；GTS `/assets` 语义（MD-15）。

### MD-05 请求 `no-store` 的读旁路

- 问题：v1 是否对请求 `no-store` 执行读旁路？
- RFC 约束：
  - RFC 9111 §5.2.1：请求指令整体为 advisory。
  - §5.2.1.5：请求 `no-store` 的具体语义为不得存储请求及其响应。
  - §5.2.1.5 明确保留已有缓存响应满足当前请求的情况。
- 项目决策：
  - 本项目选择实现请求 `no-store`，并严格遵守其不存储语义。
  - v1 额外选择读写全部旁路，以简化实现和测试。
  - 读旁路是项目策略，不得标注为 RFC MUST。
- 测试：不存储行为与读旁路策略分开测试。
- 阻塞：阶段 C。

### MD-06 不安全方法失效范围

- 问题：只失效目标 URI，还是也失效同源 `Location`/`Content-Location`？
- 建议：**目标 URI 必须失效（MUST）；同源 Location/Content-Location 作为 MAY，v1 若实现成本低则做，否则文档明确不做；跨源绝不失效。**
- 阻塞：阶段 C。

### MD-07 未实现功能的配置策略

- 问题：`probe.enabled`、`admin.enabled`、`allow_cookie_public`、`assume_public_media`、`cloudflare_ttl`、`metrics` 怎么处理？
- 建议（复核二）：**统一 fail-fast。显式启用尚未实现的功能 → 启动失败（CFG-005）**，不能让用户误以为配置已生效（H-09）。默认值可为 false/空；只有“显式启用未实现功能”才拒绝。
  - `allow_cookie_public=true` → 启动失败（安全）
  - `assume_public_media=true` → 启动失败（未实现）
  - `probe.enabled=true` → 启动失败
  - `admin.enabled=true` → 启动失败
  - `metrics.enabled=true` → 启动失败（实现指标后再开放；默认 false）
  - `cloudflare_ttl` 非空 → 暂时启动失败，实现头注入后开放
- 例外：若维护者选择“warning 而非失败”，必须写成明确决策并在启动日志打印高亮警告；安全相关项不建议 warning。
- 阻塞：阶段 B。

### MD-08 主配置 `cache:` 字段类型

- 问题：`*cache.Config` 还是 `*cache.ConfigLayer`？
- 建议：**`*cache.ConfigLayer`**（或等价 presence 结构），保留字段未设置/显式零值。
- 阻塞：阶段 B。

### MD-09 JSON/YAML 规则是否要求显式 `hosts`

- 问题：缺省 `hosts` 是否等于 `*`？
- 建议：v1 **要求显式 hosts**，或至少文档醒目标注并提供“第一条匹配遮蔽”测试。
- 阻塞：阶段 B/C。

### MD-10 background refresh / `use_stale` 是否进入 v1

- 问题：v1 是否实现后台刷新？
- 建议：M0 明确关闭；完整 v1 若包含，必须定义触发、单对象一个 refresh、引擎 Context、超时、失败保留旧对象、指标；否则修改 requirements/STATIC。
- 阻塞：阶段 C/D。

### MD-11 `pquerna/cachecontrol` 是否引入

- 问题：自研 Cache-Control/freshness 还是用库？
- 建议：**先不引入**；先写 20–30 个 RFC 覆盖用例。若自研解析器测试成本过高，再评估库的维护状态、s-maxage/qualified no-cache/非法值覆盖和依赖成本。
- 阻塞：阶段 C（可后置）。

### MD-12 D43 JSON 严格性是否立即补

- 问题：`TUNNEL_CACHE_RULES` 的重复键/大小写/null 是否现在补？
- 建议：**立即补**。这是 Accepted D43 的一部分，且属于活跃配置路径；不应无限期留到 T1b。
- 复核二/复核三补充（YAML Anchor/Alias/merge key 范围）：必须分别测试和决定以下行为，不得把“Anchor 未使用”和“Alias/merge key 不受支持”合并成一个拒绝规则：
  - Anchor 定义但未被 Alias 引用：不得仅因未使用而报错。
  - 正常 Alias：明确支持或拒绝，不得静默忽略。
  - YAML merge key（`<<`）：明确支持或拒绝。
  - 重复 Anchor 定义：明确错误处理。
  - 未定义 Alias：必须产生解析错误。
  - 非法引用：必须产生明确解析错误。
  - Anchor 是节点锚定机制；Alias 是对锚定节点的引用；`<<` 是 YAML merge key，涉及映射合并语义。
  - 最终策略必须以当前 YAML 解析库（yaml.v3）实际节点模型与解析行为为准，不能仅凭语法概念声称“已支持/已拒绝”。
- 阻塞：阶段 B。

### MD-13 验证基线使用临时 worktree

- 问题：如何在不污染审计对象的前提下验证？
- 建议：**临时 worktree/副本**，检出目标 commit，跑完整门禁，记录 commit/命令/退出码。
- 阻塞：阶段 B。

### MD-14 Edge 入站 AE 实验

- 问题：Edge 是否把 AE 转发到 cloudflared？
- 建议（复核二）：在 `ProxyHTTP` 入口做**脱敏分类观测**（不记录原始头、不记录用户请求内容，只记录分类计数/比例）：
  - AE 缺失 / 空值 / 合法值 / 非法值；
  - `gzip` 的 q 值分布；`identity` 的 q 值分布；wildcard（`*`）的 q 值分布；
  - 多行字段比例；重复 token 比例。
  只有这样才能回答“真实流量是否允许 gzip、是否排除 identity、wildcard 是否影响编码选择”，而不只是“Edge 是否转发 AE”。
- 阻塞：阶段 A 冻结 AE 方案前。

### MD-15 GoToSocial 实际响应采样

- 问题：`/assets`、`/fileserver`、S3 302 的真实头与条件请求行为是什么？
- 建议（复核二）拆成两个实验，避免把普通 GET 的行为当成 304 的证据：
  1. **普通响应采样**：状态码、`Cache-Control`、`ETag`、`Last-Modified`、`Vary`、`Content-Encoding`、`Content-Length`、`Location`。
  2. **条件请求验证**：普通 GET / 带 `If-None-Match` 的 GET / 带 `If-Modified-Since` 的 GET / HEAD / 302 跳转链；重点记录 **304 响应本身**的 `ETag`、`Last-Modified`、`Cache-Control`、`Vary`、`Set-Cookie`。
- 阻塞：阶段 D 前；影响 MD-01/MD-02/MD-04。

### MD-16 并发验收定义

- 问题：CONC-001 “100 并发只回源一次”在失败/不可缓存时是否成立？
- 建议：拆成三条验收：
  1. 成功且可缓存的 100 并发 → origin 恰好一次；
  2. leader 失败/不可缓存 → 等待者各自回源（有界）；
  3. 等待者上限满 → 直接回源，不默认 503（或明确可选 503 策略）。
- 阻塞：阶段 D。

### MD-17 `Cache-Control` 解析器策略

- 问题：支持哪些指令/语法？
- 建议（复核二）：按“方向 + qualified 形式 + RFC 性质”组织，详见 E-14：
  - 请求指令（advisory，§5.2.1）：`no-cache`、`no-store`、`max-age`、`max-stale`、`min-fresh`、`only-if-cached`、`no-transform`；项目可选择更严格（如读旁路）。
  - 响应指令（RFC 9111 §5.2.2）：`max-age`、`s-maxage`、`no-cache`、`no-store`、`private`、`public`、`must-revalidate`、`proxy-revalidate`、`must-understand`、`no-transform`。
  - Cache-Control 扩展：`immutable`（RFC 8246），单独处理，不归入 RFC 9111 §5.2.2 响应指令列表。
  - qualified：`no-cache="..."`/`private="..."` 暂按无参数处理（保守，见 E-14）。
- **`immutable`（RFC 8246）**：仅在响应仍 fresh 时发挥作用；客户端在新鲜期内 SHOULD NOT 发起条件请求；代理对仍 fresh 的 immutable 响应 SHOULD 跳过条件再验证；响应过期后仍按通常的再验证规则处理；不得表述为 RFC 9111 §5.2.2 中统一的 MUST 响应指令。
- **未知指令**：按 RFC 9111 §5.2.3 忽略其语义，不能因为不认识就旁路或改写其他指令。
- **非法语法/重复冲突/参数无法确定**：项目可以选择保守旁路；这是项目策略，不是 RFC 对未知指令的要求。
- 阻塞：阶段 C。

### MD-18 `Age`/`Date`/`Expires` 异常策略

- 问题：缺失/非法/多值如何处理？
- 建议：无 Date 用接收时间；非法 Expires 视为 stale；非法/多值 Age 按 RFC（忽略/取第一个）；使用 `http.ParseTime`；单调时钟计算 resident time。
- 阻塞：阶段 C。

### MD-19 304 `Set-Cookie` 的客户端策略

- 问题：不持久化后，是否转发给本次客户端？
- 建议：**不持久化；本次客户端响应按 origin 304 头处理**（不得写入共享对象）；若选择丢弃，必须在安全文档明确并测试。
- 阻塞：阶段 C。

### MD-20 配置文件/文档真值修订的执行方式

- 问题：一次全改还是分批？
- 建议：一次性完成状态真值修订（H-01），避免新旧状态混合；之后每次决策变更同步 `requirements.md`/`architecture.md`/`config-reference.md`/`testing.md`。
- 阻塞：阶段 A。

---

## 五、修订后的阶段计划（A–D）

> 不建议照原报告 P0-1～P0-12 机械执行；按依赖关系分四阶段。

### 阶段 A：统一设计真值（1–2 天）

必须完成：

- 修正 README、architecture、implementation-plan、schedule、testing、phase0、decisions 内部的 Accepted/Proposed 状态。
- 写入 D42b 最终契约：AE 支持子集、q 规范化、CE allowlist、Vary 去重、HIT 二次校验。
- 决定 v1 是完整 Vary 还是 AE-only（MD-01）。
- 明确 304 的三份输出与客户端 200/304 形态（MD-04）。
- 明确请求 no-store 的 RFC/项目策略区分（MD-05）。
- 明确不安全方法失效范围（MD-06）。
- 明确未实现功能的统一 fail-fast（MD-07）：显式启用即启动失败。
- 明确主配置字段类型（MD-08）。

**验收：** 文档状态扫描无矛盾；每个 High 项在文档中有明确归属（实现/延期/拒绝）。

### 阶段 B：配置与验证基线（1–2 天）

必须完成：

- D43 严格 JSON/YAML 校验接入活跃路径（重复键/大小写/null/空文件/顶层未知/YAML Anchor 无 Alias）。
- 统一 YAML 解析和配置合并路径；主配置保留 `ConfigLayer` presence。
- 未实现功能统一 fail-fast（见 MD-07 复核二）：`allow_cookie_public=true`/`assume_public_media=true`/`probe.enabled=true`/`admin.enabled=true`/`metrics.enabled=true`/`cloudflare_ttl` 非空均启动失败。
- 用临时 worktree 重跑组装、build、test、race、vet；验证记录绑定 commit。
- 建立测试矩阵（不要求全部实现）。

**验收（不能只看 `go test ./cache/...` 通过）：**
- 配置错误 fail-fast；验证记录可复现并绑定 commit。
- 跨来源组合测试：主配置与独立配置文件合并优先级、环境变量覆盖、CLI 显式参数覆盖、显式零值与未设置的区别。
- 同一配置在 JSON 与 YAML 下语义一致（含 null/重复键/anchor）。
- ConfigLayer presence 语义通过“多来源组合”验证，而不只是单结构体单元测试。

### 阶段 C：协议基础（3–5 天）

按顺序：

1. AE 解析/规范化/CE 可接受性纯函数（D42b）。
2. Vary 支持范围（完整或 AE-only）。
3. Cache-Control 解析与 freshness/Age。
4. 再验证请求构造（快照 + 新请求）。
5. 304 选择/更新/客户端回放（ETag/Last-Modified 两条路径）。
6. 客户端条件头优先级：`If-None-Match` 优先于 `If-Modified-Since`（RFC 9111 §4.3.2）；客户端条件与缓存自身验证条件不一致时的行为。
7. unsafe method 失效。
8. 每项先写失败测试，再实现。

**验收：** 每个纯函数/协议路径有独立表驱动测试；不接磁盘缓存。

### 阶段 D：缓存数据路径（4–7 天）

按顺序：

1. 请求准入与响应准入。
2. MISS → tee → 临时文件 → 原子提交。
3. HIT 响应重建（CL/204/hop-by-hop）。
4. FlightGroup、等待者取消、上限。
5. 磁盘满/写失败/崩溃/并发故障注入。
6. GoToSocial 真实 E2E（`/assets`、`/fileserver` 默认零读写、S3 302 旁路）。

**验收：** 需求矩阵、race/vet、故障注入、E2E；独立 review 的 High 清零。

### 原 P0 清单的重新归属

| 原 P0 | 新阶段 | 说明 |
| --- | --- | --- |
| P0-1 文档真值 | A | 先做 |
| P0-2 D43 严格化 | B | 配置接线前 |
| P0-3 主配置 ConfigLayer | B | 配置接线前 |
| P0-4 再验证请求重建 | C | 协议基础 |
| P0-5 304 回放/合并 | C | 协议基础 |
| P0-6 Vary 查找/收窄 | A 决策 + C 实现 | 先裁决范围 |
| P0-7 不安全方法失效 | C | 目标 URI MUST；同源 Location MAY |
| P0-8 未实现功能拒绝 | B | 配置接线前 |
| P0-9 HIT 响应重建 | D | HIT 前 |
| P0-10 验证基线 | B | 临时 worktree |
| P0-11 Edge AE | A 实验 | 产品可行性 |
| P0-12 并发验收 | D | FlightGroup 前 |

**结论：** 原 P0 不是同一种“开发任务”，应拆成“设计裁决（A）/配置基线（B）/协议基础（C）/数据路径（D）”。

---

## 六、必须完成的外部实验

1. **Edge → cloudflared 的 AE 实测**：确认实际请求是否携带 `Accept-Encoding`、是否为空、是否多行、是否被改写；决定 D42b 的收益和是否调整缺失 AE 策略。
2. **GoToSocial 实际响应采样**：至少检查 `/assets`、`/fileserver`、S3 302 的状态码、`Cache-Control`、`ETag`、`Last-Modified`、`Vary`、`Content-Encoding`、`Content-Length`、`Location`。

这两项不能用单元测试替代；应在阶段 A/C 前完成。

---

## 七、测试矩阵补充（按阶段）

| 阶段 | 必测项 | 说明 |
| --- | --- | --- |
| A | 文档状态/链接/字段一致性扫描 | 不写代码 |
| B | JSON 重复键/大小写/null；YAML 空文件/null/别名/Anchor（无 Alias）/顶层未知；ConfigLayer presence（跨来源组合）；未实现功能拒绝 | 配置契约 |
| C | AE 解析/规范化/CE 可接受性；Vary 支持范围；Cache-Control/freshness/Age（含请求/响应方向、qualified 形式）；再验证请求；304 validator/合并/客户端 200/304；客户端条件头优先级（If-None-Match 优先）；unsafe invalidation | 纯函数 + httptest，不接磁盘 |
| D | 请求/响应准入；MISS/HIT；tee 写失败；并发 MISS/取消/上限；崩溃恢复；磁盘满/权限/损坏；HIT CL/204；E2E | 数据路径 + 故障注入 |

**第三轮新增用例（协议放 C，YAML 放 B，不要求在阶段 B 全部实现）：**

| 编号 | 测试 | 阶段 | 目的 |
| --- | --- | --- | --- |
| CC-01 | 请求 `no-store` 不写入存储 | C | 验证项目选择实现后的不存储行为 |
| CC-02 | 请求 `no-store` 读旁路 | C | 验证项目策略 |
| CC-03 | 请求 `no-transform` | C | 不误判为响应侧 MUST |
| CC-04 | 响应 `no-transform` | C | 验证禁止转换 |
| CC-05 | Transport 自动解压与 `no-transform` | C | 验证代理链集成边界 |
| CC-06 | `immutable` 新鲜期跳过再验证 | C | 验证 RFC 8246 行为 |
| CC-07 | `immutable` 过期后再验证 | C | 防止错误地永久跳过验证 |
| YAML-01 | 未使用 Anchor | B | 不因 Anchor 未使用而拒绝 |
| YAML-02 | 正常 Alias | B | 验证已决定的 Alias 策略 |
| YAML-03 | merge key | B | 验证映射合并策略 |
| YAML-04 | 重复 Anchor | B | 验证重复定义处理 |
| YAML-05 | 未定义 Alias | B | 验证解析错误 |

**原则：** 先矩阵后实现；每个功能先写失败测试；未实现功能的测试标 N/A/Deferred，不标通过。

---

## 八、文档修订清单（在 `dsf.md` 基础上）

| 文档 | 修改 |
| --- | --- |
| `dsf.md` | 保留原文；在开头加一行“勘误与裁决见 `dsf-errata.md`，冲突以 errata 为准”。（可选） |
| `README.md` L116/L118 | D42/D43 改为 Accepted；删除“仍为 Proposed/确认后再接”。 |
| `docs/architecture.md` L206 | 删除“按 token 排序”旧 AE 规范化；引用 D42b 最终契约。 |
| `docs/architecture.md` L67 | `Cache *cache.Config` → `*cache.ConfigLayer`（或 presence 结构）。 |
| `docs/architecture.md` §5.1/§10 | 补 Vary 支持范围、304 三份输出、再验证请求构造、HIT 头重建。 |
| `docs/decisions.md` L295/L320/L322/L361 | 删除 D42b 待决/D43 待确认；补 CE allowlist、q 语法、304/Set-Cookie 策略。 |
| `docs/requirements.md` | CACHE-001 补 2xx/3xx 失效；CACHE-004 补请求 no-store（区分 MUST/策略）；CACHE-003 引用 D42b；CONC-001 拆分验收；CACHE-005 负缓存字段或删除承诺。 |
| `docs/implementation-plan.md` L329/L821 | 删除 D42/D43 待确认；删除 `response_headers`。 |
| `docs/schedule.md` L116 | 删除“若 D42 未决”。 |
| `docs/testing.md` §3.12 | D43 改为 Accepted；补 E-04/E-05/E-06/E-07 用例。 |
| `docs/phase0-recon.md` L120 | D42 改为 Accepted；补 HEAD/多行/Edge AE 缺口。 |
| `docs/config-reference.md` | hosts 默认、未实现功能策略、cloudflare_ttl 格式、304/204 语义、allow_cookie_public 拒绝。 |
| `docs/gotosocial.md` | “默认返回 304”改为“无客户端条件 200+Body；客户端条件匹配可 304”。 |
| `docs/security.md` | XFP/Location/签名 query/未实现安全配置拒绝。 |
| `docs/ai-development.md` L81 | 删除 `method` 日志字段。 |
| `docs/cloudflared-cache-ai-agent-spec-v0.1.0.md` L338 | 删除响应头条件。 |
| `references/README.md` | Nginx 日期改为 2026-10-20（commit 不变）。 |

---

## 九、最终结论

保留 `dsf.md` 的总体判断：

- 没有发现需要推翻整体架构的问题。
- 发现了足以阻止缓存数据路径实现的契约缺口。
- 当前最重要的不是增加代码，而是先冻结正确的实现契约，再恢复可复现的验证基线。
- 不需要继续扩展参考项目对比，也不需要立即引入第三方缓存库。

本文件建议作为后续工程工作的**第一优先级输入**：

1. 先完成阶段 A（真值与契约）。
2. 再完成阶段 B（配置与验证基线）。
3. 然后按阶段 C/D 逐项 TDD 实现。

---

## 附录：本勘误引用的 RFC 条款

- RFC 9111 §3.1：存储头字段及例外（hop-by-hop、Connection 点名字段、qualified no-cache/private、Proxy-* 等）。
- RFC 9111 §3.2：更新存储头字段的“添加/替换 + 例外”，明确 `Content-Length` 例外。
- RFC 9111 §4.1：Vary 匹配；缺失只能匹配缺失。
- RFC 9111 §4.3.2：客户端条件请求；304 的 ETag 不在客户端列表时必须生成 200。
- RFC 9111 §4.3.4：304 的 validator 选择与更新规则；无匹配不得更新。
- RFC 9111 §4.3.5：HEAD 200 更新/失效 GET 的 SHOULD。
- RFC 9111 §4.4：不安全方法失效；目标 URI MUST；同源 Location/Content-Location MAY；跨源 MUST NOT；“非错误”=2xx/3xx。
- RFC 9111 §5.2.1.5：请求 no-store 禁止存储；已缓存响应例外。
- RFC 9111 §5.2.2.3：must-understand（不理解时不得绕过 no-store）。
- RFC 9111 §5.2.2.4：no-cache（含 qualified 形式）。
- RFC 9111 §5.2.2.5：响应 no-store 不得用于满足其他请求（与请求侧区分）。
- RFC 9111 §5.2.1.6 / §5.2.2.6：no-transform（请求/响应）。
- RFC 9111 §5.2.2.8：private（含 qualified 形式）。
- RFC 9111 §5.2.2.10：s-maxage 隐含 proxy-revalidate（原报告保留）。
- RFC 9110 §8.6：1xx/204 不得发送 Content-Length。
- RFC 9110 §15.3.5：204 语义。
- RFC 9110 §15.4.5：304 语义。
- RFC 9110 §12.5.3：Accept-Encoding 与 Content-Encoding 可接受性（D42b）。
- RFC 6265 §3：Set-Cookie 不本身禁止缓存；项目“不存储”是更严格策略。
- RFC 5861：stale-while-revalidate / stale-if-error（项目自定义 Grace/Keep；非强制）。
- RFC 9211：Cache-Status（项目用 X-Cache；非强制）。
