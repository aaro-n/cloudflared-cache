# P3 AE 实现独立复审（P6）

- 日期：2026-12-08
- 性质：**只读复审记录，不是验收，不是实现授权。**
- 范围：`cache/acceptencoding.go`、`cache/acceptencoding_test.go`；对照 D42/D42b、`docs/architecture.md` §5.1、`docs/implementation-plan.md` §4.3、`docs/review/decision-test-cases.md`。
- 结论：**未发现 High/Medium 实现缺陷。** 记录 2 个 P3 finding（测试覆盖、残留 CPU 边界）。P3 保持 `implemented`，**不标 `verified`**；F-101 保持 `Verified`；不进入 T2。

## 1. 方法与限制

- 只读静态审查 + 运行现有测试；未修改生产代码、测试、ADR、Engine、配置或 patches。
- 本地没有 RFC 9110 原文，ABNF 结论按已知语法核对，**未逐字比对**。
- 未运行 `verify.sh` / `assemble.sh`；未做 fuzz 或 benchmark。测试通过只代表本地 `cache` 包范围。

## 2. 逐组核对

### A. 预算与 canonical 一致性

| 检查 | 结论 | 证据 |
| --- | --- | --- |
| `L_AE` 是否等于 `16 + len(canonicalAcceptEncoding(ae))` | 成立 | 两者使用同一指令列表、同一逗号计数、同一 q 后缀语义（`acceptencoding.go:97-104`、`221-238`） |
| 逗号只在两个有效指令之间计一次 | 成立 | `len(ae.directives) > 0` 时才 `next++`（`:98-100`）；空元素在 `:82-87` 已跳过 |
| 空元素不计入 canonical | 成立 | 空元素 `continue`，不进入 `directives` |
| q=1 不计 q 后缀 | 成立 | `qSuffixLen(qFull)==0`（`:245-247`）；`appendCanonicalQ` 直接返回（`:261-263`） |
| q=0 / 0.001 / 0.999 计算正确 | 成立 | `;q=0` 长 4；`;q=0.001` 长 8；`;q=0.999` 长 8（`:244-279`） |
| 8192 允许、8193 旁路 | 成立 | `next > maxVariantSize`（`:101`）；AE-19 覆盖 |
| 大小写、OWS、qvalue 是否影响预算 | 成立 | token 先验证 ASCII 再计入；OWS 不计入；q 后缀由千分位决定 |

`qSuffixLen` 与 `appendCanonicalQ` 对 0..1000 的等价性可静态证明：前者去掉 3 位小数的尾零并返回长度，后者写同一 3 位表示并去掉尾零。现有测试只抽样了 8 个 q 值，未穷举；见 F-102。

### B. ASCII token

| 检查 | 结论 | 证据 |
| --- | --- | --- |
| 先验证每个字节属于 tchar，再规范化 | 成立 | `parseAcceptEncodingElement` 先扫描 `isTChar`（`:126-132`）；`ToLower` 在预算检查之后（`:106`） |
| `a*b` 是普通 token | 成立 | `*` 在 tchar 集合中（`:307`）；AE-18 覆盖 |
| 单独 `*` 是 wildcard | 成立（表示层） | 解析为 token `"*"`；P3 不做 CE/wildcard 语义 |
| 拒绝非 ASCII、控制字符、`/`、`:`、引号 | 成立 | `isTChar` 仅 ASCII（`:301-311`）；AE-18 覆盖 |
| 是否存在 Unicode 大小写改变合法性/长度 | 不存在 | 非 ASCII 在 `ToLower` 之前已被拒绝；token 只能是 ASCII |

### C. OWS 与空元素

| 检查 | 结论 | 证据 |
| --- | --- | --- |
| SP、HTAB 仅在允许位置被忽略 | 成立 | `isOWS` 只认 `0x20`/`0x09`（`:283-285`）；元素首尾 `trimOWS`（`:287-296`）；`;` 两侧 OWS（`:134-146`） |
| `q = 0` 拒绝 | 成立 | `elem[i+1]` 必须是 `=`（`:150-152`） |
| `; q=0` 接受 | 成立 | `;` 后的 OWS 被跳过（`:143-146`） |
| `gzip,,br` 接受 | 成立 | 空元素跳过（`:82-87`）；AE-15 覆盖 |
| `,,` 最终 BYPASS | 成立 | 无有效指令时返回 malformed（`:115-117`） |
| CR、LF、VT、FF、NBSP、U+3000 不算 OWS | 成立 | 只匹配 SP/HTAB；AE-17 覆盖（NBSP、EM SPACE、U+3000、VT、FF、CR） |

### D. qvalue

| 输入 | 结果 | 机制 |
| --- | --- | --- |
| `0` | 0 | `:180-183` |
| `0.` | 0 | 零位小数合法（`:184-194`） |
| `1` / `1.` / `1.000` | 1000 | `:195-203` |
| `0.001` | 1 | 三位小数补齐（`:186-193`） |
| `0.999` | 999 | 同上 |
| `1.001` | 拒绝 | 读取 `1.00` 后余下 `1`，`i != len(elem)`（`:164-167`） |
| `0.1234` | 拒绝 | 只消费 3 位，余下 `4` |
| `2` / `-1` | 拒绝 | 首字符非 `0`/`1`（`:204-205`） |
| 多个 `q` 参数 | 拒绝 | qvalue 后余下 `;`（`:161-167`） |
| 未知参数 | 拒绝 | `;` 后必须是 `q=`（`:148-152`） |
| `Q=0.5` | 接受 | q 名称大小写不敏感（`:150`） |
| `0.0000` / `1.0000` | 拒绝 | 第 4 位小数成为余量，触发 `:164-167` |

整数转换安全：`val` 最大 999，`uint16` 无溢出。

### E. 分配与资源边界

| 检查 | 结论 | 证据 |
| --- | --- | --- |
| 超限在 `ToLower` / 大分配前返回 | 成立 | 预算检查（`:97-104`）先于 `ToLower`（`:106`） |
| 是否使用 `strings.Split` | 否 | 逗号扫描为单层循环（`:76-81`），元素是子串 |
| 重复 token 是否平方级 | 否 | `map` 查找 O(1)（`:107-110`） |
| 是否重复扫描前文 | 否 | token、OWS、qvalue 各自只前进；`trimOWS` 每元素最多两次边界扫描 |
| 近预算输入的临时对象 | 受控 | 指令数受 8192 预算约束；每个元素一个指令结构 |
| 超限是否影响原始请求 | 当前不涉及 | 函数只读 `values`，不修改请求；错误由调用方解释为 BYPASS（Engine 尚未接线） |

残留边界：预算拒绝前仍必须扫描 token 才能知道其长度。HTTP/2 入站头列表约 1 MiB；QUIC capnp 消息可达 64 MiB（P0.1 勘察）。最坏为线性 CPU、无额外分配。见 F-103。

### F. 错误路径与状态一致性

| 检查 | 结论 | 证据 |
| --- | --- | --- |
| 任何解析错误都返回零值 + error | 成立 | 所有 `return` 均为 `acceptEncoding{}, err...` |
| 是否存在部分解析成功仍返回有效对象 | 不存在 | 错误分支不返回已填充的 `ae` |
| canonical 是否会对错误输入返回看似有效的 Key | 不会 | 零值返回 `""`；正常调用方只在 parse 成功后调用 |
| 零值行为是否稳定 | 成立 | `canonicalAcceptEncoding(acceptEncoding{}) == ""`（`:213-216`） |
| 错误是否泄漏头值 | 不泄漏 | 错误均为静态 sentinel，不含 token/q 值（`:22-27`） |
| canonical 是否校验 q 范围 | 不校验（依赖内部不变量） | 结构体注释声明 `0..1000`（`:46-49`）；仅 parser 生成 |

## 3. Findings

| ID | 级别 | 内容 | 状态 |
| --- | --- | --- | --- |
| F-102 | P3 | 测试覆盖缺口：q 后缀与 canonical 长度只抽样 8 个 q 值；预算边界未叠加 q 后缀、多指令、大小写与 OWS；未覆盖大小写重复 token、控制字符、`0.0000`/`1.0000` | Verified |
| F-103 | P3 | 预算拒绝前仍需线性扫描 token；QUIC 路径单消息上限 64 MiB，最坏为线性 CPU、无额外分配；Edge 侧实际上限未证实 | Verified |

两项均**不是 P3 实现缺陷**，P6 不要求修改代码。F-102 通过补表驱动测试解决；F-103 属于传输/Engine 层预算或独立决策，不在 P3 添加魔数。

## 4. 复审结论

- P3 实现符合 D42 的解析/规范化语义与冻结的 AE 预算公式；未发现 High/Medium 缺陷。
- 保留 `implemented` 状态；**不标 `verified`**，不进入 T2。
- F-101 仍为 `P2 / Verified`：AE 维度已实现不等于完整变体预算生效。

## 5. 实际执行的命令（2026-12-08，`.build/2026.3.0/`）

```text
$ go test -run 'TestTCC1AE' -count=1 ./cache/
ok  	github.com/cloudflare/cloudflared/cache	0.005s

$ go test -count=1 ./cache/
ok  	github.com/cloudflare/cloudflared/cache	0.028s

$ go test -race -count=1 ./cache/
ok  	github.com/cloudflare/cloudflared/cache	1.096s

$ go vet ./cache/
（无输出，成功）

$ go test -run 'TestTCC1AEBudgetBoundary' -count=1 -v ./cache/
--- PASS: TestTCC1AEBudgetBoundary
    --- PASS: exact_limit_allowed
    --- PASS: one_byte_over_bypass
    --- PASS: comma_is_counted
    --- PASS: suffix_length_matches_canonical
PASS
```

## 6. 未检查

- RFC 9110 原文逐字比对（本地无副本）。
- `verify.sh` / 完整构建 / 其他包回归。
- fuzz、benchmark、真实 Transport、Engine 接线（尚不存在）。

## 7. 复审后裁决（2026-12-08）

维护者批准 P3 从 `implemented` 转为 `verified`，范围限定为：AE parser、canonical 与 AE 维度预算早停；独立复审与本地 cache 包测试通过。本报告第 1 节“不标 verified”是复审当时的结论；当前状态以 `decision-test-cases.md`、`implementation-order.md` 与 `decision-register.md` 为准。F-102/F-103 保持 Open；T2 未获实施批准。
