# 审计报告档案（只读）

本目录保存外部/独立审计报告的**原始文本**。文件内容不得编辑、改写、合并或覆盖；任何修正、裁决与实施状态记录在 `docs/review/`。

## 1. 档案清单

| 文件 | 日期 | 来源 | 性质 | 基线 | SHA-256（归档时） |
| --- | --- | --- | --- | --- | --- |
| `2026-12-06-deepseek-review.md` | 2026-12-06 | DeepSeek 第二轮定点复核（修订版，冻结） | 修正第一轮结论；含最终 P0/P1/P2/P3 表 | 文档与 RFC 9111；报告自述取代其首版 | `8f42a4bc65670a3ffbff2b0c7fd397b66f1ad7e8a20160e9b5a1b9ff316e4e57` |
| `2026-12-06-kimi.md` | 2026-12-06 | Kimi 独立全面审计 | 独立复核；含问题清单与实施边界修订 | HEAD `4f6a1c9` | `f4e5ba594059574d81a6a823251b9e9cc0c46ae30cc2f9c5f88c6824f7c91b50` |
| `2026-12-07-deepseek-full.md` | 2026-12-07 | DeepSeek 全面审计 | 全面审计；H/M/L 问题清单 | 分支 `main`，HEAD `4f6a1c9`；上游 `d2a87e9` | `2eef7d6cd6b4f93357a80df7cfa686d0ad4b3da7206a586d81dffb8503d29f49` |
| `2026-12-07-deepseek-errata.md` | 2026-12-07 | DeepSeek 审计勘误与维护者决策清单 | 对 `deepseek-full` 的独立勘误；冲突时以本文件为准 | 同上 | `4257995674baa8128880e6813e3bf2bd5fd6d7b1cd1535845ab833c677784675` |
| `2026-12-07-subq-savant.md` | 2026-12-07 | SubQ Savant 独立审计 | 独立验证与遗漏发现 | 项目文档与代码 | `2405099bc42e9a7fefda5a403a2e1b8a361b998386c2f3939e541ab6b5b908d8` |

归档时内容逐字节未变；移动前的根目录文件名为 `dp.md`、`kimi.md`、`dsf.md`、`dsf-errata.md`、`sub.md`。校验命令：

```sh
sha256sum docs/audits/*.md
```

**报告内部链接的映射（归档不修改原文，因此旧链接可能指向旧文件名）：**

| 原文引用 | 现文件 |
| --- | --- |
| `dp.md` | `2026-12-06-deepseek-review.md` |
| `dsf.md` | `2026-12-07-deepseek-full.md` |
| `dsf-errata.md` | `2026-12-07-deepseek-errata.md` |
| `sub.md` | `2026-12-07-subq-savant.md` |
| `kimi.md` | `2026-12-06-kimi.md` |

## 2. 权威性与冲突规则

1. **审计报告不是需求文档，也不是已批准设计。** 报告中的 High/Medium/Low 是审计分级，不是实施优先级。
2. `2026-12-07-deepseek-errata.md` 对 `2026-12-07-deepseek-full.md` 的修订优先；两者冲突时以 errata 为准。
3. `2026-12-06-deepseek-review.md` 自述为其首版的修订结论；其内部“最终勘误（冻结）”一节优先于同文件早前表格。
4. 审计报告与 Accepted ADR（`docs/decisions.md`）冲突时，不得直接改代码或 ADR；先记录到 `docs/review/adjudication.md`，需要改变已接受决策的，走 Proposed→维护者批准。
5. 报告内的 RFC 引用必须按原文核对；报告把项目策略标成 RFC MUST、或把 RFC MAY 标成 MUST 的，已在裁决记录中逐项纠正。

## 3. 使用顺序

1. 先读本索引，确认报告版本与基线。
2. 读 `docs/review/findings.md` 获取统一问题编号；原始报告保留来源编号，二者可互相追溯。
3. 读 `docs/review/adjudication.md` 确认哪些结论成立、哪些被否决、哪些只是建议。
4. 读 `docs/review/pending-decisions.md` 确认仍需维护者批准的事项。
5. 读 `docs/review/implementation-order.md` 获取有边界、可验收的任务顺序。
6. 读 `docs/review/baseline-verification.md` 查看本次审计实际执行过的命令与结果。

## 4. 归档纪律

- 不在本目录修 typo、改表格、补链接或重新生成摘要。
- 不把两份报告合并成一份“新报告”；统一视图只存在于 `findings.md`。
- 不把审计报告当作测试通过、设计批准或发布批准的证据。
- 新增审计报告时追加文件，不改旧文件；同时在 `findings.md` 增加来源映射。
