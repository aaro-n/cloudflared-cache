# Phase D 冻结快照（2026-12-25）

- 基线：`main` @ `e938518fa22f75fec10186dba59f4352d2b100cf`（冻结点）
- 上游验证基线：`2026.12.2` / commit `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df` / Go `1.27.5`
- 本文件为未跟踪存档；不含代码改动；冻结后未做任何 commit / push / tag / 远端操作。

## 1. 冻结点工作区状态

- 修改文件 25 个（`git diff --stat`：+240 / −83），未跟踪新增 7 个：
  `cache/f022_request_no_cache_test.go`、`cache/fuzz_parsers_test.go`、`cache/head_semantics_test.go`、
  `cache/pd06a_fault_test.go`、`cache/pd06a_journal_test.go`、`cache/store_invalidate_mark.go`、`cache/store_invalidation_journal.go`
  （另有空残留文件 `failed`，未动）
- 未做任何 Git 写操作；代码以工作区形态冻结，由维护者按本快照与实际 diff 验收后自行提交。

## 2. 代码冻结内容（Phase B→D.2 累积）

1. PD-06A 失效完整性：reader 屏障、metadataRemovals 互斥标记、双失败 body 营救、
   journal 持久化失效意图（`store_invalidation_journal.go`）、恢复侧强制再验证并清除可满足记录。
2. 请求 `Cache-Control: no-cache` 强制同步再验证（复用 T7）。
3. candidaterecord 依赖安全升级（klauspost/compress v1.20.2，GO-2026-6865）。
4. 文档对齐：PD-01 状态、F-022/F-028 分类、AGENTS/testing/upstream-maintenance 基线（2026.12.2 / Go 1.27.5）、
   RFC/NGINX 对照表（feature-status §6）。

## 3. 冻结点验证记录（全部实际执行）

- Cache 全量 / `-race` / vet：PASS；覆盖率 85.2%（阈值 >70%）
- Cloudflared 集成（8 包，`-skip TestConcurrentRequestsToSameDst`）：PASS
- journal 测试组 8/8 PASS，`-count=10` 稳定；fuzz 6 target × 10s PASS
- `./scripts/verify.sh 2026.12.2`（VERIFY_SKIP_ASSEMBLE=1，EXPECTED_UPSTREAM_COMMIT=73fc76df…）：verify OK
- govulncheck：`./cache/...` 0 漏洞；candidaterecord 修复后 0；全模块代码可达 0
- 文件规模门禁：OK；补丁边界：OK（清除 coverage.out 残留后）

## 4. 发布状态对账（第一手只读证据，2026-12-25 查询）

### 4.1 远端事实

| 查询 | 结果 |
| --- | --- |
| GitHub Releases API（第一方读取） | 空列表 `[]` |
| GitHub Tags API（第一方读取） | 空列表 `[]` |
| GHCR `tags/list`（匿名 token 只读） | 仅 `["test"]` 存在 |
| GHCR manifest 探测 | `v0.1.0` 404、`v0.1.0-rc.1` 404、`latest` 404、`test` 200 |
| Actions runs（全库，共 110 个 run） | 2026-12-23..24 窗口共 **38 个 run 全部存在**：`51378308090`(test-image #35, success)、`51379496933`(candidate-image #1, success)、`51381240541`(promote-release #1, **failure**)、`51383614485`(promote-release #2, success)、`51378328818`(ai-gate-check #6, success)、`51384616707`(upstream-check #2, success)、`51363200331`(upstream-check #1, success)、`51489207379`(pipeline #1, success)、`51490067471`(pipeline #2, success) 等 |

### 4.2 对账结论

- **Actions 历史真实存在**：文档引用的 run ID 与实际记录逐条吻合，包括 promote-release #1 失败 + #2 恢复成功
  的完整序列，与 feature-status.md 记录的"首次 Promote 失败后按幂等 `mode=recover` 重验通过"一致。
- **但远端 Release/tag/GHCR 正式镜像当前不存在**。结合 D64 发布语义（Release 为不可变、无删除路径），
  最可能的解释是：**Release/tag/正式镜像曾被人工删除或仓库被重置过**，仅 Actions run（GitHub 不提供 run 删除的
  常规入口）残留为证。次可能解释为发布产物曾在测试仓库短暂存在后被清理。无论哪种，本地无法进一步裁决。
- 由此，**0.1.0 正式发布需要按 D64 流程全新 bootstrap**，不能再沿用 2026-12-23 的产物。运行记录可作为
  "流程曾经完整走通过一次"的参考，但不等于当前正式发布已存在。

### 4.3 维护者需执行（外部操作，本地 AI 未授权）

1. 确认 2026-12-23 的 Release/tag/正式镜像去向（删除 / 重置 / 其他），决定是否需要记录事故说明。
2. 按 D64 序列全新启动首次发布：
   `tag v0.1.0 → 发布正式 GitHub Release → release:published 触发 candidate → promote 审批 → 正式 OCI tag / latest`。
3. 发布成功后统一修正五份文档的"历史记录称…（2026-12-25 对账待核实）"标注，指向新的发布证据。

## 5. 外部验证清单（冻结后仅剩事项）

| 项 | 状态 | 说明 |
| --- | --- | --- |
| D64 首次正式发布 bootstrap | 待维护者执行 | 见 §4.3 |
| 2026-12-23 发布产物去向裁决 | 待维护者执行 | Actions 记录在，产物不在 |
| T13 GoToSocial | 未执行 | `/assets` smoke + `/fileserver` 零读写 |
| D58 VPS | 未执行 | 三态标头、日志脱敏、降级恢复 |
| ShellCheck/Trivy/Grype/actionlint | 未安装 | 工具缺失，不冒充 PASS；govulncheck 已本地通过 |

## 6. 0.1.0 准入判断

`READY WITH EXTERNAL VALIDATION PENDING`——代码与本地验证冻结完成，无已知代码级缺陷；
剩余全部为外部验证事项（发布 bootstrap、真实环境验证）。
