# T2a 实现计划与函数级职责拆分（verified，范围限定）

- 日期：2026-12-08
- 性质：**实现计划，不是实现授权。** 本轮不修改 `cache/vary.go` 的函数体、不新增解析/预算/Hash 行为。
- 当前状态：15 条 T2a 第一组测试已 `written`（行为红灯）；`cache/vary.go` 只含 API 声明与 unimplemented 哨兵。
- 前置：实现前需维护者批准；PD-01 仍为 `proposed`，不得因 T2a 纯函数实现而被视为 Accepted。

## 1. 已核实的 P3 错误识别方式

`parseAcceptEncoding` 已返回包级 sentinel error，可直接 `errors.Is` 识别，不需要字符串匹配，也不需要修改 P3。

| 来源 | 错误 | 识别 | T2a 映射 |
| --- | --- | --- | --- |
| `cache/acceptencoding.go:25,102` | `errAcceptEncodingTooLarge` | `errors.Is` | `bypassReasonBudgetExceeded` |
| `:23,68,116,130,141,151,166,176,205` | `errAcceptEncodingMalformed` | `errors.Is` | `bypassReasonAEInvalid` |
| `:24,108` | `errAcceptEncodingDuplicate` | `errors.Is` | `bypassReasonAEInvalid` |
| `:26,64` | `errAcceptEncodingMultiField` | `errors.Is` | `bypassReasonAEInvalid` |

实现约束：

- P3 当前直接返回 sentinel，未包装；未来若包装，必须使用 `%w` 保持 `errors.Is`。
- 禁止用 `err.Error()` 文本判断预算超限。
- `TestTCC2ResourceLargeAE` 使用 `strings.Repeat("a", 1<<20)`：全为合法 tchar，语法有效，仅预算超限；因此该测试验证的是预算映射，不是语法错误映射。
- 不修改 `acceptencoding.go` 的行为或错误值。

## 2. 函数级职责

### 2.1 `parseVaryNames(fieldValues []string) ([]string, varyOutcome)`

职责：只解析响应 Vary，不接触请求头，不计算预算/Hash。

步骤：

1. 遍历所有字段行；每行按 `,` 分割。
2. 每个成员用现有 `trimOWS` 去 SP/HTAB。
3. 空成员忽略。
4. 非空成员用现有 `isTChar` 校验；非法 → `varyUnsupported`。
5. 完整成员恰为 `*` → `varyNeverStore`；`x*a`、`a*b` 是合法名称。
6. `strings.ToLower`；去重；排序。
7. 移除显式 `accept-encoding`（隐式维度统一提供）。
8. 返回显式名称；非 `varySupported` 时返回 `nil`。

失败契约：`varyNeverStore` / `varyUnsupported` 不返回部分结果。

复用：`isTChar`、`trimOWS`（P3 已验收，不复制实现）。

### 2.2 `variantKeyFor(h http.Header, explicitNames []string) (variantKey, error)`

职责：把显式名称、隐式 AE、预算与 Hash 组合成一个纯结果。

步骤：

1. **名称严格校验**：小写 ASCII token、严格升序、无重复、不含单独 `*`、不含 `accept-encoding`；失败 → `bypassReasonNamesInvalid`，不修复。
2. **AE 维度**：
   - `values, present := h[textproto.CanonicalMIMEHeaderKey("Accept-Encoding")]`。
   - 缺失、`!present`、`len(values) != 1`、`len(values)==0` → `bypassReasonAEInvalid`。
   - `parseAcceptEncoding(values)`；按 §1 映射错误。
   - `aeValue := canonicalAcceptEncoding(ae)`。
3. **维度集合**：显式名称 + `accept-encoding`，整体排序；去重后 AE 只出现一次。
4. **单次遍历**：对每个维度：
   - 取 `values, present`（缺失 = 键不存在；present-empty = `[]string{""}` 或空切片）。
   - 累加预算：`len(name) + 1 + Σlen(value) + (count-1)`；缺失只计 `len(name)+1`。
   - 若 `size > 8192`：立即返回 `variantKey{}` + `bypassReasonBudgetExceeded`；**不继续扫描**。
   - 写入 Hash：`LP(name) || presence || uvarint(count) || Σ LP(value)`。
5. 返回 `variantKey{hash, size}`。

关键顺序与理由：

- 先名称、后 AE、再预算+Hash：AE canonical 长度是预算的一部分，必须先生成。
- 预算检查在写当前维度 Hash 之前；超限立即停止。已写入的 Hash 状态被丢弃，不返回部分结果。
- 不需要为了日志计算精确超限长度；错误只带静态 reason。
- 不复制请求头值；`http.Header` 切片直接读取。

### 2.3 内部 helper（建议）

| helper | 职责 |
| --- | --- |
| `normalizeExplicitNames([]string) ([]string, bool)` | 小写、tchar 校验、去重、排序、移除 AE |
| `headerField(h http.Header, name string) (values []string, present bool)` | 用 canonical key 做 map 查找 |
| `writeLP(w io.Writer, s string)` | `uvarint(len) + bytes` |
| `writeVariantDim(...)` | presence、count、逐行 LP |
| `writeUvarint(w io.Writer, n uint64)` | 固定小缓冲，避免分配 |

`hash.Hash` 作为写入目标；不拼接完整 canonical 字符串。

## 3. 编码不变量

```text
LP(x) = uvarint(len(x)) || x
missing:         presence=0, count=0
present-empty:   presence=1, count=1, LP("")
present-one:     presence=1, count=1, LP(value)
present-multiple presence=1, count=k, 按原字段行顺序
```

- 尺寸前缀与 presence 只影响 Hash，不影响预算。
- 预算使用逗号逻辑长度，但**不得**复用该表示写 Hash。
- 维度按名称排序；维度内的字段行顺序不变。
- `present` 但值为空切片：归一为 present-empty（count=1，`LP("")`）。

## 4. 哨兵移除计划

实现完成后必须：

1. 删除 `varyUnimplemented` 与 `errVariantKeyNotImplemented`。
2. 删除两个函数体中的 TODO 注释。
3. 确认 `grep -n "varyUnimplemented\|errVariantKeyNotImplemented" cache/` 无结果。
4. 测试不直接引用哨兵符号，因此不需要改测试；枚举值变化不影响使用常量的测试。
5. 不把移除哨兵的行为描述为 T2 整体完成；CE/T2b/T3 仍未实现。

## 5. 测试与验收顺序

| 步骤 | 实现内容 | 对应测试 |
| --- | --- | --- |
| 1 | Vary 成员解析、`*`、非法成员、空 Vary | VARY-17、18、20 |
| 2 | 名称规范化、显式 AE 去重 | VARY-19、21 |
| 3 | Presence 与字段行编码 | VARY-14、15、16 |
| 4 | AE 维度与错误映射 | BUDGET-04、RES-02 |
| 5 | 预算与 Hash 两阶段：先全量预算，后统一写 Hash | BUDGET-01、02、03、05、RES-01 |

每步运行：

```sh
go test -run 'TestTCC2' -count=1 ./cache/
go test -skip 'TestTCC2' -count=1 ./cache/
go test -race -count=1 ./cache/
go vet ./cache/
gofmt -l cache/vary.go cache/vary_test.go
./scripts/check-decisions.sh
diff -rq cache .build/2026.3.0/cache
```

完成标准：

- 15 条测试全绿；
- 无 P3 行为变化；
- 无哨兵残留；
- 无按输入比例的分配；
- 独立复审通过前只标 `implemented`，不标 `verified`。

## 6. 风险与待确认

| 风险 | 处理 |
| --- | --- |
| PD-01 仍 `proposed` | 实现前需正式裁决；本计划不改变状态 |
| Edge 多行头行为未证实 | E-002/E-003 仍独立；实现只反映 cloudflared 收到的 `http.Header` |
| `textproto.CanonicalMIMEHeaderKey` 对非法名称返回空串 | `headerField` 返回 not present / 名称校验失败 → BYPASS |
| 大量空值维度 | 预算限制名称数量；实现避免无界分配 |
| P3 错误未来被包装 | 要求 `%w`；用 `errors.Is`，不匹配字符串 |
| 候选索引/T2b | 不在本计划；`variantKeyFor` 只返回纯结果 |

## 7. 本次不做

- 不填充 `vary.go` 函数体；不删除哨兵；不改测试。
- 不实现 Base Key、候选索引、304、持久化、Engine 接线。
- 不改 D35/D42/其他 Accepted ADR、PD-01、F-101/F-102/F-103。

## 8. 实现前补充约束（维护者 2026-12-08）

### A. `*` 与非法成员优先级

`parseVaryNames` 不得遇到 `*` 就立即返回。必须检查完整非空成员集合：

1. 发现非法非空成员 → `varyUnsupported`（优先）。
2. 无非法成员但存在完整成员 `*` → `varyNeverStore`。
3. 否则 → `varySupported`。

实现可在一发现非法成员时立即返回 `varyUnsupported`，因为该结果优先于 `*`。

### B. 显式名称必须严格规范

`variantKeyFor` 的防御性校验不仅是 token 合法性，还必须：

- 全部为小写 ASCII token；
- 严格升序、无重复；
- 不包含 `accept-encoding`（由函数隐式加入）；
- 不包含单独的 `*`；
- 非法输入直接返回 `bypassReasonNamesInvalid`，不得静默修复后继续。

这防止不符合 `parseVaryNames` 输出契约的元数据进入 Hash。

### C. Hash 维度边界

Hash 必须编码：维度数量、每个维度名称的 LP、presence、字段行数量、每行值的 LP；名称按排序顺序，维度内字段行保持原顺序。预算的逗号逻辑长度不得用于 Hash。

**批准后按 §5 顺序实现；实现前请确认 §1 的错误映射与 §2 的调用顺序。**

## 9. 实现结果（2026-12-08，初版）

- `cache/vary.go` 已填充 `parseVaryNames`/`variantKeyFor`，临时哨兵已移除。
- 15/15 T2a 测试通过；`go test ./cache/`、`-race`、`vet`、`gofmt`、`check-decisions.sh`、目录 diff 均通过。
- 初版状态：`implemented`；后续复审与最终状态见 §9.1。
- 未实现：候选索引、Base Key 冻结、304、持久化、Engine 接线。

### 9.1 复审修订（2026-12-08，M1/M2/R2）

| 项 | 修订 | 验证 |
| --- | --- | --- |
| M1 | 拆分 `variantBudget`（只算预算、超限立即返回）与 `walkDimensions`（全量预算通过后再写 Hash）；`variantKeyFor` 不再在写 Hash 的同时累计预算 | `TC-C2-BUDGET-05`、全量 TCC2 通过 |
| M2 | 新增 `TestTCC2VariantKeyAcceptEncodingErrors`，直接验证 T2a 错误映射：missing/empty/multi-field/非法语法/重复 token → `bypassReasonAEInvalid`，AE 自身超预算 → `bypassReasonBudgetExceeded`，均返回零值 Key | `TC-C2-AE-01` 通过 |
| R2 | `TC-C2-VARY-17` 增加 `*, gzip`；`TC-C2-VARY-18` 增加 `*, a/b`、`a/b, *`，固定“非法成员优先于 `*`”的最终分类 | `TC-C2-VARY-17/18` 通过 |
| 归一 | `present && len(values)==0` 在预算（按 `name=`）与 Hash（count=1、`LP("")`）两条路径都按 present-empty 处理 | `TC-C2-VARY-14/15`、BUDGET-03 通过 |
| M1a | 预算改用 `addBudget`：每次加法前检查 `n > maxVariantSize-size`，不依赖加法后的溢出比较 | 全量 TCC2、8192/8193 边界通过 |
| M1b | 每个字段值长度、每个字段行分隔符累加后立即检查，超限立即返回，不先遍历完整字段行 | BUDGET-02/05、RES-01/02 通过 |
| D1 | `TC-C2-RES-01/02` 改为“分配比例尚未测量”，不再声称测试证明了无比例分配 | 文档一致性 |

- 16/16 T2a 测试通过；`go test ./cache/`、`-race`、`vet`、`gofmt`、`check-decisions.sh`、目录 diff 均通过。
- **最终裁决（2026-12-08）**：第三轮独立只读复审通过（M1a/M1b/M2/R2/D1 均通过），T2a 标为 `verified`。范围限定为 T2a 纯函数与 8 KiB 预算；不含 T2b 候选索引、Base Key 冻结、304 更新、持久化与 Engine 接线，也不关闭 F-103。
- R1（`parseVaryNames` 无独立资源预算）保留为 F-103，未新增常量，未改变 Accepted ADR。
