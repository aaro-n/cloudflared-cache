# 01 标准符合性

> 规范基线：RFC 9111（HTTP Caching）、RFC 9110（HTTP Semantics）。
> 判定只依据 RFC 的 MUST/SHOULD/MAY；项目额外约束单独标注为“项目策略”。

## 1. 总矩阵

| # | 主题 | RFC | 当前设计 | 判定 | 行动 |
| --- | --- | --- | --- | --- | --- |
| S1 | `Vary` 匹配语义 | 9111 §4.1 | 变体值“规范化后用 `,` 连接，缺失用空标记” | **不符合**（缺失/空值未区分；规范化未按头字段语义） | 必须修正 |
| S2 | `Vary` 变体查找 | 9111 §4.1 | 最终键 `baseKey‖variantHash`，但未定义如何从 baseKey 找到候选变体 | **设计缺口** | 必须补充 |
| S3 | 非安全方法失效 | 9111 §4.4 | 只规定 POST 等方法旁路，未失效已存对象 | **不符合 MUST** | 必须补充 |
| S4 | `s-maxage` 隐含 `proxy-revalidate` | 9111 §5.2.2.10 | 只检查显式 `must-revalidate`/`proxy-revalidate` | **部分不符合** | 必须补充 |
| S5 | 304 头字段合并 | 9111 §3.2、§4.3.4 | “按 RFC 合并允许更新的头”，未列出例外 | **不完整** | 必须明确 |
| S6 | 204 的 `Content-Length` | 9110 §8.6、§15.3.5 | 允许 204，未禁止回放 `Content-Length` | **不符合 MUST NOT** | 必须修正 |
| S7 | `Expires`/`Date`/`Age` 回退 | 9111 §4.2.1、§4.2.3、9110 §6.6.1 | 公式正确，但未规定 `Date` 缺失/非法时的回退 | **不完整** | 建议修正 |
| S8 | 请求 `no-store` | 9111 §5.2.1.5 | 未处理请求侧 `no-store` | **不符合 MUST NOT** | 必须补充 |
| S9 | 请求 `no-cache`/`max-age` | 9111 §5.2.1 | 未处理 | 允许（advisory），但建议实现 | 建议 |
| S10 | GET 带 Body | 9110 §9.3.1 未定义 | 未旁路/未纳入键 | **风险** | 建议旁路 |
| S11 | 客户端条件请求 / HEAD 更新 | 9111 §4.3.5、§4.3.2 | 未定义 | 可选（SHOULD/MAY） | 建议记录 |
| S12 | RFC 5861 / 9211 | 5861、9211 | 自定义 Grace/Keep；`X-Cache` | 可选扩展 | 建议后续 |
| S13 | `Vary: *` | 9111 §4.1 | 不缓存 | 符合 | 保持 |
| S14 | Authorization | 9111 §3.5 | 默认旁路 | 比标准更严格，安全 | 保持 |
| S15 | `private` / `no-store` | 9111 §5.2.2.7/§5.2.2.5 | 不存储 | 符合 | 保持 |
| S16 | `no-cache` 响应 | 9111 §5.2.2.4 | 存储但每次验证 | 符合（qualified 形式按 unqualified 处理，常见） | 保持/记录 |
| S17 | 逐跳头过滤 | 9110 §7.6.1 | 过滤固定字段 + `Connection` 动态字段 | 符合 | 保持 |
| S18 | 状态码集合 | 9110 §15.1 | 200/203/204；206/3xx 旁路 | 比默认更严格，安全 | 保持 |
| S19 | `Accept-Encoding` 表示 | 9110 §12.5.3 | D42 契约 | 符合 | 保持 |
| S20 | Range/206/101/Trailer/SSE | 9110/9111 | 旁路 | 安全 | 保持 |

## 2. 详细问题

### S1 `Vary` 匹配未区分“缺失”和“显式空值”，且规范化未按头字段语义定义

**RFC 9111 §4.1**：

- 只有当 `Vary` 指定的请求头在“原始请求”和“当前请求”中匹配时，才能在不验证的情况下复用。
- 允许的转换只有：删除/增加语法允许的空白；合并同名字段行；按该头字段规范已知等价的规范化（例如顺序无关时重排、大小写不敏感时统一大小写）。
- **“If ... a header field is absent from a request, it can only match another request if it is also absent there.”**

**当前设计**（`architecture.md` §5.1、`implementation-plan.md` §4.3）：

```text
variantHash = SHA-256(
  sort(varyNames) 中每个 name + "=" +
  规范化后的请求头值（多值用 "," 连接，缺失用空标记）
)
```

问题：

1. “缺失用空标记”没有说明该标记是否与“头存在但值为空”不同。RFC 要求 absent 只能匹配 absent；如果两者共用同一标记，会错误命中。
2. “规范化”没有按头字段语义定义。对任意 Vary 头统一小写/去空白可能错误合并两个语义不同的值；反过来，对大小写不敏感的头不规范化只会多 miss，尚属安全，但会放大键空间。
3. 多值头统一用 `,` 连接不适用于所有字段（例如 `Cookie` 用 `;` 分隔；虽然 v1 默认旁路 Cookie 请求，但 `Vary: Cookie` 仍可能出现）。

**参考实现**：

- Nginx `src/http/ngx_http_file_cache.c` 的 `ngx_http_file_cache_vary_header()` 只对 `Accept-Charset`、`Accept-Encoding`、`Accept-Language` 做规范化，其余头按原始值哈希。
- Souin `pkg/rfc/vary.go` 的 `GetVariedCacheKey()` 只做 `TrimSpace`，并对包含 `;`/`:` 的值做转义，不做通用小写。

**建议**：

- 为 Vary 匹配定义显式函数 `varyFieldValue(name, header) (present bool, canonical string)`：
  - 默认：`present=false` 与 `present=true, value=""` 必须是不同的规范值；
  - 多行字段按 RFC 9110 §5.2 合并；
  - 仅对白名单头（至少 `Accept-Encoding`，可选 `Accept-Charset`/`Accept-Language`）应用其规范定义的规范化；
  - 其他头保留字段值字节（去掉首尾 OWS）。
- 在 `testing.md` 增加：absent vs 显式空值、单行 vs 多行、大小写敏感/不敏感头、含逗号/分号的值。

### S2 缺少 `Vary` 变体查找算法

**问题**：`baseKey‖variantHash` 是对象键，但要计算 `variantHash` 必须先知道响应 `Vary` 里的头名。请求到达时，缓存还不知道该 baseKey 下存了哪些 Vary 组合，因此不能只靠一个最终键查找。

**RFC 9111 §4.1** 要求“如果多个存储响应匹配，选择其一”；这隐含需要维护 baseKey 到候选响应/变体元数据的索引。

**参考实现**：

- Nginx 使用主键 + 二次键（`ngx_http_file_cache_reopen`），先找主键再按 Vary 计算 variant。
- Souin 用 `baseKey + VARY_SEPARATOR + varied values`，并在存储提供者中用 `varyVoter()` 扫描同前缀候选键。

**建议**：

- 明确索引模型：每个 baseKey 记录一个候选变体列表（或一个存储的 `Vary` 元数据记录），查找时先取候选，再按 S1 的匹配函数逐个比较。
- 明确候选上限、Vary 头名集合变化（304 更新 `Vary`）时的处理。
- 在 T3 测试中覆盖：同 baseKey 多 Vary 变体、Vary 名称变化、缺失/空值、`Vary: *`、重启后恢复。

### S3 未实现非安全方法失效（MUST）

**RFC 9111 §4.4**：

> A cache MUST invalidate the target URI when it receives a non-error status code in response to an unsafe request method.

“non-error” = 2xx 或 3xx。当前 `requirements.md` CACHE-001 只写“POST 等永不读写缓存”，`architecture.md` §17 也没有失效路径。旁路 ≠ 失效：如果 POST/PUT/DELETE 成功修改了资源，后续 GET 仍可能命中旧对象。

**建议**：

- 所有方法都经过 Engine 的入口；非 GET/HEAD 直接调用 origin，但在拿到 2xx/3xx 后，使目标 URI（以及可选的 `Location`/`Content-Location` 同源 URI，MAY）失效。
- 失效实现可以复用 generation/索引删除；必须考虑与在途 MISS/刷新任务的竞态。
- 增加测试：POST 200 后 GET 不得命中旧对象；POST 500 不失效；不同 origin 的 `Location` 不失效（RFC 9111 §4.4 的防 DoS 限制）。

### S4 `s-maxage` 隐含 `proxy-revalidate`

**RFC 9111 §5.2.2.10**：

> The s-maxage directive incorporates the semantics of the proxy-revalidate response directive for a shared cache. A shared cache MUST NOT reuse a stale response with s-maxage ... until it has been successfully validated.

当前 `architecture.md` §7 只写显式 `must-revalidate`/`proxy-revalidate` 过期后不得 stale。若只检查这两个指令，带 `s-maxage` 的对象过期后可能被 Grace 路径返回 stale。

**建议**：新鲜度判定把 `s-maxage` 当作隐含的 `proxy-revalidate`；增加 `s-maxage` + Grace 的测试。

### S5 304 合并未明确例外

**RFC 9111 §3.2** 规定更新存储头字段时，以下字段除外：

- 存储响应所依赖的字段（例如影响表示的字段）；
- 接收方自动处理并移除的字段；
- **`Content-Length`**。

**RFC 9111 §4.3.4** 要求用 304 的头字段更新存储响应。当前 `architecture.md` §10 只写“按 RFC 合并允许更新的头”，没有列出 `Content-Length`，也没有处理 304 中的 `Set-Cookie`/`Vary` 变化。

**建议**：

- 明确 304 更新白名单/黑名单：不得用 304 的 `Content-Length` 覆盖存储 Body 的长度（RFC 9111 §3.2 明确排除）；`Set-Cookie` 不得写入共享对象（项目策略 D12；RFC 6265 §3 明确说明 Set-Cookie 的存在本身不禁止缓存，因此这是项目更严格的选择，不是 RFC 要求）；`Vary` 变化必须重建变体索引。
- 304 中的 `Date`/`Age`/`Cache-Control`/`Expires`/`ETag`/`Last-Modified` 按 §3.2 更新。
- 增加测试：304 带 `Content-Length`、`Set-Cookie`、不同 `Vary`、无 `Date`。

### S6 204 不得发送 `Content-Length`

**RFC 9110 §8.6**：

> A server MUST NOT send a Content-Length header field in any response with a status code of 1xx (Informational) or 204 (No Content).

当前响应准入允许 204，并写“204 例外，长度 0”。HIT 回放如果重建 `Content-Length: 0`，会违反 MUST NOT。204 也不能有 Body/Trailer（RFC 9110 §15.3.5）。

**建议**：

- 204 的存储元数据可以不保存 Body；回放时不设置 `Content-Length`、`Transfer-Encoding`，Body 使用 `http.NoBody`。
- 增加测试：204 MISS/HIT 的响应头不含 `Content-Length`，客户端能正常结束。

### S7 `Expires`/`Date`/`Age` 回退

**RFC 9111 §4.2.1**：`Expires - Date` 时，如果 `Date` 不存在，使用“消息被接收的时间”（RFC 9110 §6.6.1）。
**RFC 9111 §4.2.3**：`date_value` 按 RFC 9110 §6.6.1 处理；无 `Date` 时使用接收时间。

当前公式只写 `Date`，没有回退；也未规定：

- 非法 `Date`/`Expires` 的处理（建议视为 stale，RFC 9111 §4.2.1 鼓励）；
- `Age` 非法值忽略（RFC 9111 §5.1）；
- 多值 `Age` 取第一个（RFC 9111 §5.1）；
- 使用单调时钟计算 `request_time`/`response_time`/`now`，避免系统时钟回拨。

**建议**：在 `freshness.go` 规格中写清回退和非法值策略；用 `fakeClock` 表驱动测试。

### S8 请求 `no-store` 是 MUST NOT 存储

**RFC 9111 §5.2.1.5**：

> A cache MUST NOT store any part of either this request or any response to it.

虽然 §5.2.1 开头说请求指令总体是 advisory，但 `no-store` 这一条使用了 MUST NOT。当前请求准入没有检查请求 `Cache-Control: no-store`，可能把响应写入磁盘。

**建议**：请求含 `no-store` 时读写都旁路；增加测试。

### S9 请求 `no-cache`/`max-age`（advisory）

**RFC 9111 §5.2.1**：请求指令是 advisory，caches MAY implement。`no-cache` 请求表示客户端希望先验证；`max-age` 表示希望年龄不超过某值。当前未处理，标准上允许，但用户体验上可能返回客户端明确不想直接使用的缓存。

**建议**：至少实现 `no-cache`（强制验证）和 `max-age`（限制可接受年龄）；`min-fresh`/`max-stale`/`only-if-cached` 可后续。标记为项目增强，不写成 MUST。

### S10 GET 带 Body

HTTP 语义没有为 GET 定义 Body 的通用含义；缓存键也不包含 Body。若 GET 带非空 Body，两个请求可能键相同但源站响应不同。建议对 `req.Body != nil && req.ContentLength != 0` 的 GET/HEAD 旁路，或在文档中明确假设。

### S11 客户端条件请求与 HEAD 更新（可选）

- 客户端带 `If-None-Match`/`If-Modified-Since` 时，当前设计未定义是否由缓存返回 304，还是回源。建议明确：缓存可以评估自己持有且新鲜的 validator；否则转发。
- RFC 9111 §4.3.5 对 HEAD 200 更新/失效 GET 是 SHOULD，不是 MUST；v1 不实现可以接受，但应记录。

### S12 RFC 5861 / RFC 9211（可选）

- 项目用自定义 Grace/Keep/stale-on-error，未解析源站 `stale-while-revalidate`/`stale-if-error`。这不是 MUST；建议后续评估。
- 项目用 `X-Cache`，未实现 RFC 9211 `Cache-Status`。不是 MUST；建议作为可观测性增强。

## 3. 明确正确的部分

- **D42**：`Accept-Encoding` 的解析、q 值、wildcard、identity、`Content-Encoding` 链可接受性，与 RFC 9110 §12.5.3 一致；缺失/空值旁路是项目策略，不是 RFC 要求，文档已区分。
- **Authorization**：RFC 9111 §3.5 允许在 `public`/`must-revalidate`/`s-maxage` 下复用；项目选择一律旁路，比标准更严格，安全。
- **private/no-store**：RFC 9111 §5.2.2.5/§5.2.2.7 要求共享缓存不存储；项目遵守。
- **逐跳头**：RFC 9110 §7.6.1 要求中间件删除 `Connection` 及其点名字段；项目还删除固定 hop-by-hop 字段，安全。
- **状态码**：RFC 9110 §15.1 允许 200/203/204/206/300/301/308/404/405/410/414/501 启发式缓存；项目收窄到 200/203/204，安全。
- **Range/206/101/Trailer/SSE**：旁路，安全。

## 4. 待维护者确认

1. S1/S2 的 Vary 规范化白名单和索引模型是否按本文建议实现。
2. S3 的非安全方法失效是否纳入 v1（RFC MUST；建议纳入）。
3. S8 请求 `no-store` 是否纳入 v1（RFC MUST；建议纳入）。
4. S9 请求 `no-cache`/`max-age` 是否纳入 v1 或 v1.1。
5. S10 GET 带 Body 是否一律旁路。
