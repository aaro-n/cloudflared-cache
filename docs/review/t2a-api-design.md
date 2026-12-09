# T2a API / seam 设计（verified，范围限定）

- 日期：2026-12-08
- 性质：**API 设计提案，不是实现授权。** 不新增 `cache/vary.go`，不修改生产代码/测试/ADR。
- 范围：T2a 纯函数（Vary 解析、维度编码、presence、预算、Hash）。
- 不在范围：候选索引（T2b）、304/持久化（T3a）、Engine 接线（T3b）。
- 前置：本 API 通过验收前，第一组测试保持 `planned`；不得用空实现、Skip 或测试专用假实现绕过。

## 1. 输入数据模型：http.Header 能否表达全部状态

### 1.1 需要的四种请求字段状态

```text
missing              键不存在
present-empty        键存在，值为零字节
present-one-value    键存在，一个非空值
present-multiple     键存在，多个字段行，顺序有语义
```

### 1.2 实际来源核对

| 路径 | 行为 | 证据 |
| --- | --- | --- |
| HTTP/2 入站 | 每个 HPACK 字段调用 `header.Add(canonicalName, value)`；多字段行按到达顺序追加；不合并逗号值 | `.build/2026.3.0/vendor/golang.org/x/net/http2/server.go:2271-2274` |
| HTTP/1 解析（如存在） | `readMIMEHeader` 逐行 `append(vv, value)`；保留行顺序；仅去行首 OWS | `/usr/lib/go-1.24/src/net/textproto/reader.go:541-589` |
| QUIC 入站 | 每个 metadata 条目调用 `req.Header.Add(name, value)`；顺序为 metadata 顺序 | `.build/2026.3.0/connection/quic_connection.go:361-371` |
| Proxy → Engine | `appendTagHeaders` 只追加 `Cf-*` 标签；不改既有头；`roundTrip` 传原始 `*http.Request` | `.build/2026.3.0/proxy/proxy.go:71-76,390-394` |

结论：

- `http.Header` 的 map 查找可以区分 **missing**（键不存在）与 **present-empty**（键存在、`[]string{""}`）。
- 值切片保留字段行边界与顺序，可区分 `["a,b"]` 与 `["a","b"]`。
- **未证实**：Cloudflare Edge 是否在到达 cloudflared 前合并、去重或改写多行头；需要 E-002/E-003 或专门探针。API 只能反映 cloudflared 收到的表示。

### 1.3 API 的输入约定

- 不使用 `Header.Values(name)` 判 presence，因为它不返回 `ok`。
- 使用规范化键的 map 查找：`values, ok := h[textproto.CanonicalMIMEHeaderKey(name)]`。
- 若 `ok && len(values) == 0`，归一为 **present-empty**（count=1，`LP("")`）。
- 值字节按 `http.Header` 原样使用；API 不额外 trim、不改大小写、不排序字段行。

## 2. API 提案

```go
package cache

import "net/http"

type varyOutcome uint8

const (
    varySupported   varyOutcome = iota // names usable
    varyNeverStore                     // a member is exactly "*"
    varyUnsupported                    // invalid non-empty member
)

type variantKey struct {
    hash [32]byte
    size int // variant_size, docs/architecture.md §5.1
}

type bypassReason string

const (
    bypassReasonAEInvalid      bypassReason = "accept_encoding_invalid"
    bypassReasonBudgetExceeded bypassReason = "variant_budget_exceeded"
    bypassReasonNamesInvalid   bypassReason = "variant_names_invalid"
)

func (r bypassReason) Error() string

// parseVaryNames parses response Vary field lines into normalized explicit
// names. The implicit accept-encoding dimension is NOT included.
func parseVaryNames(fieldValues []string) (explicitNames []string, outcome varyOutcome)

// variantKeyFor computes the variant key for the request headers and explicit
// names. It adds the implicit accept-encoding dimension exactly once.
func variantKeyFor(h http.Header, explicitNames []string) (variantKey, error)
```

### 2.1 `parseVaryNames`

输入：`resp.Header.Values("Vary")`（可多行，允许 nil）。

处理：

1. 按顺序遍历字段行；每行按 `,` 分割。
2. 每个成员去 SP/HTAB OWS；空成员忽略。
3. 非空成员必须是合法 ASCII token；否则返回 `varyUnsupported`（整个响应不存储）。
4. 去 OWS 后**完整成员恰好为 `*`** → `varyNeverStore`；`x*a`、`a*b` 是普通字段名。
5. 转小写、去重、排序。
6. 若成员是 `accept-encoding`：从显式集合移除（由隐式维度统一提供）。
7. 返回显式名称（不含 AE）；空列表合法。

失败返回值契约（必须实现为下表，不得返回部分结果）：

| outcome | 返回名称 |
| --- | --- |
| `varySupported` | 完整、规范化、去重、排序后的显式名称；可为空切片 |
| `varyNeverStore` | `nil` |
| `varyUnsupported` | `nil` |

优先级：只要存在非法非空成员 → `varyUnsupported`；否则存在 `*` → `varyNeverStore`；否则 `varySupported`。调用方不得在非 `varySupported` 时使用名称。

### 2.2 `variantKeyFor`

输入：`http.Header` + 显式名称（来自 `parseVaryNames` 或已校验的元数据）。

处理：

1. 严格校验 `explicitNames`：非空、小写 ASCII token、严格升序无重复、不含单独 `*`、不含 `accept-encoding`；任一不满足 → `bypassReasonNamesInvalid`，**不得静默修复**。
2. 不在此处移除或修复 AE；包含 `accept-encoding` 的名称集合视为非法输入。
3. 读取 AE：
   - 键缺失或 `len(values) != 1` → `bypassReasonAEInvalid`（PD-13 多字段不合并）。
   - `parseAcceptEncoding(values)` 失败：若 `errors.Is(err, errAcceptEncodingTooLarge)` → `bypassReasonBudgetExceeded`；其他失败 → `bypassReasonAEInvalid`。
   - 值 = `canonicalAcceptEncoding(ae)`。
4. 完整维度集合 = 排序后的显式名称 + `accept-encoding`。
5. 按 §3 计算预算；超 8192 → `bypassReasonBudgetExceeded`。
6. 按 §3 流式计算 Hash。
7. 返回 `variantKey{hash, size}`。

不修改 `h`，不修改 `explicitNames`，不记录头值。

### 2.3 错误与旁路语义

`bypassReason` 实现 `error` 的方式固定为：

```go
type bypassReason string

func (r bypassReason) Error() string {
    return string(r)
}
```

- 只允许返回预定义常量：`bypassReasonAEInvalid`、`bypassReasonBudgetExceeded`、`bypassReasonNamesInvalid`。
- 不得把头值、字段名、解析片段或位置拼进错误字符串。
- 所有错误都表示**缓存 BYPASS**，不是 HTTP 错误；调用方保持原请求转发。
- `parseVaryNames` 的非 `varySupported` 结果表示**响应不可存储**，不是请求错误。
- 不存在部分成功结果：出错即无 Hash。

### 2.4 超预算时的 size 契约

- 预算累加一旦超过 8192，立即返回 `variantKey{}` + `bypassReasonBudgetExceeded`，**不继续扫描**以取得精确超限长度。
- 错误对象只携带静态 reason，不携带 size。
- 成功时 `variantKey.size` 是精确预算值；`8192` 本身允许。
- 日志在超预算路径只记录 reason；成功路径可记录 `size`。不允许为了日志继续扫描超大输入。

## 3. 预算与 Hash 规则（API 契约）

### 3.1 预算

```text
missing:        L_i = len(lowercase(name)) + 1
present(n_i>0): L_i = len(lowercase(name)) + 1 + Σ_j len(value_ij) + (n_i - 1)
size = Σ L_i
```

- 缺失与 present-empty 都贡献 `len(name) + 1`。
- 行间逗号计入；不创建 join 字符串。
- `size > 8192` → 立即 BYPASS；不继续扫描获取精确超限长度。
- `size` 只在成功路径作为精确预算值返回，只用于预算断言/日志；不用于 Hash。

### 3.2 Hash

```text
LP(x) = uvarint(len(x)) || x
present = 0 (missing) | 1 (present)

dim = LP(lowercase(name)) || present || uvarint(count) || Σ LP(value_i)
variantCanonical = "v1" || uvarint(len(dims)) || Σ dim
hash = SHA-256(variantCanonical)
```

- `missing`：present=0，count=0。
- `present-empty`：present=1，count=1，`LP("")`。
- `present-multiple`：present=1，count=k，按原字段行顺序。
- AE：present=1，count=1，值为 canonical AE。
- 版本前缀 `"v1"` 与 LP 编码仍为候选编码；API 不承诺外部字节格式，只承诺相等/不等语义。

实现分层（T2a，2026-12-08）：预算与 Hash 是**两个阶段**——先用 `variantBudget` 全量累加预算并在超限时立即返回静态旁路原因，全部通过后再用 `walkDimensions` 写 Hash。不得在写 Hash 的同时累计预算。

`http.Header` 出现 `ok && len(values) == 0` 时，必须在两条路径同时归一为 present-empty：预算按 `name=` 计，Hash 按 present=1、count=1、`LP("")` 编码。

## 4. 规则覆盖矩阵

| 已批准规则 | API 机制 |
| --- | --- |
| 缺失 ≠ 显式空 | map `ok` + present 字节 |
| 单行 `a,b` ≠ 两行 `a`、`b` | count + 每行 LP |
| 字段行顺序保留 | 按切片顺序编码，不排序 |
| `Vary: *` 精确成员 | `parseVaryNames` 完整成员比较 |
| `x*a`、`a*b` 合法 | token 校验，不扫描字符 |
| 非法非空成员 → 整个响应不存储 | `varyUnsupported` |
| 空成员忽略 | list rule |
| 显式 AE 与隐式 AE 去重 | `parseVaryNames` 移除，`variantKeyFor` 只加一次 |
| 8192 预算、`>` 才旁路 | 逐维累加，超限错误 |
| 预算不用 join 字符串 | 直接累加 `len(value)` |
| Hash 不复用预算表示 | LP + presence 独立编码 |

## 5. 第一组测试如何映射到 API

| 用例 | API 输入 |
| --- | --- |
| VARY-14 | `http.Header{}` vs `{"Accept-Language": {""}}` |
| VARY-15 | `{"Accept-Language": {"a,b"}}` vs `{"Accept-Language": {"a","b"}}` |
| VARY-16 | `{"Accept-Language": {"a","b"}}` vs `{"Accept-Language": {"b","a"}}` |
| VARY-17 | `parseVaryNames([]string{"*"})` vs `[]string{"x*a","a*b"}` |
| VARY-18 | `parseVaryNames([]string{"a/b"})` vs `[]string{""}` |
| VARY-19 | 显式 names 含 `accept-encoding` + Header AE，只计一次 |
| VARY-20 | `parseVaryNames(nil)` vs `[]string{""}` vs `[]string{"a/b"}` |
| VARY-21 | 名称 `Accept-Language` 小写化；值 `EN` 保留原字节 |
| BUDGET-01..05 | 构造刚好 8192/8193、缺失/空、AE canonical、超限 |
| RES-01..02 | 大值/大 token 的分配与扫描断言（需 benchmark/AllocsPerRun） |

## 6. 需要维护者验收的 API 选择

| # | 选择 | 建议 |
| --- | --- | --- |
| 1 | `parseVaryNames` 返回显式名（不含 AE） | 是；避免重复计数 |
| 2 | 非法成员与 `*` 同时存在时的优先级 | `varyUnsupported` 优先；两者都不存储 |
| 3 | `variantKeyFor` 是否防御性重校验 names | 是；严格校验小写、升序、无重复、不含 `*`/AE，不修复 |
| 4 | 错误类型 | 静态 `bypassReason`；不暴露头值 |
| 5 | `ok && len(values)==0` | 视为 present-empty |
| 6 | 输入用 `http.Header` 还是 `*http.Request` | `http.Header`（纯函数）；Engine 适配 |
| 7 | 是否暴露 `variantKey.size` | 是，用于预算断言与日志；不是 Hash 长度 |
| 8 | 版本前缀/LP 编码是否进入公共契约 | 否；只承诺相等语义 |

## 7. 仍未解决 / 不在本 API

- Base Key 的最终组成（D35 vs architecture §5 的 scheme/port 差异）。
- 候选上限与替换策略（T2b）。
- 304 Vary 变化的原子更新（T3a）。
- 持久化 schema 与重启迁移（T3a）。
- Edge 对多行/空值头的实际转发行为（E-002/E-003）。

本 API 通过验收后，第一组测试才从 `planned` 转为 `written`；生产实现仍需单独批准。

## 8. 实现状态（2026-12-08）

- API 已实现为 T2a 纯函数，临时哨兵已移除。
- 16/16 第一组测试通过；完整 `cache` 包、race、vet、gofmt、决策校验与目录 diff 均通过。
- 状态：`verified`（2026-12-08，第三轮独立只读复审通过；范围限定为 T2a 纯函数与 8 KiB 预算）。
- 候选索引、Base Key、304、持久化、Engine 接线仍未实现；F-103 保持 Open。
