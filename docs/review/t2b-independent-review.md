# T2b 独立只读审查记录

日期：2026-12-10
范围：T2b Vary 运行时身份计算（无查找/存储/HIT）

## 审查方式

独立只读 review 检查：

- `cache/variant_runtime.go`、`cache/variant_runtime_test.go`
- `cache/vary.go` 的 `variantKeyForCanonicalAE` / `variantKeyForValidated` 重构
- `cache/engine.go` 的请求头快照与 origin 后接线
- 相关 T2a 纯函数、P3 AE 与 T2 准入
- `docs/decisions.md` D13/D42/D44、`docs/architecture.md` §5.1、T2b 文档

结论：**未发现 High**。隐式 AE、显式 AE 去重、T2a 预算/Hash 复用、缺失/空/多行语义、零 key 契约、对象不可变性与 Engine 透传均符合本轮范围。

## 发现与处理

| 编号 | 级别 | 发现 | 处理 |
| --- | --- | --- | --- |
| M1 | Medium | `parseVaryNames` 在响应 Vary 上分配与 distinct 成员数量成比例的 map/slice，且此前无预算；T2b 使它首次进入运行时热路径。响应头可达较大尺寸，属于已 Open 的 F-103。 | **不在 T2b 修复**：按维护者要求不新增独立预算；记录为 F-103 运行时暴露，继续 Open。 |
| L1 | Low | `Vary: Host` 从 `req.Header` 读取时总是 missing，因为 net/http 把 Host 移到 `req.Host`。 | 接受：Base Key 已包含规范化 host；不新增 Host 特例，避免改变 T2a 语义。记录为已知限制。 |
| L2 | Low | `variantDecision.key` 在 `computed=false` 时仍可被直接读取；未来消费者若忘记检查 `computed` 可能使用零 key。 | 已修复：新增 `usableKey()`，只有 `computed=true` 才返回 key；补充测试。 |
| L3 | Low | Engine 对每个 eligible 请求克隆 Header，但结果暂未消费；`safeEvaluateResponseVariant` 静默 recover。 | 接受：Header 快照用于避免 origin 改写影响变体身份；结果在 T3b/T4 才消费。recover 保证 fail-open，结果变为 load-bearing 时再评估可观测性。 |

## 验证

当前工作区执行：

```sh
./scripts/verify.sh 2026.12.0
```

结果：文件规模门禁（仅既有 warning）、组装、补丁边界、`go build ./...`、相关上游包测试、`go test -race ./cache/...`、`go vet ./cache/...`、二进制构建全部通过。`cache` 包覆盖率 85.4%。

## 未完成/遗留

- 候选索引、查找、上限策略、响应准入、Store/HIT/MISS 均未实现。
- PD-01 仍 `proposed`；本轮只是 scoped implementation authorization。
- PD-15 / XFP 仍 `pending-evidence`，不得据此开放 HIT。
- F-103 仍 Open；T2b 不新增长度魔数或独立预算。
- 无生产 `cache_variant` 日志。
