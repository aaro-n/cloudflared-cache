# T3c 实施计划：安全响应头过滤与可缓存响应快照（未编码）

- 日期：2026-12-10
- 状态：`implemented`，独立只读复审完成（`docs/review/t3c-independent-review.md`，无 High）。
- 前置：T3a（`4426bb1`）与 T3b（`df44db5`）已提交；Engine 仍纯透传，无 lookup/store/HIT。
- 范围：仅新增响应头过滤与不可变响应快照的纯函数及单元测试。不接入 `Engine`、不读写磁盘、不实现 MISS/HIT、不进入 T5/T6/T7。

## 1. 授权边界

1. 只实现纯函数与测试；不修改 `engine.go`。
2. 不做磁盘存储、不实现 MISS/HIT、不合并并发、不实现 304/再验证。
3. 不修改 `resp.Header`、`StatusCode`、`Trailer`、`ContentLength` 或 Body。
4. 不读取、不消费、不关闭 Body。
5. 不改变 PD-01、PD-02、PD-12、PD-15、PD-17 的决策状态；不开放 HIT。
6. 快照只收窄、不放宽 T3a/T3b：非候选或 freshness `undecidable` 不得产生可用快照。
7. 不新增生产诊断日志；测试直接断言快照字段。
8. 不修改采样器、上游补丁、`cachecontrol.go`、`response_admission.go`、`freshness.go` 的既有语义。

## 2. 权威输入

| 来源 | 结论 |
| --- | --- |
| RFC 9110 §7.6.1 | `Connection` 点名的字段、固定 hop-by-hop 字段必须在转发前移除；`Connection` 自身也移除。 |
| RFC 9111 §3.1 | 存储时保留全部已接收头（含未识别端到端字段），例外：hop-by-hop、`Connection` 点名字段、代理专属字段、qualified `no-cache`/`private` 字段。Trailer 不得与 Header 合并。 |
| RFC 9111 §5.1 / F-036 | 无验证 HIT 必须重新生成 `Age`，不得回放存储的 `Age`。 |
| RFC 9110 §8.6 / F-035 | 204 不得携带 `Content-Length`/`Transfer-Encoding`，无 Body。 |
| F-033 / F-034 | 存储/回放头与 `Content-Length` 分离；回放时按实际 Body 字节数设置 CL。 |
| F-039 / F-040 | 代理专属字段（`Proxy-Authenticate`、`Proxy-Authorization`、`Proxy-Authentication-Info`）不得存储；补 `Proxy-Connection`；动态 `Connection` 点名字段始终过滤；未知端到端头保留。 |
| T3a | `responseDecision` 已给出 `candidate()`、`revalidate`、`trailerPending`、`cacheControl`；`Set-Cookie`、`Content-Encoding`、`Trailer`、`Vary: *` 等已拒绝或判 `undecidable`。**注意：已提交的 T3a 将任何非 nil `resp.Trailer`（含空 map）视为 present；T3c 按本轮确认的“实际条目才算 present”规则实现，本轮不修改 T3a。** |
| T3b | `freshnessDecision` 已给出 `state`、`dateMissing`、`ageSeconds`、`revalidate`、`staleAllowed`、`immutable`；T3c 原样携带，不重算。 |
| Go `net/http` | `http.Response` 的 `TransferEncoding`、`Trailer`、`Uncompressed` 是独立字段，可能不体现在 `Header` map 中；不能只过滤 `Header`。 |
| D42b / PD-02 | 编码表示契约未最终支持；快照不得通过删除/忽略 `Content-Encoding` 变相支持编码响应。 |
| D12 / PD-12 | `Set-Cookie` 与 `private` 的安全策略不变；快照不得清洗禁用字段后继续存储。 |

## 3. 字段策略（必须冻结）

| 类别 | 字段 | 处理 |
| --- | --- | --- |
| 固定 hop-by-hop | `Connection`、`Keep-Alive`、`Proxy-Connection`、`Transfer-Encoding`、`TE`、`Trailer`、`Upgrade` | 从快照删除 |
| 代理专属 | `Proxy-Authenticate`、`Proxy-Authorization`、`Proxy-Authentication-Info` | 删除；不落盘、不回放 |
| 动态 hop-by-hop | `Connection`/`Proxy-Connection` 点名的字段 | 删除；若点名受保护语义字段则拒绝快照 |
| 重新生成 | `Age` | 从快照删除；T6 用 `freshness.ageSeconds` 重新生成 |
| 帧长度 | `Content-Length` | 从快照头删除；`bodyLength` 单独存元数据，T6 按实际 Body 设置；与 `resp.ContentLength` 不一致则拒绝 |
| 帧格式 | `resp.TransferEncoding`、`Transfer-Encoding` 头、CL/TE 组合、HTTP 版本 | 见 §7；非空 TE、无效协议/字段组合 → `undecidable` |
| 禁止存储（T3a 已判） | `Set-Cookie` | 任何存在即 `notAdmissible`；**不得删除后继续** |
| 编码未决 | `Content-Encoding` | 任何存在（含空值）即 `undecidable`；**不得删除后继续** |
| Trailer 声明 | `Trailer` 头 | 存在即 `notAdmissible` |
| Trailer 实际条目 | `len(resp.Trailer) > 0` | `notAdmissible` |
| Trailer 待确认 | HTTP/2，无 `Trailer` 声明且无实际条目 | `snapshotReady` 且 `trailerPending=true`；T5 在 EOF 复查 |
| Trailer 未知 | 其他协议或无法确认 | `undecidable` |
| 缓存语义 | `Cache-Control`、`Vary`、`Expires`、`Date` | 原样保留；Date 缺失只置 `dateMissing` |
| 验证器 | `ETag`、`Last-Modified` | 原样保留，供 T7 使用 |
| 表示 | `Content-Type` | 原样保留 |
| 其他/未知端到端 | 除上述外的字段（含 `Content-Location`、`Server`、`Via`、`Alt-Svc`、CSP、`X-*`） | 保留（RFC 9111 §3.1） |

受保护语义字段（若被 `Connection`/`Proxy-Connection` 点名则拒绝快照）：

- `Cache-Control`
- `Vary`
- `Date`
- `Expires`
- `ETag`
- `Last-Modified`
- `Content-Type`
- `Content-Location`

理由：这些字段已参与 T3a/T3b 判定或后续 304 合并/回放；动态删除会让存储对象与已做出的安全/新鲜度结论不一致。

## 4. 接口设计（计划）

```go
// 零值为 snapshotUndecidable，未构造完整结果 fail-closed。
type snapshotState uint8
const (
    snapshotUndecidable snapshotState = iota
    snapshotNotAdmissible
    snapshotReady
)

type snapshotReason string
// ready / invalid_input / admission_not_candidate / freshness_undecidable /
// status_not_snapshotable / set_cookie / content_encoding / uncompressed /
// trailer_declared / trailer_present / trailer_unknown /
// protocol_unknown / transfer_encoding / protocol_header /
// content_length_204 / content_length_unknown /
// content_length_invalid / content_length_mismatch /
// body_missing / connection_invalid / semantic_field_removed

type responseSnapshot struct {
    state  snapshotState
    reason snapshotReason

    statusCode int
    header     http.Header // deep copy; filtered; treated as read-only
    bodyLength int64

    // From T3a: HTTP/2 may expose trailers only at EOF. T5 must re-check.
    trailerPending bool

    // From T3b: carries freshness state, dateMissing, ageSeconds, revalidate,
    // staleAllowed, immutable. T3c never recomputes them.
    freshness freshnessDecision
}

func buildResponseSnapshot(
    admission responseDecision,
    freshness freshnessDecision,
    resp *http.Response,
) responseSnapshot

// returns (filtered, reason, ok); ok=false means no snapshot.
func filterResponseHeaders(src http.Header) (http.Header, snapshotReason, bool)
```

设计约束：

- 只读 `resp.Header`、`resp.StatusCode`、`resp.ContentLength`、`resp.Trailer`、`resp.Uncompressed`；不读 `resp.Body`。
- 不重新解析 Cache-Control，不重新计算 freshness；只消费 T3a/T3b 结果。
- 不改变 `admission`/`freshness`（按值传入）。
- 不计算变体 Key；T2b 的 `variantDecision` 仍由调用方保存。
- 不生成/补写 `Date`；`dateMissing` 交给 T3c 之后的阶段（PD-17 未 Accepted）。
- `header` 是 `http.Header.Clone()` 或等价深拷贝；调用方必须只读。

## 5. 过滤算法

1. `filtered := src.Clone()`；`src == nil` 时返回空 Header。
2. 遍历 `Connection` 与 `Proxy-Connection` 的每个字段行：
   - 按逗号切分，`trimOWS`；
   - 空成员忽略（允许尾逗号/空元素）；
   - 非空成员必须是合法 token（复用 `isTChar`）；否则 `connection_invalid`，不产生快照；
   - 合法成员用 `http.CanonicalHeaderKey` 记录。
3. 删除固定 hop-by-hop 与代理专属集合。
4. 删除动态点名集合。
5. 删除 `Age` 与 `Content-Length`。
6. 检查受保护语义字段：源响应存在、但过滤后不存在 → `semantic_field_removed`，不产生快照。
7. 返回过滤后的深拷贝。

注意：

- `Connection`/`Proxy-Connection` 自身也删除。
- 先做安全判定（Set-Cookie、Content-Encoding、Uncompressed、Trailer、CL、状态码），再过滤；禁止“先删除禁用字段再判定”。
- 固定集合使用 canonical 名称：`Te`、`Proxy-Authentication-Info` 等。
- 未知端到端字段不得用白名单过滤掉。

## 6. 快照构建顺序

1. `resp == nil` → `undecidable/invalid_input`。
2. `!admission.candidate()` → `notAdmissible/admission_not_candidate`（HEAD 也在此路径）。
3. `freshness.state == freshnessUndecidable` → `undecidable/freshness_undecidable`（不存储无法判断新鲜度的对象）。
4. 状态码仅 200/203/204；否则 `notAdmissible/status_not_snapshotable`。
5. **帧格式校验**（不依赖 Header 过滤）：
   - `resp.ProtoMajor` 必须是 1、2 或 3；否则 `undecidable/protocol_unknown`。
   - `len(resp.TransferEncoding) > 0` 或存在 `Transfer-Encoding` 头 → `undecidable/transfer_encoding`（即使 Header 稍后会被删除）。
   - HTTP/2 或 HTTP/3 存在 `Connection`/`Keep-Alive`/`Proxy-Connection`/`Upgrade` 头 → `undecidable/protocol_header`。
   - `Content-Length` 头：多个不同值或非数字 → `undecidable/content_length_invalid`；与 `resp.ContentLength`（当后者 `>= 0`）不一致 → `undecidable/content_length_mismatch`。
6. `Set-Cookie` 任一存在 → `notAdmissible/set_cookie`（在过滤前）。
7. `Content-Encoding` 任一存在（含空）→ `undecidable/content_encoding`（在过滤前）。
8. `resp.Uncompressed == true` → `undecidable/uncompressed`（在过滤前）。
9. Trailer（按本轮修订）：
   - `Trailer` 头存在 → `notAdmissible/trailer_declared`。
   - `len(resp.Trailer) > 0` → `notAdmissible/trailer_present`。
   - HTTP/2 且无声明、无实际条目 → `snapshotReady` 候选，`trailerPending=true`。
   - HTTP/1.1 非 chunked、无声明、无实际条目 → 视为无 Trailer。
   - 其他协议或无法确认 → `undecidable/trailer_unknown`。
10. `ContentLength`：
    - 204：必须为 0，`bodyLength=0`；否则 `notAdmissible/content_length_204`。
    - 200/203：必须 `>= 0`，`bodyLength=resp.ContentLength`；否则 `undecidable/content_length_unknown`。
11. 200/203 且 `resp.Body == nil` → `undecidable/body_missing`（不读取）。
12. `filterResponseHeaders(resp.Header)`；失败按原因返回。
13. 返回 `snapshotReady`，携带最终 `trailerPending` 与 `freshness`。

`snapshotReady` 的含义：

- 只是 T5 的写入候选，不是最终写盘许可。
- `trailerPending=true` 时，T5 必须在 Body EOF 后复查 Trailer；发现 Trailer 则放弃提交。
- `freshness.state==freshnessStale` 允许快照（供 T7 再验证），但不可直接 HIT。
- `freshness.revalidate=true`（`no-cache`）允许快照，但每次复用前必须验证。

## 7. 204 / HEAD / Uncompressed / 帧格式 / Trailer / Content-Length

### 7.1 204

- 无 Body；从快照头删除 `Content-Length`/`Transfer-Encoding`；`bodyLength=0`。其他端到端头保留。
- 若源响应带 `Content-Length`，其解析值必须为 0，且与 `resp.ContentLength` 一致；否则拒绝。
- T6 回放时不得设置 CL/TE（F-035）。

### 7.2 HEAD

- T3a 已判 `notAdmissible/head_request`；T3c 只接受 `candidate()`，因此 HEAD 不可能产生快照。测试用非候选 admission 断言。

### 7.3 Uncompressed

- Go Transport 透明解压后会置 `resp.Uncompressed=true` 并可能移除 `Content-Encoding`/`Content-Length`。T3c 必须拒绝，避免把“已解码但表示未知”的 Body 当作可共享缓存对象。
- 该拒绝是 D42b/PD-02 未决期间的 fail-closed 措施，不改变决策状态。

### 7.4 帧格式（不能只看 Header map）

`http.Response` 的 `TransferEncoding` 是独立字段；传输层可能已把它从普通 Header 中移除。T3c 必须在过滤前检查：

| 检查 | 结果 |
| --- | --- |
| `resp.ProtoMajor` 不是 1/2/3 | `undecidable/protocol_unknown` |
| `len(resp.TransferEncoding) > 0` | `undecidable/transfer_encoding` |
| 存在 `Transfer-Encoding` 头（即使 `resp.TransferEncoding` 为空） | `undecidable/transfer_encoding` |
| HTTP/2 或 HTTP/3 存在 `Connection`/`Keep-Alive`/`Proxy-Connection`/`Upgrade` 头 | `undecidable/protocol_header` |
| `Content-Length` 头多个不同值或非数字 | `undecidable/content_length_invalid` |
| `Content-Length` 头与 `resp.ContentLength`（当后者 `>= 0`）不一致 | `undecidable/content_length_mismatch` |

- HTTP/1.1 的 `Connection`/`Proxy-Connection`/`Keep-Alive`/`Upgrade` 合法，但仍会被过滤。
- HTTP/2/3 的连接专属头属于协议违规，不能通过过滤“修好”后继续存储。
- HTTP/3 的 Trailer 确认策略本轮不开放，按 `undecidable/trailer_unknown` 保守处理。

### 7.5 Trailer（区分声明、实际条目、待确认、未知）

| 状态 | T3c 处理 |
| --- | --- |
| 存在 `Trailer` 声明头 | `notAdmissible/trailer_declared` |
| `len(resp.Trailer) > 0`（实际条目） | `notAdmissible/trailer_present` |
| HTTP/2，无声明、无实际条目（`nil` 或空 map） | `snapshotReady` 候选，`trailerPending=true` |
| HTTP/1.1 非 chunked，无声明、无实际条目 | 视为无 Trailer，`trailerPending=false` |
| 其他协议或无法确认（含 HTTP/1.1 chunked、HTTP/3） | `undecidable/trailer_unknown` |

- **不以 `resp.Trailer != nil` 作为存在依据**；只有实际条目才算 present。
- 空 non-nil map 在 HTTP/2 上视为“可能还有 Trailer”，但必须由 T5 在 Body EOF 后复查。
- T3a 当前把任何非 nil `resp.Trailer` 视为 present，因此正常流水线中空 non-nil map 已在 T3a 被拒绝；T3c 的新规则是防御性/未来对齐语义，本轮不改 T3a。
- T5 必须在 Body EOF 后再次检查；未完成检查前绝不能提交缓存对象。

### 7.6 Content-Length

- 快照不从 Header 信任 CL；`bodyLength` 来自 `resp.ContentLength`（T3a 已检查范围）。
- T5 在 EOF 时校验实际字节数，T6 回放时按实际 Body 设置 CL。
- 快照头中的 `Content-Length` 一律删除，避免 304 合并或回放时复用过期值。

## 8. 不可变性与非放宽

- `header` 必须是深拷贝；修改快照不得影响 `resp.Header`，修改 `resp.Header` 也不得影响快照。
- 不读/不关/不替换 Body；不修改 `resp.StatusCode`、`ContentLength`、`Trailer`、`Uncompressed`。
- `snapshotReady` 必须同时满足：`admission.candidate()`、`freshness.state != undecidable`、所有安全字段检查通过。
- 非候选、freshness undecidable、Set-Cookie、CE、Uncompressed、Trailer、非法 Connection 等一律不产生可用快照；不得返回部分 header。
- 快照不包含 `Set-Cookie`、`Content-Encoding`、`Age`、`Content-Length`、`Trailer`、连接级/代理专属字段。
- 快照不改变 T3a/T3b 的 reason/状态；调用方应从 admission/freshness 读取原始判定。

## 9. 文件变更清单

实现阶段允许新增：

- `cache/response_headers.go`：固定/动态 hop-by-hop 过滤、连接 token 解析、受保护字段检查。
- `cache/response_snapshot.go`：`responseSnapshot`、`buildResponseSnapshot`、状态/原因。
- `cache/response_headers_test.go`、`cache/response_snapshot_test.go`。

明确不改：

- `cache/engine.go`、`cache/response_admission.go`、`cache/freshness.go`、`cache/cachecontrol.go`、采样器、`patches/`、上游文件。
- 不新增配置字段、依赖、日志或预算常量。

实现完成后更新：

- `docs/review/t3c-implementation-plan.md`（结果/复审）
- `docs/review/t3c-independent-review.md`
- `docs/implementation-plan.md`（T3c 小节、就绪度表）
- `docs/testing.md`（§3.17）
- `docs/architecture.md` §6.2/§7（快照、字段策略、Uncompressed 门）
- `docs/README.md`、`cache/README.md`、`docs/review/README.md`

## 10. 测试矩阵

### 10.1 固定 hop-by-hop 与代理专属

| 用例 | 断言 |
| --- | --- |
| `Connection`、`Keep-Alive`、`Proxy-Connection`、`Transfer-Encoding`、`TE`、`Trailer`、`Upgrade` | 快照中全部不存在 |
| `Proxy-Authenticate`、`Proxy-Authorization`、`Proxy-Authentication-Info` | 快照中不存在 |
| 这些字段与其他可缓存响应共存 | 其他字段保留，快照仍 ready |

### 10.2 动态 `Connection` / `Proxy-Connection`

| 用例 | 断言 |
| --- | --- |
| `Connection: X-Foo` + `X-Foo` | `X-Foo` 被删除 |
| 多个 `Connection` 字段行、逗号列表、大小写混合、OWS | 逐值删除 |
| `Proxy-Connection: X-Bar` + `X-Bar` | `X-Bar` 被删除 |
| `Connection: close` | 不误删无关字段 |
| 非法 token（含分隔符/空非法成员） | `connection_invalid`，无快照 |
| `Connection: Cache-Control` 且存在 `Cache-Control` | `semantic_field_removed`，无快照 |
| `Connection: Vary`/`Date`/`Expires`/`ETag`/`Last-Modified`/`Content-Type`/`Content-Location` | 同上；不得静默删除 |
| `Connection: Content-Length`/`Age` | 允许（这两项本来就由 T3c 删除/重建） |

### 10.3 端到端保留

| 用例 | 断言 |
| --- | --- |
| `Cache-Control`、`Vary`、`Date`、`Expires`、`ETag`、`Last-Modified`、`Content-Type`、`Content-Location` | 原样保留 |
| 未知字段 `X-Custom`、`Server`、`Via`、`Alt-Svc`、CSP | 保留 |
| 多字段行/重复值 | 顺序与值保留 |

### 10.4 安全门（过滤前）

| 用例 | 断言 |
| --- | --- |
| `Set-Cookie` 非空/空值 | `notAdmissible/set_cookie`；即使 `Connection: Set-Cookie` 也不得删除后继续 |
| `Content-Encoding: gzip`/`identity`/空值 | `undecidable/content_encoding`；即使 `Connection: Content-Encoding` 也不得删除后继续 |
| `resp.Uncompressed=true` | `undecidable/uncompressed` |
| `Trailer` 头存在 | `notAdmissible/trailer_declared` |
| `resp.Trailer` 有实际条目 | `notAdmissible/trailer_present` |
| `resp.Trailer` 空 non-nil + HTTP/2、无声明 | `ready` 且 `trailerPending=true` |
| `resp.Trailer` 空 non-nil + HTTP/1.1 非 chunked、无声明 | `ready` 且 `trailerPending=false` |
| HTTP/1.1 chunked（`resp.TransferEncoding` 非空） | `undecidable/transfer_encoding`（帧格式门先命中） |
| HTTP/3 或其他无法确认协议 | `undecidable/trailer_unknown` |

### 10.5 帧格式（`resp.TransferEncoding` 与协议/字段组合）

| 用例 | 断言 |
| --- | --- |
| `resp.TransferEncoding = ["chunked"]` | `undecidable/transfer_encoding` |
| 仅 `Transfer-Encoding` 头、`resp.TransferEncoding` 为空 | `undecidable/transfer_encoding` |
| HTTP/2 + `Connection`/`Keep-Alive`/`Proxy-Connection`/`Upgrade` 头 | `undecidable/protocol_header` |
| HTTP/1.1 + 上述连接头 | 仍可 ready；字段被过滤 |
| `resp.ProtoMajor = 0` | `undecidable/protocol_unknown` |
| `Content-Length` 头非数字/多个不同值 | `undecidable/content_length_invalid` |
| `Content-Length` 头与 `resp.ContentLength` 不一致 | `undecidable/content_length_mismatch` |
| `Content-Length` 头与 `resp.ContentLength` 一致 | `ready`；头被删除，`bodyLength` 保留 |

### 10.6 状态、长度、Body

| 用例 | 断言 |
| --- | --- |
| 200/203 CL>=0、Body 非 nil | `ready`；`bodyLength=CL` |
| 200/203 CL=-1/<-1 | `undecidable/content_length_unknown` |
| 200/203 Body nil | `undecidable/body_missing` |
| 204 CL=0 | `ready`；`bodyLength=0`；无 CL/TE |
| 204 CL!=0 | `notAdmissible/content_length_204` |
| 206/3xx/4xx/5xx/101 | `notAdmissible/status_not_snapshotable` |
| HEAD（非候选 admission） | `notAdmissible/admission_not_candidate` |

### 10.7 与 T3a/T3b 组合

| 用例 | 断言 |
| --- | --- |
| 非候选 admission + 合法响应头 | 不产生快照 |
| freshness `undecidable` | 不产生快照 |
| freshness `fresh` + `revalidate` | `ready`，携带 `revalidate` |
| freshness `stale` | `ready`，携带 `stale`/`staleAllowed` |
| `dateMissing`/`ageSeconds` | 原样携带，不从 Header 重新推导 |

### 10.8 不可变性

| 用例 | 断言 |
| --- | --- |
| 调用前后 `resp.Header` | 深度相等 |
| 修改快照 Header | 源 `resp.Header` 不变 |
| 修改源 `resp.Header` | 快照不变 |
| Body | 未读、未关、引用不变 |
| `resp.StatusCode`/`ContentLength`/`Trailer`/`Uncompressed` | 不变 |
| `admission`/`freshness` | 逐字段不变 |
| 并发只读快照 | `-race` 通过 |

## 11. 风险

| 风险 | 处理 |
| --- | --- |
| `Uncompressed` 响应被误缓存为原始表示 | 显式 `uncompressed` 门；PD-02 未决期间 fail-closed |
| 通过删除 `Set-Cookie`/CE 让响应“变干净” | 过滤前判定；禁止清洗后继续 |
| 动态 `Connection` 删除缓存语义字段 | 受保护字段检查 → `semantic_field_removed` |
| 非法 `Connection` token 导致漏删 | `connection_invalid`，不产生快照 |
| 只过滤 Header 而遗漏 `resp.TransferEncoding` | 帧格式门显式检查 `resp.TransferEncoding` 与 `Transfer-Encoding` 头；非空即拒绝 |
| HTTP/2/3 出现连接专属头 | `protocol_header`，不通过过滤“修好” |
| 204/HEAD 回放错误 | 204 去 CL/TE、BodyLength=0；HEAD 不产生快照 |
| `Content-Length` 与 Body 不一致 | 快照只存 `bodyLength`；T5 EOF 校验；T6 按实际字节设置 |
| Age 被回放 | 快照删除 Age；T6 重新生成 |
| 以 `resp.Trailer != nil` 误判存在 | 只有 `len(resp.Trailer) > 0` 才算 present；空 non-nil 在 HTTP/2 为 pending，HTTP/1.1 非 chunked 视为无 |
| Trailer 在 EOF 后才出现 | 携带 `trailerPending`；T5 EOF 复查；T3c 不确认 |
| Date 缺失被静默忽略 | 保留 `dateMissing`；PD-17 未决期间不自行补写 |
| 快照被调用方修改 | 深拷贝；调用方只读契约；测试断言独立 |
| 未来 304 合并重新引入 hop-by-hop | T7 在合并后再次过滤；T3c 文档写明 |
| qualified `no-cache="field"` 的字段级剥离未实现 | T3a 将其当作 unqualified（每次验证）；字段只在验证成功后回放；RFC 9111 §3.1 字段级剥离留待后续决策 |

## 12. 独立只读审查标准

审查者必须只读，并逐项确认：

1. **安全门顺序**：Set-Cookie/CE/Uncompressed/Trailer 在过滤前判定，无法通过删除字段绕过。
2. **字段策略**：固定/代理/动态 hop-by-hop 全删；未知端到端保留；受保护语义字段不被动态删除。
3. **动态 token**：多行/逗号/大小写/OWS/非法 token 处理正确；`Proxy-Connection` 同名处理。
4. **帧格式**：检查 `resp.TransferEncoding`、`Transfer-Encoding` 头、CL/TE 组合与 HTTP 版本/连接头；不能只看 Header map。
5. **204/HEAD/CL**：204 无 CL/TE/Body；HEAD 无快照；CL 只作为 bodyLength 元数据；CL 头与 `resp.ContentLength` 一致。
6. **Trailer**：只有实际条目才算 present；空 non-nil + HTTP/2 为 pending；不把 `resp.Trailer == nil` 当 EOF 确认；pending 标志保留。
7. **T3a/T3b 组合**：非候选/freshness undecidable 不产生快照；不得放宽或重算；stale 不因快照变 fresh。
8. **不可变性**：深拷贝、Body 不读不关、源对象与 admission/freshness 不变。
9. **无副作用**：无 Engine/存储接线、无生产日志、无新依赖/配置/预算。
10. **测试质量**：覆盖 10.1–10.8；无因错误原因通过的断言；`-race` 通过。
11. **状态保持**：PD-01/02/12/15/17 未改；F-103 Open；HIT 关闭。
12. **门禁**：`./scripts/verify.sh 2026.12.0`、`-race`、`vet`、覆盖率 >70%、文件规模、补丁边界、decisioncheck。

## 13. 实施记录

1. 先写 `cache/response_headers_test.go` 与 `cache/response_snapshot_test.go` 的失败测试，确认编译失败。
2. 实现 `cache/response_headers.go`（过滤、token、受保护字段）与 `cache/response_snapshot.go`（状态机与不可变快照）。
3. `go test ./cache/...`、`-race`、`vet`、覆盖率通过（86.9%）。
4. `./scripts/verify.sh 2026.12.0` 通过。
5. 独立只读审查无 High；两项 Medium 已补测；Low 已修复/记录。
6. 更新文档；单独提交 T3c，不进入 T3d/T5。

## 14. 完成定义

- 纯函数与测试通过，覆盖率 >70%。
- 完整门禁通过。
- 独立审查无 High；Medium 已修复或记录。
- 文档更新，明确未完成项与遗留（PD-02/PD-17/Uncompressed/Date 补写/Trailer EOF 复查）。
- 不产生 HIT/lookup/store；不修改 `engine.go`；无生产日志。
