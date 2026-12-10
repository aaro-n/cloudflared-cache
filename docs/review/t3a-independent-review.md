# T3a 独立只读复审

- 日期：2026-12-10
- 范围：`cache/response_admission.go`、`cache/response_admission_test.go`、`cache/cachecontrol.go`（`cacheControlPolicy`/`parseCacheControlPolicy`/`parseDeltaSeconds`/`splitCacheControlDirectives` 扩展）与 `cache/cachecontrol_test.go`。
- 方式：独立代理只读审查；不修改工作区。审查前在最终代码上执行完整门禁（见 §4）。
- 结论：**无 High 项**。两项 Medium、五项 Low；Medium 已修复，Low 记录处置。

## 1. 审查基线

复用与对照：`cache/candidate.go`（`observeTrailer`/`headerHasKey`/`hasChunkedTransfer`）、`cache/candidate_decision.go`（`classifyContentType`、`evaluateCandidate`）、`cache/vary.go`（`parseVaryNames`）、`cache/acceptencoding.go`（`trimOWS`/`isTChar`）、`cache/policy.go`（`requestDecision.eligible`）、`cache/engine.go`。

审查确认（无问题）：

- `parseCacheControl` 行为未改变：`splitCacheControlDirectives` 的改动仅新增 `value`/`quoted` 捕获，tokenizer 与错误路径一致；采样器 `classifyCacheControl`/`requestCacheControl` 不受影响。
- Trailer 优先级正确：`Trailer` 头 → declared；`resp.Trailer` 非 nil（含空 map）→ present；HTTP/2 且 nil → pending；HTTP/1.1 chunked 或未知协议 → undecidable。
- CE absent / empty / present（含 `identity`、多行、纯空白）区分正确。
- `no-store`/`private`/qualified 形式、`public` 不能覆盖、`no-cache`→revalidate、重复 delta-seconds 冲突、引号内逗号/转义引号/未闭合引号均正确。
- 不修改请求/响应/Header/Status/Body；无生产日志；无新增预算常量；仅依赖 `net/http`、`net/textproto`。
- 未发现“断言因错误原因通过”的测试。

## 2. 发现与处置

| 编号 | 级别 | 发现 | 处置 |
| --- | --- | --- | --- |
| M1 | Medium | `responseAdmission` 零值为 `responseAdmissible`，`candidate()` 对零值 `responseDecision{}` 返回 true，属安全门禁 fail-open 默认 | **已修复**：枚举重排为零值 `responseUndecidable`；新增 `TestResponseDecisionZeroValueFailsClosed` |
| M2 | Medium | 204 分支在 `maxObjectSize <= 0` 时仍可返回 admissible，与 `evaluateCandidate` 的 `CLConfig` 语义不一致 | **已修复**：配置校验移到 204 分支之前；新增两个表驱动用例 |
| L1 | Low | 固定检查顺序使 undecidable（如 CE）可能先于确定排除（如 CL 超限）返回，仅影响 reason/诊断 | **接受**：两种情况都不是候选；顺序在文档中说明，不改变存储安全 |
| L2 | Low | 204 的 `ContentLength < -1` 报 unknown，非 204 报 invalid；配置错误复用 invalid reason | **接受**：均为 undecidable，不改变安全结论；T3b 诊断可再细化 |
| L3 | Low | 测试缺口：无效配置、CE 纯空白/空+非空混合、空 Trailer 头、HTTP/2 非 nil 空 Trailer、跨字段行冲突、未知 directive + private、`public`+`no-store` | **已补**：上述用例已加入 `response_admission_test.go` |
| L4 | Low | 不可变性测试未断言 `ContentLength`/`Trailer`/`TransferEncoding`/`ProtoMajor`/请求对象 | **已修复**：扩展断言覆盖响应字段与请求 Header/Method |
| L5 | Low | `skipQuotedString` 对 qdtext 控制字符较宽松（不影响 `no-store`/`private` 判定） | **接受并记录**：更严格语法校验留待后续显式决策 |
| L6 | Low | 接受 `=` 两侧 OWS（`max-age = 60`），比严格 ABNF 宽松 | **接受并记录**：无误分类风险，不改变指令语义 |
| L7 | Low | 集成备注：`resp.Uncompressed` 可能移除 CE；204 的 `Content-Length`/`Transfer-Encoding` 回放需剥离 | **转交 T3c/T5/T6**：T3a 不做 Header 过滤，保持范围 |

## 3. 复审后验证

- Enhanced 用例与修复均在本轮完成，未引入新常量、日志或 Engine 变更。
- 修复后 `go test ./cache/...`、`-race`、`vet` 与完整 `./scripts/verify.sh 2026.12.0` 再次通过。

## 4. 门禁结果

| 检查 | 结果 |
| --- | --- |
| `./scripts/verify.sh 2026.12.0` | 通过（文件规模仅既有 warning；组装、补丁边界、build、上游相关包测试、race、vet、二进制构建） |
| `go test -cover ./cache/...` | 86.0% |
| 补丁边界 | OK |
| 生产日志敏感字段 | 未新增日志 |

## 5. 遗留（非 T3a 范围）

- PD-01、PD-02、PD-12 仍 `proposed`；PD-15 仍 `pending-evidence`；F-103 仍 Open。
- `X-Forwarded-Proto` 信任边界（U7/AR-14）未解决，HIT 继续关闭。
- T3b（freshness/Age/Date/Expires）、T3c（Header 过滤/快照）、T3d（Engine 接线）未实现。
