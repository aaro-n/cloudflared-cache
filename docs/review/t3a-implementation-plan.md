# T3a 实施计划与结果：响应准入纯函数

- 日期：2026-12-10
- 性质：**scoped implementation authorization**。仅授权 T3a 响应准入纯函数；不授权 T3b/T3c/T3d、缓存读写、lookup、store、HIT/MISS 或重新验证。
- 状态：`implemented` + 独立只读复审完成（`docs/review/t3a-independent-review.md`，无 High）。

## 1. 范围

实现：

- 状态码、Set-Cookie、Cache-Control、Vary、Content-Encoding、Content-Length、Content-Type、Trailer、HEAD 的响应准入判定。
- `no-cache` 与 `no-store` 分离：前者允许存储但必须在使用前验证。
- `private`（含 qualified）整条不可存储；`public` 不能覆盖 `private`/`no-store`。
- 复用 T2b/T2a 的 `parseVaryNames`、`classifyContentType`、`observeTrailer`；不重复实现这些算法。
- 三态：`admissible` / `notAdmissible` / `undecidable`；枚举零值为 `undecidable`，未构造完整的决定 fail closed。
- 纯函数只读 Header 和状态，不读取/关闭/替换 Body。
- `MaxObjectSize <= 0` 对包括 204 在内的所有响应返回 `undecidable`，与 `evaluateCandidate` 的配置语义一致。

不做：

- Freshness Lifetime、Age、Date、Expires（T3b）
- 响应头过滤与 cacheable snapshot（T3c）
- Engine 接线（T3d）
- 存储、HIT/MISS、singleflight、304、stale
- 生产诊断日志

## 2. 已确认的 T3a 安全边界

| 项 | 决定 |
| --- | --- |
| CE | 无 `Content-Encoding` 可继续；Header 存在但为空 → `undecidable`；任何非空值（identity/gzip/br/deflate/zstd/多行/链）→ `undecidable`。PD-02 仍 proposed。 |
| Trailer | `Trailer` 头存在或 `resp.Trailer` 非空 → 不可存储；HTTP/2 且 `resp.Trailer == nil` → 候选但 `trailerPending=true`；其他协议无法确认 → `undecidable`。T5 必须在 EOF 后复查。 |
| Cache-Control | 合法未知 directive 忽略；语法错误、已知 directive 非法参数、重复冲突 delta-seconds → `undecidable`。 |
| `private` | 任何 `private`（含 `private="f"`）整条不可存储；PD-12 仍 proposed。 |
| `no-cache` | 可存储，但 `revalidate=true`，每次使用前必须验证。 |
| `public`/`s-maxage` | 不能覆盖 `no-store`/`private`；freshness 归 T3b。 |

## 3. 接口

```go
type responseAdmission uint8 // admissible | notAdmissible | undecidable

type responseDecision struct {
    admission      responseAdmission
    reason         responseReason
    revalidate     bool
    trailerPending bool
    cacheControl   cacheControlPolicy
    varyNames      []string
}

func evaluateResponseAdmission(
    req *http.Request,
    reqDecision requestDecision,
    resp *http.Response,
    cfg responseAdmissionConfig,
) responseDecision
```

- `reqDecision.eligible` 是必要条件；bypass 请求直接 `notAdmissible`。
- `req.Method == HEAD` 不写。
- 任何不确定输入返回 `undecidable`，不得返回部分可用结果。
- `candidate()` 仅表示 `admission == admissible`；`trailerPending` 仍必须由 T5 复查。
- `cacheControl` 保留 T3b 所需字段；T3a 不计算 freshness。

## 4. Cache-Control 解析

扩展 `splitCacheControlDirectives` 保留 directive 的 value/quoted 信息；新增 `parseCacheControlPolicy`：

- 支持多字段行、quoted-string、引号内逗号、转义引号、空 list 元素。
- 已知 directive：`no-store`、`no-cache`、`private`、`public`、`max-age`、`s-maxage`、`must-revalidate`、`proxy-revalidate`、`immutable`。
- `max-age`/`s-maxage` 只接受非负 delta-seconds；重复且值冲突 → 错误。
- `no-cache`/`private` 的字段名列表必须是 quoted-string；`no-store`/`public`/validator/immutable 不接受参数。
- 未知但语法合法的 directive 忽略。
- 原 `parseCacheControl` 行为保持不变，采样器不受影响。

## 5. Trailer 语义

- `Trailer` 头存在 → `notAdmissible`。
- `resp.Trailer` 非空 → `notAdmissible`。
- `resp.Trailer != nil`（含空 map）→ `notAdmissible`（保守；不把非 nil 当不存在）。
- HTTP/2 且 `resp.Trailer == nil` → `admissible`，`trailerPending=true`。
- HTTP/1.1 非 chunked 且无 `Trailer` 头 → `admissible`，无 pending。
- HTTP/1.1 chunked 或其他协议无法确认 → `undecidable`。
- T5 在 Body EOF 后必须再次检查；T3a 候选资格不是最终写入许可。

## 5.1 复审处置

- Medium：修复零值 fail-open、204 绕过配置校验。
- Low：补齐无效配置、CE 纯空白/混合、空 Trailer 头、HTTP/2 非 nil 空 Trailer、跨字段行冲突、未知 directive + private、`public`+`no-store` 用例；扩展不可变性断言。
- 接受并记录：reason 优先级、quoted-string/BWS 宽松度；Header 过滤与 `resp.Uncompressed`/204 回放剥离转交 T3c/T5/T6。

## 6. 测试

新增/扩展：

- `cache/response_admission_test.go`
  - 状态 200/203/204 与 206/3xx/4xx/5xx/101
  - Set-Cookie（含空值）
  - `no-store`/`private`/qualified private/`public`/`public+private`
  - `no-cache`/qualified no-cache/stores+revalidate
  - `max-age`/`s-maxage`/validators/unknown directive
  - 多字段行、quoted comma、escaped quote、unterminated quote、空 directive、冲突重复
  - Vary `*`/非法/names
  - CE 缺失/空/identity/gzip/多行
  - CL 未知/非法/超限/204
  - SSE/非法/多个 Content-Type
  - Trailer 声明/非空/空 non-nil/HTTP2 pending/HTTP1 chunked/other
  - HEAD、bypass 请求、nil 输入
  - 响应对象和 Body 不被修改/消费
- `cache/cachecontrol_test.go`
  - `parseCacheControlPolicy` 表驱动测试
  - 保持原 `parseCacheControl` 测试通过

## 7. 状态与遗留

- PD-01 仍 `proposed`。
- PD-02 仍 `proposed`：任何 CE 当前 `undecidable`。
- PD-12 仍 `proposed`：采用保守 any-private no-store。
- PD-15 仍 `pending-evidence`；T3a 不改变 XFP，不开放 HIT。
- F-103 仍 Open；T3a 继续调用 `parseVaryNames`，未新增预算。
- T3b/T3c/T3d、存储、HIT/MISS 未实现。
- 无生产诊断日志。
