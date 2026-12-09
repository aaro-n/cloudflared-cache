# TC-C1 第一批物化阻塞报告

- 日期：2026-12-08
- 范围：`TC-C1-AE-01..05`（D42 已 Accepted 的 AE 解析/规范化/Key 语义）
- 结论：**当前无法在不修改生产代码的前提下产出可编译 Go 测试。** 需要先批准一个最小编译 seam。

## 1. 已核对的现状

| 检查 | 结果 |
| --- | --- |
| `cache/` 文件 | `config.go`、`engine.go`、`env.go`、`host.go`、`layer.go`、`log.go`、`rules.go`、`size.go`、`yaml.go` 及测试；无 `acceptencoding.go` |
| `.build/2026.3.0/cache/` | 同上，无 AE 实现 |
| `grep parseAcceptEncoding` | 无结果 |
| `grep canonicalAcceptEncoding` | 无结果 |
| `grep ceAcceptable` | 无结果 |
| `Engine.RoundTrip` | 禁用时透传；启用时记录 `engine_not_implemented` 后透传；不暴露 Key/变体 API |

`implementation-order.md` 的 T-C1 只给出建议函数名（`parseAcceptEncoding`、`canonicalAcceptEncoding`、`ceAcceptable`），**没有固定签名，也没有现有声明**。

## 2. 为什么不能直接写测试

Go 测试引用未定义符号会产生编译错误：

```text
undefined: parseAcceptEncoding
undefined: canonicalAcceptEncoding
```

这会同时破坏 `go test ./cache/...`，让现有配置/透传测试也无法运行。按任务约束：

- 不允许为编译而新增生产接口或实现函数；
- 不允许 Skip、空实现或弱化断言；
- 不允许自行扩大修改范围。

因此当前没有合规路径直接物化可编译测试。

## 3. 本批允许与暂缓

| 用例 | 决策依据 | 现在可物化 |
| --- | --- | --- |
| TC-C1-AE-01 `gzip` 与 `gzip;q=1` 同 Key | D42 Accepted | 等 seam |
| TC-C1-AE-02 q 值顺序不同则 Key 不同 | D42 Accepted | 等 seam |
| TC-C1-AE-03 `gzip, identity` 与 `identity, gzip` 同 Key | D42 Accepted | 等 seam |
| TC-C1-AE-04 `identity` 与 `gzip;q=0` 不同 Key | D42 Accepted | 等 seam |
| TC-C1-AE-05 重复/冲突/非法语法旁路 | D42 Accepted | 等 seam |
| TC-C1-AE-06..07 多行 AE | PD-13，待 E-004 | **暂缓** |
| TC-C1-CE-01..04 CE 支持集合/identity 存储 | PD-02，未 Accepted | **暂缓** |

## 4. 解除阻塞的选项

### 选项 A（推荐）：最小空声明 seam

新增 `cache/acceptencoding.go`，只放两个声明，不含行为：

```go
type acceptEncoding struct{}

func parseAcceptEncoding(values []string) (acceptEncoding, error) {
	panic("not implemented")
}

func canonicalAcceptEncoding(ae acceptEncoding) string {
	panic("not implemented")
}
```

然后写 5 个表驱动测试，预期运行时失败（panic 或明确的 not-implemented 错误）。实现 T-C1 时再填充逻辑。

- 优点：测试真正调用生产包，TDD 红灯真实；不预设具体数据结构。
- 代价：需要修改生产代码文件（仅声明）；需要维护者批准。
- 注意：本批不创建 `ceAcceptable`，避免提前固化 PD-02。

### 选项 B：先确定正式 API

由维护者先批准 `AcceptEncoding` 类型与函数签名，再写测试。设计成本更高，且属于提前设计接口。

### 选项 C：等 T-C1 实现时再物化

保持测试规格；进入 T-C1 时由实现者先写签名、再写测试。这会退化为“实现先行”，不符合当前 TDD 要求。

## 5. 建议

采用选项 A，并且只批准本批两个声明。理由：

- D42 已 Accepted，行为依据明确；
- 两个函数名已在 `implementation-order.md` 中出现，不是新设计；
- 空声明不固定数据结构，不构成行为决策；
- 不触碰 PD-02/PD-13。

## 6. 裁决结果（2026-12-08）

维护者批准调整方案，**不批准** `panic("not implemented")` 空函数：

- 允许新增 `cache/acceptencoding.go`、`cache/acceptencoding_test.go`。
- 批准最小 `acceptEncoding` 类型与解析/规范化签名。
- 不批准 panic、空实现、Skip，也不批准提前实现解析逻辑。
- 不涉及 PD-02、PD-13、Engine、配置或 Accepted ADR。

## 7. 第一批物化结果

接口：

```go
type acceptEncoding struct {
	directives []acceptEncodingDirective
}

type acceptEncodingDirective struct {
	token string
	q     float64
}

func parseAcceptEncoding(values []string) (acceptEncoding, error)
func canonicalAcceptEncoding(ae acceptEncoding) string
```

- 文件：`cache/acceptencoding.go`、`cache/acceptencoding_test.go`。
- 行为：解析与规范化逻辑尚未实现，函数返回零值；无 panic。
- 编译：通过。
- 红灯：5 个测试均因行为缺失失败：
  - `TC-C1-AE-01..04`：`directives = []`，报 `directive "gzip"/"identity" missing`；
  - `TC-C1-AE-05`：非法输入返回 `nil error`，报 `want BYPASS error`。
- 现有测试：`go test -skip 'TestTCC1' ./cache/` 通过；`go vet ./cache/` 通过。
- 未涉及：PD-02、PD-13、Engine、配置、ADR、requirements、architecture。
- 下一步：实现 T-C1 的 D42 解析/规范化，使这批测试转绿，再扩展完整批次。

## 8. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-08 | 初版：报告 TC-C1 第一批的编译 seam 阻塞与解除选项 |
| 2026-12-08 | 维护者批准调整方案；已完成最小接口与 5 个行为红灯测试，未实现解析逻辑 |
