# 开放决策视图（由登记册派生）

> **范围收敛（2026-12-17）：** 本视图保留登记册的历史机器状态以满足校验与可追溯性，但未实现且不纳入 0.1.0 的产品功能（PD-06B、PD-08、PD-09、PD-10、PD-11、PD-13、PD-20 等）不再推进实现；PD-02/PD-04 保持 `Accepted + evidence_status=needed` 历史事实（缺失证据未取得，不得声称已取得），E-002/E-003 外部采样执行不在 0.1.0 范围且不作为 0.1.0 交付阻断。当前功能状态、`Pending` 发布验证与放弃原因见 [`docs/feature-status.md`](../feature-status.md)。

- 更新日期：2026-12-15
- **状态唯一事实来源：`docs/review/decision-register.md`。本文件不独立维护状态。**
- 定义：`types` 包含 `decision` 且 `decision_status ∈ {proposed, pending-evidence}`。
- 规则：修改状态请改登记册，再刷新本视图；不得只改本文件。
- 说明：本视图**不含** `work-item`、`requirement-change`、`deferred` 项。这些去向见 §3。
- 推荐依据：`docs/review/gate-0-recommendations.md`（推荐不等于 Accepted）。

## 1. 已 Accepted，不重开

| 决策 | 内容 | 状态 |
| --- | --- | --- |
| PD-01 | v1 Vary 范围：AE-only + 非 AE Vary 旁路（RCP-01 已批准） | Accepted（2026-12-11） |
| PD-02 | M0 内容编码：方案 A，仅存储无 `Content-Encoding` 的响应；任何 CE 继续旁路；gzip 延后；`evidence_status=needed`（E-003 未完成，已接受证据缺口）（D57） | Accepted（2026-12-15） |
| PD-04 | 304 `Set-Cookie`：永不写入共享元数据；内部源站 304 不直接返回客户端，客户端收到缓存对象对应正常响应；仅允许附加到触发验证客户端最终响应（hop-by-hop 过滤）；后续 HIT 不得重现；`evidence_status=needed`（GTS 304 采样未完成，已接受证据缺口）（D57） | Accepted（2026-12-15） |
| PD-05 | 请求 `no-store`：接受现有读写旁路与非法请求 Cache-Control 保守旁路（D57） | Accepted（2026-12-15） |
| PD-07 | 未实现功能配置策略：D55 Best-Effort；所有 Cache 专属配置错误禁用 Cache + Warn，Tunnel 继续 | Accepted（2026-12-13） |
| PD-12 | qualified `private`：任何 private（含 qualified）整条不存（D57） | Accepted（2026-12-15） |
| PD-14 | 客户端条件请求：全旁路；缓存自发再验证独立处理（D57） | Accepted（2026-12-15） |
| PD-17 | 非法 Date：保留 fail-closed（缺失用接收时间，空/非法/多个旁路）；暂不自动补 Date；不宣称符合 RFC（D57） | Accepted（2026-12-15） |
| PD-18 | v1 平台范围：只承诺 Linux（含 WSL2 ext4）；Windows 禁用缓存 | Accepted（2026-12-12） |
| PD-19 | 404/410：方案 A，重新验证立即逻辑注销旧对象，不做负缓存，不采用 D9 两次确认；RCP-05 仍 draft（D57） | Accepted（2026-12-15） |
| D42（含 D42b） | 保留 Transport 默认行为；缺失/空 AE 旁路；变体 Key 保留 q 值与 wildcard 的规范化完整协商指令；CE 整链校验；存储 Transport 交付字节；HIT 二次校验失败按 MISS 回源；CL 一致性；`representation` 属 schema 版本 | Accepted |
| D43 | ConfigLayer + 字段级覆盖 + rules 整体替换 + 前置严格校验；JSON 重复键/严格小写/null 拒绝；空缓存文件 `{}`；CLI 仅显式 flag；反射同步测试 | Accepted |
| D44 | v1 规则匹配仅请求阶段属性；响应头规则条件 v2；响应头安全准入由 T3 独立执行 | Accepted |
| D6 | 原子提交与 generation | Accepted |
| D12 | Authorization/Cookie/Signature 默认旁路；Set-Cookie 不存储 | Accepted |
| D13 | 隐式 `Accept-Encoding` | Accepted |
| D50 | v1 缓存身份使用固定 scheme token（C1）；`X-Forwarded-Proto`/`URL.Scheme` 不决定 scheme；`keyDefaultPort=443`；`baseKeyVersion=v2` | Accepted（2026-12-11） |
| D51 | 上游基线切换为 cloudflared `2026.12.0` / commit `735442ba...` / Go `1.27.4`，取代 D1 | Accepted（2026-12-12） |
| D52 | T4 存储层设计冻结：Variant 独立文件、metadata allowlist、原子发布、none/sync、单进程恢复与租约、Linux v1 | Accepted（2026-12-12） |
| D17 | singleflight 语义 | Accepted |
| D32 | 配置变更需重启 | Accepted |
| STORE-004 / LIFE-001 | 启动恢复/关闭时零读写 | Accepted |

> 新证据若显示这些决策需要改变，必须新增 `Proposed` 决策并在 `docs/decisions.md` 记录 `Supersedes`；不得在待决事项或实现中静默改变。
>
> D16 已由 **D50** 取代。

## 2. 开放决策（6 项）

| ID | 主题 | decision_status | evidence_status | gate | 建议（不等于 Accepted） | 下一步 / 阻塞 |
| --- | --- | --- | --- | --- | --- | --- |
| PD-06B | 同源 Location 失效 | proposed | sufficient | none | v1 仅 target URI；同源 MAY 文档化不实现 | 批准后写需求 |
| PD-08 | 显式 hosts 是否必填 | proposed | needed | none | 启用时必填；关闭时可省略 | 需使用数据 + 迁移说明 |
| PD-09 | background refresh 范围 | proposed | sufficient | gate-0（decision, requirement-change） | M0 关闭；完整 v1 待定 | 由 RCP-02 修订需求 |
| PD-11 | 关闭窗口恢复 | proposed | needed | gate-0（decision, requirement-change, evidence） | a：清理恢复对象，不复用关闭前对象 | 由 RCP-03 修订 STORE-004 |
| PD-13 | 多行 AE | proposed | needed | none | 按 §5.3 顺序合并后严格解析；否则 BYPASS | 等 E-004 真实 Transport 测试 |
| PD-20 | YAML Anchor/Alias/merge key | proposed | needed | none | 用 yaml.v3 语义；merge key 属 YAML 1.1 扩展 | 需 yaml.v3 测试 |

**计数口径**：6 `proposed` + 0 `pending-evidence` = 6 开放决策。`PD-01` 已 `accepted`（B：AE-only）；`PD-02`、`PD-04`、`PD-05`、`PD-12`、`PD-14`、`PD-17`、`PD-19` 依据 M0-DEC-1（D57，2026-12-15）转为 `accepted`；其中 `PD-02`、`PD-04` 的 `evidence_status` 仍为 `needed`（E-003 未完成，按登记册 `evidence_gap_acceptance` 记录证据缺口，不宣称证据充分）；`PD-07` 已 `accepted`（D55）；`PD-15` 已 `accepted`（D50）；`PD-18` 已 `accepted`（D52：Linux-only）；`PD-10` 为 `deferred`；`PD-03`、`PD-06A` 是 work-item，`PD-16` 是需求/测试修正，均不计入。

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

| PD-09 | M0 vs v1 后台刷新 | 明确 M0 不含；完整 v1 保留或由 RCP-02 修订需求 |
| PD-11 | 关闭窗口恢复语义 | 选 a/b/c；选 c 由 RCP-03 修订 STORE-004 |
| PD-19 | 负缓存承诺 | 行为已由 M0-DEC-1（D57）选定方案 A：404/410 立即逻辑注销、无负缓存；RCP-05 仍 draft，需求文字修订仍需独立 RCP 审查（不表示 RCP-05 已批准或 requirements.md 已修改） |

### B 类：先取证据

PD-15 已由 **D50（Accepted，2026-12-11）** 解决：固定 scheme token（C1）；E-001 保留为信息性证据，不再是阻塞项。

### 修正项

| 项 | 性质 | 通过条件 |
| --- | --- | --- |
| PD-16 | correction | 由 RCP-04 按 D17 修正 CONC-001 验收文字；不创建新决策 |

**Gate 0 隔离原则：**

- 可继续：T-B1 JSON 严格化、T-B5 纯校验部分、T-C5 再验证请求构造、T-C6 HIT 响应纯函数、T-C3 的 Age/s-maxage/must-revalidate 部分、不涉及 Gate 0 段落的文档修订。
- 必须等待：缓存恢复（PD-11）、后台刷新（PD-09）、并发验收断言（PD-16 修正后）。PD-19 行为已 Accepted 方案 A（D57），但 RCP-05 仍为 draft，`requirements.md` 未修改；负缓存需求文字修订仍需独立 RCP 审查。PD-01 已 Accepted B（AE-only），完整 Vary 索引不属于 v1。

## 5. 使用提醒

- 本文件不是批准清单；`建议` 列不是 `Accepted`。
- 批准后必须回填 `decision-register.md`，并在 `docs/decisions.md` 新增/更新对应决策。
- 任何 PD 的 `decision_status=accepted` 需要 `approver`、`approval_date`、`links.adr`。
