# T3b 独立只读复审

- 日期：2026-12-10
- 范围：`cache/freshness.go`、`cache/freshness_test.go`、`cache/freshness_age_test.go`。
- 方式：独立代理只读审查；未修改工作区。审查前实现已通过 `go test`、`-race`、`vet` 与完整 `./scripts/verify.sh 2026.12.0`。
- 结论：**无 High、无 Medium**；六项 Low，均已修复、补测或记录。

## 1. 审查确认

审查者逐项确认：

- Freshness lifetime 首次匹配为 `s-maxage > max-age > Expires-Date > RuleTTL > undecidable`；`max-age=0` 与非法/过期 `Expires` 不回退 RuleTTL。
- `parseAgeSeconds` 对 `5, 6`、多字段行、`abc, 30`、空首成员、溢出均符合 RFC 9111 §5.1 与 §1.2.2；非法/负数 `Age` 不会使 freshness 变为 `undecidable`。
- `currentAge` 与 RFC 9111 §4.2.3 一致；饱和运算无负回绕。
- `expiresLifetime` 对非法、重复、冲突值处理正确。
- 所有守卫早退都返回 `undecidable`，没有泄漏可用状态；`usableWithoutValidation` 重新校验 `admission.candidate()`。
- `staleAllowed` 正确覆盖 `no-cache`/`must-revalidate`/`proxy-revalidate`/`s-maxage`；`IgnoreOriginNoCache` 只清除 `revalidate`，不放开 stale。
- `dateMissing` 只表示 Date 缺失；空/非法/多值 Date 早退为 undecidable，不混淆。
- 无生产调用方、无 Engine/存储接线、无新依赖/日志。

## 2. 发现与处置

| 编号 | 级别 | 发现 | 处置 |
| --- | --- | --- | --- |
| L1 | Low | `s-maxage` 优先级测试中 `s-maxage > max-age`，无法排除“取最大值”错误 | **已补测**：新增 `max-age=120, s-maxage=20` 用例，断言仍取 20 |
| L2 | Low | `RuleTTL` 保留亚秒精度，与“整秒”规则不一致 | **已修复**：RuleTTL 向下取整到整秒（`durationToSeconds`）；计划同步 |
| L3 | Low | `revalidate` 使用 `admission.revalidate || cc.NoCache`，`staleAllowed` 只用 cache-control；未来两者不一致时可能同时出现 `revalidate=true` 与可 stale | **已加固**：引入 `needsValidation`，同时用于 `revalidate` 与 `staleAllowed` |
| L4 | Low | 计划列出了未使用的 `freshnessReasonCacheControlUnavailable` | **已修文档**：从计划接口注释移除 |
| L5 | Low | `Date` 值未先 `trimOWS`，手动构造头中的空白会被判非法 | **已修复**：先 trim 再 `http.ParseTime`；新增空白 Date 用例 |
| L6 | Low | 测试缺口/弱断言：`Age: 5, abc`、混合合法/非法 `Expires` 未覆盖；缺失 Date 与未来 Date 的测试区分度有限 | **已补测**：新增上述两例；缺失/未来 Date 的语义已由 `TestParseResponseDate` 与 `dateMissing` 断言覆盖 |

## 3. 复审后验证

| 检查 | 结果 |
| --- | --- |
| `go test ./cache/...` | 通过 |
| `go test -race ./cache/...` | 通过 |
| `go vet ./cache/...` | 通过 |
| `go test -cover ./cache/...` | 86.4% |
| `./scripts/verify.sh 2026.12.0` | 通过（文件规模仅既有 warning；组装、补丁边界、build、上游相关包测试、race、vet、二进制） |
| 生产日志敏感字段 | 未新增日志 |

## 4. 遗留（非 T3b 范围）

- PD-01、PD-02、PD-12、PD-15、PD-17 状态未改；PD-17 仍 `proposed`，非法/多值 Date 继续 `undecidable`。
- 启发式 freshness 未启用；无显式新鲜度且无 RuleTTL 时为 `undecidable`。
- T3c（响应头过滤/快照）、T3d（Engine 接线）、存储、HIT/MISS、T5/T6/T7 未实现。
- `Age`/`Date` 响应头写出留给 T3c/T6；`X-Forwarded-Proto` 信任边界仍由 PD-15 阻塞，HIT 继续关闭。
