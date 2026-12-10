# 开放决策视图（由登记册派生）

- 更新日期：2026-12-08
- **状态唯一事实来源：`docs/review/decision-register.md`。本文件不独立维护状态。**
- 定义：`types` 包含 `decision` 且 `decision_status ∈ {proposed, pending-evidence}`。
- 规则：修改状态请改登记册，再刷新本视图；不得只改本文件。
- 说明：本视图**不含** `work-item`、`requirement-change`、`deferred` 项。这些去向见 §3。
- 推荐依据：`docs/review/gate-0-recommendations.md`（推荐不等于 Accepted）。

## 1. 已 Accepted，不重开

| 决策 | 内容 | 状态 |
| --- | --- | --- |
| D42（含 D42b） | 保留 Transport 默认行为；缺失/空 AE 旁路；变体 Key 保留 q 值与 wildcard 的规范化完整协商指令；CE 整链校验；存储 Transport 交付字节；HIT 二次校验失败按 MISS 回源；CL 一致性；`representation` 属 schema 版本 | Accepted |
| D43 | ConfigLayer + 字段级覆盖 + rules 整体替换 + 前置严格校验；JSON 重复键/严格小写/null 拒绝；空缓存文件 `{}`；CLI 仅显式 flag；反射同步测试 | Accepted |
| D44 | v1 规则匹配仅请求阶段属性；响应头规则条件 v2；响应头安全准入由 T3 独立执行 | Accepted |
| D6 | 原子提交与 generation | Accepted |
| D12 | Authorization/Cookie/Signature 默认旁路；Set-Cookie 不存储 | Accepted |
| D13 | 隐式 `Accept-Encoding` | Accepted |
| D16 | scheme 解析顺序：`X-Forwarded-Proto` > `URL.Scheme` > `https` | Accepted |
| D17 | singleflight 语义 | Accepted |
| D32 | 配置变更需重启 | Accepted |
| STORE-004 / LIFE-001 | 启动恢复/关闭时零读写 | Accepted |

> 新证据若显示这些决策需要改变，必须新增 `Proposed` 决策并在 `docs/decisions.md` 记录 `Supersedes`；不得在待决事项或实现中静默改变。

## 2. 开放决策（17 项）

| ID | 主题 | decision_status | evidence_status | gate | 建议（不等于 Accepted） | 下一步 / 阻塞 |
| --- | --- | --- | --- | --- | --- | --- |
| PD-01 | v1 Vary 范围 | proposed | needed | gate-0（decision, evidence） | A：完整 Vary + BYPASS | 保持 CACHE-003 原需求；T2b 运行时身份已 scoped 实现，PD-01 仍 proposed，未开放 HIT |
| PD-02 | CE 固定支持集合 | proposed | needed | none | identity（未编码）+ gzip；其余 BYPASS | 等 E-003 GTS CE 采样 |
| PD-04 | 304 Set-Cookie | proposed | needed | none | 不持久化 + 本次按 origin 304 头处理 | 等 E-003 304 采样 |
| PD-05 | 请求 no-store | proposed | sufficient | none | 写侧不存储 + 读全旁路（项目策略） | 批准后写需求 |
| PD-06B | 同源 Location 失效 | proposed | sufficient | none | v1 仅 target URI；同源 MAY 文档化不实现 | 批准后写需求 |
| PD-07 | 未实现功能配置 | proposed | sufficient | none | fail-fast；不改 metrics 默认值 | 先确认 metrics 实现状态与默认值依赖 |
| PD-08 | 显式 hosts 是否必填 | proposed | needed | none | 启用时必填；关闭时可省略 | 需使用数据 + 迁移说明 |
| PD-09 | background refresh 范围 | proposed | sufficient | gate-0（decision, requirement-change） | M0 关闭；完整 v1 待定 | 由 RCP-02 修订需求 |
| PD-11 | 关闭窗口恢复 | proposed | needed | gate-0（decision, requirement-change, evidence） | a：清理恢复对象，不复用关闭前对象 | 由 RCP-03 修订 STORE-004 |
| PD-12 | qualified private | proposed | sufficient | none | 整条不存 | 批准后写需求 |
| PD-13 | 多行 AE | proposed | needed | none | 按 §5.3 顺序合并后严格解析；否则 BYPASS | 等 E-004 真实 Transport 测试 |
| PD-14 | 客户端条件请求 | proposed | sufficient | none | v1 全旁路 | 批准后写需求 |
| PD-15 | X-Forwarded-Proto | pending-evidence | needed | gate-0（evidence, potential-supersede） | 维持 D16 直到证据 | 先做 E-001；改 D16 走新 ADR |
| PD-17 | Date 缺失/非法 | proposed | sufficient | none | 非法 Date 用接收时间；缺失 Date 在缓存/转发时补 Date | 分别测试非法、缺失、Age |
| PD-18 | Windows/平台范围 | proposed | needed | none | 只承诺实际测试通过的平台（当前仅 Linux） | 需平台测试记录 |
| PD-19 | 404/410 负缓存 | proposed | sufficient | gate-0（decision, requirement-change） | 删除承诺或 Deferred | 由 RCP-05 修订需求 |
| PD-20 | YAML Anchor/Alias/merge key | proposed | needed | none | 用 yaml.v3 语义；merge key 属 YAML 1.1 扩展 | 需 yaml.v3 测试 |

**计数口径**：16 `proposed` + 1 `pending-evidence` = 17 开放决策。`PD-10` 为 `deferred`，不计入开放；`PD-03`、`PD-06A` 是 work-item，`PD-16` 是需求/测试修正，均不计入。

## 3. 非决策项去向

| 项 | 类型 | decision_status | 去向 | 说明 |
| --- | --- | --- | --- | --- |
| PD-03 | work-item | n/a | `implementation-order.md` | D42 符合性实现与测试；残余并入 PD-13 |
| PD-06A | work-item | n/a | `implementation-order.md` | RFC 9111 §4.4 target URI 失效，RFC MUST |
| PD-10 | decision | deferred | 登记册 | pquerna/cachecontrol；重新评估时改回 proposed |
| PD-16 | requirement-change, test-change | n/a | `requirement-changes.md` RCP-04 + `docs/testing.md` | 按 D17 修正 CONC-001 验收；不建新 ADR |

## 4. Gate 0 基线问题

Gate 0 未通过前，不实施依赖它的代码；其他工作可隔离推进。Gate 通过不等于决策 Accepted。

### A 类：先取维护者立场

| 项 | 问题 | 通过条件 |
| --- | --- | --- |
| PD-01 | Vary 范围 | 维持完整 Vary，或由 RCP-01 收窄 `CACHE-003`/architecture/D35 |
| PD-09 | M0 vs v1 后台刷新 | 明确 M0 不含；完整 v1 保留或由 RCP-02 修订需求 |
| PD-11 | 关闭窗口恢复语义 | 选 a/b/c；选 c 由 RCP-03 修订 STORE-004 |
| PD-19 | 负缓存承诺 | 删除/Deferred，或增加字段；由 RCP-05 修订需求 |

### B 类：先取证据

| 项 | 问题 | 通过条件 |
| --- | --- | --- |
| PD-15 | XFP 信任边界 | 完成 E-001；维持 D16 或提出 D16 修订；实验前 D16 仍有效 |

### 修正项

| 项 | 性质 | 通过条件 |
| --- | --- | --- |
| PD-16 | correction | 由 RCP-04 按 D17 修正 CONC-001 验收文字；不创建新决策 |

**Gate 0 隔离原则：**

- 可继续：T-B1 JSON 严格化、T-B5 纯校验部分、T-C5 再验证请求构造、T-C6 HIT 响应纯函数、T-C3 的 Age/s-maxage/must-revalidate 部分、不涉及 Gate 0 段落的文档修订。
- 必须等待：Vary 索引（PD-01）、缓存恢复（PD-11）、XFP Key（PD-15）、后台刷新（PD-09）、负缓存（PD-19）、并发验收断言（PD-16 修正后）。

## 5. 使用提醒

- 本文件不是批准清单；`建议` 列不是 `Accepted`。
- 批准后必须回填 `decision-register.md`，并在 `docs/decisions.md` 新增/更新对应决策。
- 任何 PD 的 `decision_status=accepted` 需要 `approver`、`approval_date`、`links.adr`。
