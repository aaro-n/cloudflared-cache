# T2a 第一组测试物化阻塞报告

- 日期：2026-12-08
- 范围：T2a 第一组（presence、字段行边界、`Vary: *` 成员判定、非法 Vary、AE 去重、完整预算、Hash 编码分离）。
- 结论：**当前文件白名单无法产出可编译且真实调用生产接口的失败测试。** 需要批准一个最小 T2a seam，或明确改为仅登记测试规格。

## 1. 冲突

维护者批准 T2a 失败测试准备，但文件范围：

- 允许：`docs/review/t2-key-design.md`、`docs/review/decision-test-cases.md`、必要的测试文件、状态记录。
- 不允许：`cache/` 生产代码。

第一组测试必须调用尚不存在的 T2a 函数（Vary 解析、维度编码、预算/Key）。Go 测试引用未定义符号会编译失败，导致：

- 不能产出「可编译、调用生产接口、因行为未实现而失败」的红灯；
- 若把返回/断言放宽到能编译，会变成测试本地假实现或空断言，违反项目红灯规则。

## 2. 不可接受的替代方案

| 方案 | 为什么不可接受 |
| --- | --- |
| 在 `*_test.go` 中本地声明实现 | 测试测的是测试代码，不是生产接口 |
| `t.Skip` 或空断言 | 伪造红灯，已被项目规则禁止 |
| 先写文档规格，不写 Go 测试 | 可行，但这不满足「物化失败测试」，需要维护者明确选择 |
| 修改 `cache/` 生产代码 | 超出本轮白名单 |

## 3. 建议的最小 seam（仅声明，无行为）

与 P1 的处理一致：只增加最小生产接口，不实现行为，不使用 `panic`。

```go
package cache

// varyOutcome classifies response Vary parsing.
type varyOutcome int

const (
	varySupported varyOutcome = iota // names are usable
	varyNeverStore                   // Vary contains a "*" member
	varyUnsupported                  // invalid member / unsafe input
)

// variantKey is the pure result used by T2 callers.
type variantKey struct {
	hash [32]byte
	size int // variant_size, per docs/architecture.md §5.1
}

// parseVaryNames parses response Vary field lines.
func parseVaryNames(fieldValues []string) (names []string, outcome varyOutcome)

// variantKeyFor computes the variant key for the given request headers.
// Absence of a header is distinct from a present empty value.
func variantKeyFor(headers map[string][]string, names []string) (variantKey, error)
```

说明：

- `map[string][]string` 让测试能表达「缺失」与「present-empty」：键不存在 = missing；`[]string{""}` = present-empty。
- 生产适配器后续可以用 `http.Header` 直接传入（`http.Header` 底层就是 `map[string][]string`）。
- `size` 仅用于预算边界断言；不代表 Hash 编码长度。
- 该 seam 不包含候选索引、304、持久化；只服务第一组纯函数测试。
- 行为实现仍属于 T2a 后续步骤；本轮只加声明与失败测试。

## 4. 维护者裁决（2026-12-08）

**选择方案 2：仅登记规格，不新增声明式 seam。**

- 不批准新增 `cache/vary.go`，也不批准空实现/占位实现。
- 第一组测试保持 `planned`，不标 `written`。
- 先完成 `t2a-api-design.md` 的 API 设计验收，再物化可编译、调用真实生产接口的失败测试。
- 生产实现仍需另行批准。

原两个选项仅保留为历史记录：

1. 声明式 seam：新增 `cache/vary.go` 仅放声明，测试可编译并真实红灯。
2. 仅登记规格：本轮不写 Go 测试，等 API 设计验收后再物化（**已选择**）。

后续 API 形状以 `t2a-api-design.md` 为准（使用 `http.Header`）；本文件 §3 的签名仅作为阻塞历史记录。

## 5. 第二轮授权后的剩余冲突（2026-12-08）

维护者批准第一组测试物化，并同时规定：

- 测试必须调用真实生产接口；不得用 Skip、空实现、测试假实现或编译错误冒充红灯。
- **不允许新增 `cache/vary.go` 生产实现，不允许修改 `cache/` 其他生产代码。**

事实核对：

- `cache/` 当前不存在 `parseVaryNames`、`variantKeyFor`、`varyOutcome`、`variantKey` 的任何声明。
- Go 测试引用未定义符号会编译失败；声明无函数体不可运行；零值/哨兵函数体会新增生产代码。

因此两条约束目前不可同时满足。处理方式：

1. 第一组保持 `planned`，不伪造 `written`；本轮不新增 `cache/vary.go`。
2. 若同意，请单独批准：新增 `cache/vary.go`，仅含最终 API 声明与显式 unimplemented 哨兵（无解析/哈希），测试随后物化并真实红灯。
3. 或维持 `planned`，直到 T2 生产实现获批。

**后续裁决（2026-12-08）：批准选项 2 的最小 seam。** 已新增 `cache/vary.go`（仅声明 + `varyUnimplemented` / `errVariantKeyNotImplemented` 哨兵），第一组 15 条测试已物化并转为 `written`；随后实现完成，哨兵已移除，15/15 通过，状态 `implemented`，待独立复审。
