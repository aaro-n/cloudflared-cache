# 功能状态总表与范围收敛记录

- 日期：2026-12-25（初版 2026-12-17；已增补 D58、2026-12-23 发布验证、2026-12-24 D62 统一 pipeline、2026-12-25 D63 pipeline 边界修正、D64 正式发布入口/定时更新边界、D65 旧镜像自动基线与 PD-06A target URI 失效）
- 盘点基线：分支 `t6-integration`；2026-12-24 文档同步基线为 `ad8848a`（当前本地提交与工作区以 `git log`/`git status` 为准；2026-12-17 初版基线 `f7a0c0a` + 未提交工作区保留为历史盘点记录）
- 性质：项目当前功能范围的权威状态汇总；不修改任何 Accepted 决策正文，不替代独立验收记录、CI 日志或真实环境证据。
- 范围决定：**0.1.0 只覆盖已实现功能及其验收/发布证据；尚未实现的计划产品功能统一标记 `Abandoned`。发布与验收验证工作（真实 CI、GHCR 镜像构建/推送/Digest、Release 流程等）不标 `Abandoned`，统一列为 `Pending`。**

## 1. 状态定义

| 状态 | 含义 |
| --- | --- |
| `Implemented` | 实现代码存在，且对应测试通过 |
| `Implemented / Pending Review` | 实现和测试已有证据，但独立复审或最终验收尚未通过 |
| `Implemented / VPS Validation Pending` | 实现、测试与独立复审/定点修复已完成，待 VPS 真实环境验证 |
| `Accepted` | 已正式验收（有验收记录或明确验收结论） |
| `Partially Implemented` | 只有部分实现，不能作为完整功能交付 |
| `Abandoned` | 尚未实现的产品功能/扩展，决定不再纳入项目范围 |
| `Pending` | 已规划但尚未执行的验收、质量门禁或发布验证工作；不是未实现产品功能，不得标 `Abandoned` |
| `Blocked` | 必须交付的工作存在真实阻断，不能冒充完成 |

## 2. 本次盘点与验证证据

只读盘点范围：`docs/`、`cache/`、`scripts/`、`patches/`、`.github/workflows/`、`Dockerfile`、`upstream.lock`。

2026-12-17 本地验证（在 `/tmp` 临时副本中把当前 `cache/` 复制到 `.build/2026.12.0` 模块后执行，不修改仓库代码或 `.build`）：

| 命令 | 结果 |
| --- | --- |
| `GOTOOLCHAIN=go1.27.4 go test -count=1 ./cache/...` | PASS |
| `GOTOOLCHAIN=go1.27.4 go test -count=1 scripts/buildmanifest/main.go scripts/buildmanifest/main_test.go` | PASS |
| `GOTOOLCHAIN=go1.27.4 go test -count=1 scripts/imageidentity/main.go scripts/imageidentity/main_test.go` | PASS |
| `GOTOOLCHAIN=go1.27.4 sh ./scripts/test-ci-scripts.sh` | PASS（CI helper 脚本测试：OK） |
| `./scripts/check-decisions.sh` | PASS |
| `GOTOOLCHAIN=go1.27.4 go run ./scripts/filesize/main.go` | OK（20 个 warning，无 FAIL） |

2026-12-17 初版盘点时未执行真实 GitHub Actions、真实 Registry/镜像构建推送/Release、GoToSocial 真实环境与采样/证据采集。后续历史记录称已补取证（§4.2）：2026-12-23 完成真实 GitHub Actions、GHCR 构建/推送/Digest、Candidate → Promote → Immutable Release 与只读 upstream-check 首次远程验证（2026-12-25 对账发现远端无 Release/tag，降级为待核实，见 §4.2a）；2026-12-24 完成 D62 统一 pipeline 的 push main 与 manual latest 远程验证（2026-12-25 D63 移除 latest 自动/手动直接发布路径；D64 修正正式发布入口与定时更新边界：`release: published` 触发 Candidate 并经 `release-promotion` 审批后写正式 tag/Release/latest，移除手动 `mode=candidate`；`schedule` 解析最新正式 Release，在 `latest` 镜像存在且上游 stable 变化且 verify+AI gate 通过后直接发布跟随上游的 `latest` 与 `v<CF>-<PROJECT>`/时间戳标签，不碰正式项目 tag/Release，不经过 Environment；D63/D64 修正均尚未远程验证）。**仍未执行**：GoToSocial 真实环境（T13）、D58 VPS 真实环境验证、Docker 容器部署/真实 daemon 验证、漏洞扫描与外部采样（E-002/E-003 不在 0.1.0 范围）。上述未执行项不得表述为已验证。

### 2.1 T7 实现证据核实（2026-12-17 只读检查）

- **实现文件与范围**：`cache/revalidate.go`（304 合并、请求快照与重建、条件/无条件请求构造、200 再验证 tee Body、最终响应头构建）、`cache/engine.go`（再验证编排、客户端条件请求旁路、expected-generation 200 替换、304 退休与损坏分类、无条件回退）、`cache/store_lease.go`、`cache/store_capacity.go`、`cache/store_stream.go`、`cache/store_reader.go`、`cache/store_evict.go`、`cache/store_recover.go` 的配套改动。
- **测试文件与结果**：`cache/t7_request_test.go`（13 个测试函数）、`cache/t7_304_test.go`（8）、`cache/t7_error_test.go`（17）、`cache/t7_generation_test.go`（16）、`cache/t7_lock_test.go`（4），共 **58 个顶层测试函数**（2026-12-24 复核；此前记录为 59，按当前文件计数更正）；2026-12-17 在临时副本执行 `GOTOOLCHAIN=go1.27.4 go test -count=1 -run '^TestT7' -v ./cache/`，全部 `PASS`（`ok github.com/cloudflare/cloudflared/cache`）。
- **阶段 7 TDD 红灯证据**：`docs/review/t7-implementation-plan.md` / `t7-test-matrix.md` 明确记录阶段 7 测试在实现前编写，但**未保留独立红灯输出**；该 TDD 验收偏差仍保留，不能用 FIX-1/2/3 的红灯/绿灯记录倒推补齐。阶段 1–6 与 FIX-1/2/3 有红灯/绿灯记录；M0-ACC-1 锁门禁四个测试首次运行为 `baseline pass`。
- **验收状态**：2026-12-17 最终独立只读复审通过，结论 **`Accepted`**（批次 A/B 修复后未发现 P0/P1）。阶段 7 TDD 红灯证据缺失保留为过程偏差/验收偏差（P3 留档），不再是未关闭的验收条件。PD-02/PD-04 外部采样不属于 0.1.0 范围、不再是 0.1.0 交付阻断（见 §4.1），但缺失证据不得声称已取得。

## 3. 已实现 / 已验收功能

| 功能 | 状态 | 实现与测试证据 | 说明 / 边界 |
| --- | --- | --- | --- |
| 配置/引擎骨架、默认关闭与透传（T1） | `Implemented` | `cache/config.go`、`cache/engine.go`、`cache/env.go`、`cache/rules.go`、`cache/yaml.go`、`cache/layer.go`；`cache/config_test.go`、`env_test.go`、`rules_test.go`、`yaml_test.go`、`layer_test.go`、`engine_test.go` | 关闭时不改变请求/响应/错误；当前测试通过；无独立验收文档 |
| T2 Base Key、规则匹配、请求安全准入 | `Implemented` | `cache/key.go`、`cache/matcher.go`、`cache/policy.go`；`key_test.go`、`matcher_test.go`、`policy_test.go` | 含 D50 固定 scheme 身份（`keyDefaultPort=443`、`baseKeyVersion=v2`）；独立复审记录见 `docs/review/t2*-independent-review.md` |
| T2b Vary 运行时身份 | `Implemented` | `cache/variant_runtime.go`、`cache/vary.go`；`variant_runtime_test.go`、`vary_test.go` | AE-only 变体身份；不包含完整 Vary 候选索引 |
| T3a 响应准入 | `Implemented` | `cache/response_admission.go`、`cache/cachecontrol.go`；`response_admission_test.go`、`cachecontrol_test.go` | 三态判定、CE 旁路、Trailer pending；独立复审无 High |
| T3b Freshness/Age | `Implemented` | `cache/freshness.go`；`freshness_test.go`、`freshness_age_test.go` | 优先级与 RFC 9111 年龄计算；独立复审通过 |
| T3c 响应头过滤与快照 | `Implemented` | `cache/response_headers.go`、`cache/response_snapshot.go`；对应测试 | 过滤 hop-by-hop/代理头、Trailer 与帧格式校验；独立复审通过 |
| T3d Engine 响应管线接线 | `Implemented` | `cache/pipeline.go`、`cache/engine.go`；`pipeline*_test.go` | 管线接入、时钟采样、panic fail-open；独立复审通过 |
| T4a–T4f 存储、恢复、租约、容量与崩溃注入 | `Implemented` | `cache/store_schema.go`、`store_layout.go`、`store_fs.go`、`store_index.go`、`store_recover.go`、`store_scan.go`、`store_lease.go`、`store_reader.go`、`store_capacity.go`、`store_evict.go`、`store_disk_*.go`、`store_lifecycle.go`；`store_*_test.go`、`store_crash_test.go`、`store_t4f_scope_test.go` | 依据 D52；`docs/verification.md` 记录 T4a–T4f 本地验证；当前 `cache` 测试通过；无独立验收文档 |
| T5 单请求 MISS 流式写入 | `Accepted` | `cache/tee.go`、`cache/store_stream.go`、`cache/store_staged.go`、`cache/engine.go`；`t5_test.go`、`t5_edge_test.go` | 文档记录 T5 于 2026-12-12 已实现并验收（`docs/verification.md`、`docs/implementation-plan.md`）；无独立 `docs/acceptance` 文档 |
| T5b Store 生产生命周期集成 | `Accepted`（独立复审 2026-12-17；P2/P3 非阻断后续项） | `cache/engine_store.go`、`cache/engine.go`、`cache/close_bounded.go`；`engine_store_test.go`、`close_bounded_test.go`；`patches/0004`、`0005`、`0006` | 批量独立复审未发现 P0/P1；P2/P3：Orchestrator/StartServer 关闭接线自动化测试、Engine.Close 停止 sampler（本轮已修复）、关闭期 metadata 快照注释澄清留作后续 |
| T6 HIT + MISS singleflight | `Accepted`（独立复审 2026-12-17；P3 留档） | `cache/hit.go`、`cache/hit_body.go`、`cache/flight.go`、`cache/engine.go`、`cache/tee.go`、`cache/store_reader.go`；`t6_test.go`、`t6_unit_test.go`、`t6_edge_test.go`、`t6_matrix_test.go`、`t6_panic_test.go` | 修复 leader panic 完成通知、短读损坏日志，并补齐 T6-003/008/009/010/012/013/032/033/036/040/042/051 补测；独立复审未发现 P0/P1；P3：部分矩阵项间接覆盖、T6-040 仅断言持久化字节、maybeTee 自身 panic 未直接注入测试 |
| PD-06A 非安全方法 target URI 失效（RFC 9111 §4.4） | `Implemented`（2026-12-25 本地 verify/race/vet 通过；失效完整性加固：reader 屏障、删除失败/重启复活/双失败 body 营救/journal 持久化失效意图均已修复并测试） | `cache/engine_invalidate.go`、`cache/store_invalidate.go`、`cache/store_invalidate_mark.go`、`cache/store_invalidation_journal.go`、`cache/engine.go`、`cache/store_stream.go`、`cache/store_capacity.go`、`cache/store_lease.go`、`cache/store_recover.go`；`cache/pd06a_invalidation_test.go`、`cache/pd06a_race_test.go`、`cache/pd06a_logging_test.go`、`cache/pd06a_store_test.go`、`cache/pd06a_fault_test.go`、`cache/pd06a_journal_test.go` | 非安全方法收到 2xx/3xx 后失效 target URI 的全部 AE 变体并 bump generation；失效在同一临界区完成 reader 屏障（多 variant 失效进行中并发 GET 不得命中未处理变体）后，先以原子整体交换持久化失效意图（单一 journal 文件，严格校验、损坏即恢复 fail-closed、写失败则 store 降级旁路不退回非持久化行为）再互斥持久化 must-revalidate 标记后物理删除；标记+删除双 I/O 失败时营救删除 body；三重失败+崩溃于重试前时，恢复按 journal 强制匹配 entry 再验证并持久化标记、清除可满足记录（并发新 generation 至多多付一次条件请求，不误内容）；残余窗口仅剩磁盘同时拒绝 journal/标记/删除/body 四类操作（整体磁盘故障，store 已降级）；4xx/5xx/网络错误不失效；不按 `Location`/`Content-Location` 扩展（PD-06B 仍 `Abandoned`）；在途 MISS 与 200 再验证被 fence；日志含 `cache_invalidate` 静态事件且不含路径/query |
| T7 条件再验证（304/200/404/410/retired ledger） | `Accepted`（最终独立复审 2026-12-17；P2/P3 留档） | `cache/revalidate.go`、`cache/engine.go`、`cache/store_lease.go`、`cache/store_capacity.go`、`cache/store_stream.go`、`cache/store_reader.go`、`cache/store_evict.go`、`cache/store_recover.go`、`cache/store_lifecycle.go`；`t7_*_test.go`（含 `t7_lock_test.go`）、`maintenance_production_test.go` | 退休回收已接入生产路径；批次 A 将普通 bodyRetry、trashRetry 与 ENOSPC/EDQUOT writable 恢复接入 `tryProductionMaintenance`（退休/reader 释放/下一次写预留触发，复用 maintainMu/claim，无后台 goroutine），并新增生产触发测试；最终独立复审未发现 P0/P1；阶段 7 TDD 红灯证据缺失保留为过程偏差（P3） |
| F8 损坏缓存检测与安全失效 | `Accepted`（独立复审 2026-12-17；P3 留档） | `cache/f8_*_test.go`、`cache/f8_metadata_test.go` 与 `cache/hit.go`、`cache/store_reader.go`、`cache/store_lease.go` 等修复 | 测试覆盖大小不匹配、短读（含静态日志）、缺失 Body、损坏 metadata、同/跨 generation 区分、generation-safe 失效、并发损坏命中与回源；独立复审通过；P3：非 ENOENT open/metadata IO 错误分类与部分并发失效直接调用 helper 未直接测试 |
| D55/F1 Cache Best-Effort 降级与未实现能力显式拒绝 | `Accepted`（最终独立复审 2026-12-17；P3 证据边界保留） | `cache/setup.go`、`cache/unsupported.go`、`cache/close_bounded.go`、`cache/log_redact.go`、`cache/config_field.go`、`cache/config_file.go`、`cache/env_apply.go`、`cache/sample_observe.go`、`cache/sample_lifecycle.go`、`cache/engine_store.go`；`d55_besteffort_test.go`、`setup_test.go`、`unsupported_test.go`、`unsupported_sources_test.go`、`close_bounded_test.go`、`d55_sampler_test.go` | D55 决策 Accepted；批次 B 让 `Engine.Close` 在 ctx 约束下等待 sampler 退出（无 deadline 时 5s 上限），停止后 tick 不再写快照，stop 保持幂等；测试证明 Close 返回时已退出及超时语义；Cloudflared 自身配置 fail-fast 已用组装二进制验证；最终独立复审未发现 P0/P1；Orchestrator 关闭集成测试仍受 B-4 约束保留为 P3 证据边界；2026-12-26 实机证据：`store_init_failed`/`config_unreadable`/`config_invalid` 三类降级路径在真实容器环境验证（`docs/verification.md` 同日条目） |
| CFG-006 / D56 配置来源接线（主配置 `cache:`、独立文件、env、CLI 文件选择、日志脱敏） | `Accepted`（独立复审 2026-12-17；保留证据边界） | `cache/config_field.go`、`cache/config_file.go`、`cache/env_apply.go`、`cache/setup.go`、`cache/yaml_node.go`、`cache/yaml.go`、`cache/env.go`、`patches/0002-config.patch`、`0005`、`0006`；`cfg6_*_test.go`、`cfg6_wiring_test.go`、`p31_log_path_test.go`、`p32_config_field_test.go` | 补 C6-MC-10 解码镜像、`SetupWithSources → Engine.Config/StoreReady` 优先级接线测试，并以组装二进制验证非法主 YAML 与重复 `cache:` fail-fast（退出码 1）；独立复审通过；证据边界：`ReadConfigFile → Configuration.Cache → SetupWithSources → prepareTunnelConfig` in-process 端到端测试受 CFG6 B-4 约束未新增，保留为 P3 |
| D58 诊断可观测性（`X-Cloudflared-Cache` 三态与静态结构化日志） | `Implemented / VPS Validation Passed`（2026-12-26 实测通过；正式 `Accepted` 待生产实测复核） | `cache/observability.go`、`cache/engine.go`、`cache/hit.go`、`cache/revalidate.go`、`cache/engine_store.go`、`cache/store_stream.go`、`cache/store_capacity.go`、`cache/store_recover.go`、`cache/config.go`、`cache/env.go`、`cache/yaml.go`、`cache/layer.go`、`cache/config_field.go`；`observability_test.go`、`cfg6_env_test.go`、`pipeline_passthrough_test.go` | D58 于 2026-12-18 批准并实现：默认开启三态标头（`status_header` 可独立关闭、清理源站伪造同名头、不落盘）；补齐 store ready/close、存储只读/恢复、再验证、响应未存储与写入结果日志；不恢复 T10 `X-Cache`/旧 `x_cache_header`。独立复审结论 `PASS WITH FINDINGS`（无 P0/P1）；P2-1（304 刷新写入失败缺少具体分类）与 P2-2（源站读错误、304 本地复制错误误记为 `client_closed`）已修复，选定 P3（重复 Store 初始化 WARN、203 再验证日志、未使用日志辅助函数）已处理；定向回归与完整本地验证通过，修复后未再次独立复审；2026-12-26 VPS 实测通过（三态标头/关头/请求级与生命周期日志/降级路径等，验证记录 `docs/verification.md` 同日条目，证据 `docs/acceptance/vps-evidence-2026-12-26/`）；正式 `Accepted` 待 1-2 个月生产实测复核 |
| ACC-2A E-003 PD-02/PD-04 外部采样方案 | `Accepted`（仅方案） | `docs/review/e003-pd02-pd04-sampling-plan.md`（2026-12-16 接受为方案） | 仅方案 Accepted；采样执行不在 0.1.0 范围且非交付阻断（见 §4.1），不表示 E-003 证据已取得 |
| ACC-2B-1 Build Identity Injection | `Accepted` | `docs/acceptance/ACC-2B-acceptance.md` §3；`cache/sample_stats.go`（`buildVersion`/`buildRevision`）与 `cache/sample_stats_test.go`；workflows 的 `-ldflags -X` 注入 | 静态/单元测试已验收；首次真实 Actions/镜像执行随后于 2026-12-23 验证（见 §4.2） |
| ACC-2B-2 Build Input Manifest | `Accepted` | `docs/acceptance/ACC-2B-acceptance.md` §4；`scripts/buildmanifest/main.go` + `main_test.go`；`scripts/assemble.sh`、`patches/series`；workflows | 本地测试通过；首次真实 CI/发布验证于 2026-12-23 完成（见 §4.2） |
| ACC-2B-3 Image Identity（OCI labels、manifest/config digest；历史验收为 `image-identity-record-v1`，现行实现为 `image-identity-record-v2`） | `Accepted` | `docs/acceptance/ACC-2B-3-acceptance.md`；`scripts/imageidentity/main.go` + `main_test.go`；`scripts/image-identity.sh`；workflows；`Dockerfile` | 独立只读复审通过（2026-12-17）；首次真实 GitHub Actions/Registry/构建推送/Release 于 2026-12-23 验证（见 §4.2）；历史验收版本为 `image-identity-record-v1`，现行 Candidate/Test workflow 与校验使用 `image-identity-record-v2` |
| `imageidentity` 工具 | `Accepted`（随 ACC-2B-3） | `scripts/imageidentity/main.go`、`scripts/imageidentity/main_test.go` | 本地 `go test` 通过；真实 CLI/Push/Registry 证据边界按 ACC-2B-3 |
| 构建身份记录（`build-input-manifest-v1`） | `Accepted`（随 ACC-2B-1/2） | `scripts/buildmanifest/main.go` + `main_test.go`；workflows `write → build → finalize → verify` | 本地测试通过；真实 Actions 未验证 |
| 镜像身份记录（历史 `image-identity-record-v1`；现行 `image-identity-record-v2`） | `Accepted`（随 ACC-2B-3；现行实现为 v2） | `scripts/imageidentity/main.go`（`record`/`verify-record`）；`scripts/image-identity.sh`；`docs/acceptance/ACC-2B-3-acceptance.md` | 历史验收记录保留 v1 事实；当前 workflow/校验使用 `image-identity-record-v2`；记录不是数字签名；真实 Registry/push 执行未验证 |
| identity bundle（`SHA256SUMS` + manifest + record + binary） | `Accepted`（随 ACC-2B-3） | `scripts/imageidentity/main.go`（`verify-bundle`）、`scripts/image-identity.sh`、`scripts/test-ci-scripts.sh` | 本地 fake docker/gh 集成测试通过；真实 Release 未验证 |
| Test / Candidate / Promote workflow 绑定 | `Accepted`（代码/本地契约测试；2026-12-23 首次远程验证声明于 2026-12-25 对账降级为待核实，见 §4.2a） | `.github/workflows/pipeline.yml`、`scripts/test-ci-scripts.sh`、`scripts/test-ci-release-workflow.sh`、`scripts/test-ci-candidate-workflow.sh`、`scripts/test-ci-ancestry-git.sh`、`scripts/test-ci-pipeline.sh`、`docs/acceptance/ACC-2B-acceptance.md`、`ACC-2B-3-acceptance.md` | 2026-12-24 统一为单一 `pipeline.yml`（precheck/ai-gate/verify/publish/candidate/prepare/release），取代原 test-image/candidate-image/promote-release/upstream-check/ai-gate-check；2026-12-25 D63 移除 `publish-latest`/`mode=latest`，D64 改为 `release: published` 触发 Candidate、移除手动 `mode=candidate`、`schedule` 验证通过后直接发布跟随上游的镜像标签；含 release tag/ref/身份边界、Promote main-ancestry 与双阶段 image/project repository 绑定；2026-12-23 首次远程验证通过（test-image `51378308090`、candidate-image `51379496933`、promote-release `51381240541`/recover `51383614485`）；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留，删除前最后 schedule run `51764858493` 失败且无写入）；详细证据见 §4.2 |
| 旧镜像自动基线与 AI 兼容性证据（D65） | `Implemented`（本地契约测试；真实 AI gate 于 2026-12-25 run `51743549394` 暴露项目 diff 截断，修复后待远程复验） | `scripts/candidaterecord/upstream_inspect.go`、`scripts/pipeline-precheck.sh`、`scripts/project-change-summary.sh`、`scripts/ai-compat-evidence.sh`、`scripts/ai-compatibility-gate.sh`、`scripts/test-ci-ai-evidence.sh`、`.github/workflows/pipeline.yml` | test 读旧 `:test`，正式发布/定时读旧 `:latest`（schedule 无 `:latest` 仍跳过）；旧镜像仅作 AI 评测输入，不参与 test/手动发布的构建跳过；首次/缺失/不完整→只评当前版本（schedule 不完整 fail-closed），读取/格式错误 fail-closed；有基线时 AI 获得 CF 变更摘要 + 项目 commit diff（patch 摘要仅取 cache/patches 生产源码，测试文件保留在 files/commits）+ 当前目标上下文，无基线时获得当前目标上下文；超限/截断 fail-closed |
| 统一 pipeline 与正式发布/定时更新边界（D64，修订 D63 第 2–4 条） | `Implemented`（本地契约测试）；D63/D64 改动未远程验证 | `.github/workflows/pipeline.yml`、`scripts/pipeline-precheck.sh`、`scripts/resolve-project-release.sh`、`scripts/test-ci-pipeline.sh`、`scripts/test-ci-build-flow.sh`、`scripts/test-ci-ai-gate.sh`、`scripts/test-ci-resolve-release.sh` | test 仅由 push main/manual test 触发（无 schedule；旧 `:test` metadata 仅作 D65 AI 基线输入，不参与构建跳过），顺序 precheck → verify（组装/基础测试/构建）→ AI gate → 发布 `:test`；PR 只 verify；正式发布以 Git tag `v<project.version>` 为标准且必须先有已发布正式 Release，`release: published`（Draft/Pre-release 跳过；正式 OCI tag 已存在则 `formal_image_exists` 跳过）经 precheck → verify → AI gate → Candidate Pre-release，Promote 经 `release-promotion` Environment 审批后写正式 OCI/Git tag、Release 并更新 `latest`；已移除手动 `mode=candidate`；`schedule` 通过 `resolve-project-release.sh` 解析最新正式项目 Release（无则 `no_project_release` 跳过且不访问 GHCR/上游），读取 `latest` 镜像 metadata（无则 `no_latest_image` 跳过），上游 tag+SHA 未变则 `skip_unchanged`，变化经 verify → AI gate 通过后直接发布跟随上游的 `latest`、`v<CF>-<PROJECT>`、`v<CF>-<PROJECT>-<BUILD_TIME>`、`<BUILD_TIME>`（`publish-upstream`，不创建正式项目 tag/Release、不经过 Environment，与 `release` 共享 `ghcr-latest-push` 互斥并在写入前复查 latest channel/上游漂移）；其他 Registry/鉴权/格式错误 fail-closed；已移除 `publish-latest`、`mode=latest`；`promote`/`recover` 的 `release` 仍经审批，已发布 recovery 对 `latest` 只读校验不回滚，手动 Release-first promote 使用 guarded `update-latest`；不重写既有 `v0.1.0`。历史远程验证（D62）：push main run `51489207379` 仅 precheck/verify/ai-gate/publish 成功；manual latest run `51490067471` 推送 latest 四标签（现已被 D63/D64 移除该路径）；正式 `v0.1.0` OCI digest `sha256:e8e0d414...`、Git tag 与 Release 未变 |
| 独立日志配置（CFG-010）与站点规则目录（CFG-011） | `Implemented`（2026-12-26 本地 verify/race/vet/集成通过 + VPS 实测通过；stderr/text 变体与日志轮转未覆盖，轮转随生产实测） | `cache/logging_config.go`、`cache/sites.go`、`cache/config.go`、`cache/layer.go`、`cache/env.go`、`cache/config_field.go`、`cache/setup.go`、`cache/engine.go`、`cache/engine_store.go`；`cache/logging_config_test.go`、`cache/logging_canary_test.go`、`cache/sites_test.go`；设计 `docs/review/log-sites-config-design.md` | 日志 level/output/file/format 四字段独立覆盖（默认全继承，Default<主配置<独立文件<env 逐字段；日志变量不构成请求来源；`format` 显式需配显式 `output`；`level: debug`+继承输出有静态 WARN（cloudflared writer 层过滤）；文件输出回退安全、随 Close 关闭）；金丝雀验收覆盖全部输出通道（DEBUG 级哨兵不泄漏）；站点目录 ASCII 序、拒符号链接、扁平 schema 与 TUNNEL_CACHE_RULES 一致、站点规则优先级最低、仅启动加载；不实现可配置字段过滤引擎与访问日志事件（设计文档 §7.3/§7.4 裁决）；2026-12-26 VPS 实测：日志通道分离（docker logs vs 文件 JSON）、file+json 输出、sites 加载顺序/禁用规则/负向×3（证据已归档） |
| 只读 upstream-check 定时检查与 Workers AI 兼容性门禁 | `Implemented`（本地实现与离线测试；2026-12-23 首次远程验证声明于 2026-12-25 对账降级为待核实，见 §4.2a；2026-12-24 由 D62 统一到 pipeline） | `scripts/upstream-watch.sh`、`scripts/check-project-release.sh`、`scripts/ai-compatibility-gate.sh`、`scripts/ai-gate-validate.sh`、`scripts/ai-gate-lib.sh`、`scripts/upstream-change-summary.sh`、`scripts/candidaterecord/upstream_inspect.go`；`scripts/candidaterecord/upstream_inspect_test.go`、`scripts/test-ci-upstream-watch.sh`、`scripts/test-ci-ai-gate.sh` | 2026-12-23 只读验证证据保留（`ai-gate-check` PASS run `51378328818`，`no_project_release` run `51363200331`，`skip_unchanged` run `51384616707`）；2026-12-24 起 schedule 由统一 pipeline 接管；D64 确定：无正式 Release 跳过；上游变化且 verify+AI gate 通过后直接发布跟随上游的镜像标签（不发正式 tag/Release、不经过 Environment）；正式 tag/Release 仍禁止自动写入；AI 输出仅 `PASS`/`BLOCKER`/`UNCERTAIN` |

## 4. 已放弃（Abandoned）功能

| 功能 / 计划项 | 状态 | 放弃原因 | 处理 |
| --- | --- | --- | --- |
| ACC-2B-4 运行时容器身份验证（Docker 容器及文件系统身份链、§5.4 路径无符号链接证明、WP2–WP5） | `Abandoned` | 0.1.0 不需要验证用户部署后的 Docker 容器及其文件系统；原设计仍存在 Docker Archive API 无法证明路径无符号链接的 P1 阻断，继续研究没有当前产品需求。 | 保留 `docs/review/acc-2b-4-runtime-identity-design.md` v1–v16 全部历史草案；不冻结、不实施、不采集 Docker Engine fixture、不解决 §5.4、不启动 WP2–WP5。 |
| ACC-2C、ACC-2D | `Abandoned` | 后续阶段，仓库中无设计、实现、测试或验收记录；不属于 0.1.0 范围。 | 不再启动；仅保留既有引用作为历史记录。 |
| T8 Grace / Keep / stale serving / 后台刷新 / `use_stale` | `Abandoned` | 未实现；0.1.0 只做受控试点，不交付 stale/后台刷新；显式 stale 配置按 D55/PD-07 触发 `config_unsupported`。 | 保留设计文本；不再实现；配置继续显式拒绝。 |
| T9 主动 PROBE / EDF / 无 Validator SHA-256 周期性探测 | `Abandoned` | 原已 Deferred from v1，现不再纳入项目范围；无实现/测试。 | 保留设计文本；不实现；显式 probe 配置继续被拒绝。 |
| T10 Admin / PURGE / BAN / 完整指标 / X-Cache 响应头 | `Abandoned` | 未实现；0.1.0 不提供管理面、PURGE/BAN、完整 metrics 或 X-Cache；显式相关配置按 D55 禁用 Cache + Warn。 | 保留设计文本；结构化日志与脱敏已实现并单独计入；其余不再实现。 |
| T12 每日自动上游同步 PR（检测→组装→开 PR） | `Abandoned` | 未实现的基础设施自动化，不属于 0.1.0 产品范围；本地 detection/assemble/patch-boundary/file-size 脚本与镜像工作流已存在。 | 不再实现；保留现有脚本与工作流代码。 |
| T14 `Cloudflare-CDN-Cache-Control` 注入（D21） | `Abandoned` | 未实现；显式 `cloudflare_ttl` 配置当前按 D55/PD-07 触发 `config_unsupported`；不属于 0.1.0。 | 保留设计文本；不再实现；配置继续显式拒绝。 |
| T15 / D34 TTL 模式增强、D35 自定义 cache key 白名单、D36 本地 Admin 规则接口 | `Abandoned` | 仍为 Proposed/未实现，属于后续规则模型扩展；不在 0.1.0。 | 保留 ADR 历史状态；不再实施。 |
| D30 Range/206 v2 | `Abandoned` | Deferred 且未实现，不在 0.1.0。 | 保留决策历史；不实现。 |
| 其他未决/延期决策项：PD-06B、PD-08、PD-09、PD-10、PD-11、PD-13、PD-20 | `Abandoned` | 对应产品功能未实现且不在 0.1.0 范围；保留 Decision Register 的状态与理由作为历史，不再推进实现。 | 不修改登记册机器状态字段；不再启动实现；见 `docs/review/pending-decisions.md` 顶部范围说明。 |
| SBOM 自动生成 | `Abandoned` | 没有当前 0.1.0 需求；无实现/测试。 | 不实现、不声明具备该能力；保留文档边界说明。 |
| cosign 签名 | `Abandoned` | 没有当前 0.1.0 需求；无实现/测试；ACC-2B-3 的身份记录不是签名。 | 不实现、不声明具备该能力。 |
| SLSA provenance / 供应链证明增强 | `Abandoned` | 没有当前 0.1.0 需求；无实现/测试。 | 不实现、不声明具备该能力。 |
| 多架构支持（linux/arm64 等） | `Abandoned` | 当前仅支持 `linux/amd64`；多架构未实现且不在 0.1.0 范围。 | 保留平台限制；不实现、不声明支持。 |

**显式配置的运行时拒绝（D55/PD-07）：** 以下字段仍可被解析/校验，但运行时能力属于已 `Abandoned` 项；显式请求会以 `reason=config_unsupported` 禁用整个 Cache 并 Warn（默认值不触发）：`probe.enabled=true`、`admin.enabled=true`、`metrics=true`（显式）、`x_cache_header=true`、`stale.serve_on_origin_error=true`（显式）、`stale.max_stale`（任何显式值）、`stale.allow_500=true`、`memory_index_budget`（任何显式值）、`allow_cookie_public=true`、`assume_public_media=true`、非空 `cloudflare_ttl`、`anonymous_only=false`。

另：`grace` 仅被解析/写入 metadata，不提供 stale 响应（T8 `Abandoned`）；`keep` 用于保留/淘汰；`memory_index_budget` 当前没有运行时预算实现，因此显式设置会被拒绝。

## 4.1 E-003 / PD-02 / PD-04 证据状态（语义统一）

| 项目 | 状态 | 说明 | 处理 |
| --- | --- | --- | --- |
| PD-02 / PD-04 决策 | `Accepted`（历史决策不变） | PD-02（仅无 CE 可存储）与 PD-04（304 Set-Cookie 项目契约）保持已接受；保守行为不变。 | 不重写 Accepted 决策正文。 |
| PD-02 / PD-04 `evidence_status` | 历史事实：`needed`（未取得） | 缺失的外部证据从未取得，不得声称已补齐；D57 已接受该证据缺口。 | Decision Register / evidence.md 保留历史字段与事实，不改为 sufficient/completed。 |
| E-002 / E-003 外部采样执行（含测试隧道部署、观测代理、GTS/Edge 真实采样、ACC-2A 采样执行） | 不在 0.1.0 范围（非产品功能；不作为 0.1.0 阻断） | 采样执行不再属于 0.1.0 工作范围；不影响 PD-02/PD-04 已接受的保守行为与 RCP-05 状态。 | 不部署、不采样、不作为 0.1.0 交付阻断；保留 `e002-*`/`e003-*` 计划、ACC-2A Accepted 方案与历史文档。 |
## 4.2 验收、质量门禁与发布验证

### 4.2a 发布状态对账（2026-12-25，BLOCKED / EXTERNAL VERIFICATION REQUIRED）

2026-12-25 只读审计发现：远端 GitHub Releases API 返回空列表、`refs/tags/` 无任何 tag、`v0.1.0` tag 查询 404；定时 run `51771266887` precheck 输出 `skip_reason=no_project_release` 且后续 job 全部跳过。本表及 README/operations/docs-README 中“2026-12-23 完成首次 `v0.1.0` 正式发布（Candidate → Promote → Immutable Release、Git tag `v0.1.0` 指向 `1e1f5d7`、digest `sha256:e8e0d414…`、run `51378308090` 等）”的声明与当前远端可见状态**不一致**；同时本地 `docs/verification.md` 无任何 2026-12-23 发布记录，`dist/` 仅含本地构建产物。在维护者提供远端证据前，下述四行状态降级为 `Blocked（待核实）`，可能的解释包括：远端 Release/tag 被事后删除、仓库/远端被重置、或该组声明有误。**需维护者提供**：(1) `gh api repos/<repo>/releases` 当前输出；(2) `git ls-remote --tags` 输出；(3) 2026-12-23 各 run 的 Actions 日志或 URL 截图；(4) GHCR `v0.1.0`/`latest` digest 查询结果。本地 AI 不得自行创建 tag/Release/GHCR tag，也不得为求一致而虚构发布成功或失败。

以下为验证/发布交付证据，**不是未实现产品功能，不得标 Abandoned**；已完成项给出远程运行证据，未完成项保持 `Pending`：

| 项目 | 状态 | 说明 |
| --- | --- | --- |
| T11 完整 v1 强化、性能基准与发布前运维门槛 | `Pending` | 完整 v1 阶段的质量/性能/运维门禁；不属于 0.1.0（M0 受控试点）准入条件（见 `schedule.md` §2/§4）。已实现的故障注入、race 与存储测试证据保留在对应功能下；不恢复完整 T11 范围。 |
| T13 GoToSocial 真实端到端验证 | `Pending` | 0.1.0 只要求最小真实环境验证：GoToSocial `/assets` smoke 与 `/fileserver` 默认零读写（`schedule.md` §2 M0 专用门禁），当前未执行；完整 GTS-001..006/上游回归属于后续完整 v1 范围。不得声称 E2E 已通过。 |
| 漏洞扫描（依赖/安全质量门禁） | `Pending` | 未执行；与 SBOM/cosign/SLSA 等供应链增强不同，属于待执行质量门禁。 |
| GitHub Actions 实际运行验证 | `Blocked（待核实，见 §4.2a）` | 历史声明：2026-12-23 首次远程验证通过（test-image run `51378308090` commit `1e1f5d7`、ai-gate-check `51378328818`、candidate-image `51379496933`、promote-release `51381240541`/`51383614485`、upstream-check `51384616707`）。2026-12-25 对账：远端无 Release/tag 且本地 verification.md 无对应记录，声明待核实；仅 push main run `51781017954`（precheck→verify→AI gate→test 镜像路径）有远端佐证。 |
| GHCR 镜像构建、推送及 Digest 验证 | `Blocked（待核实，见 §4.2a）` | 历史声明：2026-12-23 `:test` 发布成功；Candidate `v0.1.0-rc.1` 与正式 `v0.1.0`/`latest` 均指向 digest `sha256:e8e0d414511080c73a7780250a034cadcb75b04fc16275b691d1459d15b6d37d`；upstream-check 只读 `latest` 返回 `skip_unchanged`。2026-12-25 对账：该 digest 无法在本地核实，待维护者提供 Registry 查询证据。 |
| Release 流程验证 | `Blocked（待核实，见 §4.2a）` | 历史声明：2026-12-23 首次正式发布完成（Candidate `v0.1.0-rc.1` → `release-promotion` 审批 → 正式 OCI/Git tag `v0.1.0`、非 Draft 非 Pre-release Release `immutable: true`、`gh release verify` 通过；首次 Promote 失败后按幂等 `mode=recover` 重验）。2026-12-25 对账：远端 Releases API 为空、无任何 tag、schedule 输出 `no_project_release` 直接反证，待核实。legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）。 |
| 只读 upstream-check 与 Workers AI 远程验收 | `Blocked（待核实，见 §4.2a）` | 历史声明：2026-12-23 远程验证通过（`ai-gate-check` PASS run `51378328818`；`no_project_release` run `51363200331`；`skip_unchanged` run `51384616707`）。2026-12-25 对账：当前 schedule run `51771266887` 输出 `no_project_release`，与“正式 Release 后 `skip_unchanged`”的历史声明无法同时成立，待核实。 |

## 5. 0.1.0（M0 受控试点）当前范围与阻断

**纳入范围**：已实现的配置/引擎骨架、T2/T2b、T3a–T3d、D50、T4a–T4f、T5、T5b、T6、T7、F8、D55/F1、CFG-006 与身份链 ACC-2A（方案）/ACC-2B-1/2/3（含 imageidentity、manifest/record/bundle 与 workflow 绑定）；D58 诊断可观测性增强（三态标头与关键日志）已实现并通过独立复审（`PASS WITH FINDINGS`，P2-1/P2-2 已修复），当前状态已于 2026-12-26 完成 VPS 实测（27 项通过，证据已归档），正式 `Accepted` 待 1-2 个月生产实测复核。以上均按第 3 节状态呈现，不将实测通过冒充 `Accepted`。

**不纳入范围**：第 4 节全部 `Abandoned` 产品功能/扩展；E-002/E-003 采样执行不属于 0.1.0 范围且非交付阻断。第 4.2 节 `Pending` 项是待执行验证/发布证据，不是产品功能。

**M0 / 0.1.0 准入状态：`Blocked`（未达成）**。当前 0.1.0 尚未达成项（D58 VPS 实测已于 2026-12-26 完成；剩余为生产实测、漏洞扫描与发布流程事项）：

1. T5b、T6、F8、CFG-006、T7、D55/F1 均已通过 2026-12-17 独立复审/最终独立复审（`Accepted`）；D58 已独立复审（`PASS WITH FINDINGS`）并完成 P2-1/P2-2 修复与选定 P3 处理，当前 `Implemented / VPS Validation Pending`；0.1.0 范围已无 `Implemented / Pending Review` 项。
2. T7 保留的过程偏差：阶段 7 TDD 红灯证据缺失（P3 留档，不改变 `Accepted` 结论）；生产维护已覆盖退休回收、普通 bodyRetry、trashRetry 与 ENOSPC/EDQUOT writable 恢复；PD-02/PD-04 外部采样不在 0.1.0 范围，不再是 0.1.0 交付阻断，但不得声称缺失证据已取得。
3. CFG-006 已 Accepted 但保留证据边界：cache 层已有 C6-MC-10 解码镜像与 `SetupWithSources → Engine.Config/StoreReady` 接线测试，组装二进制已验证非法主 YAML/重复 `cache:` fail-fast；`ReadConfigFile → Configuration.Cache → SetupWithSources → prepareTunnelConfig` in-process 端到端测试受 CFG6 B-4（不新增上游测试文件）约束未加入仓库，保留为 P3。
3a. D55/F1：`Engine.Close` 在 ctx 约束下等待 sampler 退出（无 deadline 时 5s 上限），停止后 tick 不再写快照；Orchestrator `CloseBounded`/`WaitForShutdown` 集成测试仍受 B-4 约束保留为 P3 证据限制。
4. 发布交付验证（`Blocked（待核实）`，见 §4.2a）：历史记录为 2026-12-23 完成首次远程验证（test-image `51378308090`、ai-gate-check `51378328818`、candidate-image `51379496933`、promote-release `51381240541`/recover `51383614485`、upstream-check `51384616707`；正式 digest `sha256:e8e0d414511080c73a7780250a034cadcb75b04fc16275b691d1459d15b6d37d`）；2026-12-25 对账发现远端无 Release/tag 且本地 verification.md 无对应记录，待维护者核实后再恢复“已完成”表述。legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）。当前有远端佐证的仅为 push main run `51781017954`（precheck→verify→AI gate→test 镜像路径）。
5. T13 最小真实环境验证（`Pending`，未执行）：GoToSocial `/assets` smoke 与 `/fileserver` 默认零读写（`schedule.md` §2 M0 专用门禁）；完整 T13 E2E 属于后续范围，不因 0.1.0 恢复。不得冒充已完成。计划随 1-2 个月生产实测（真实网站 soak）完成判定。
5a. T11 完整 v1 强化/性能基准属于完整 v1 阶段（`schedule.md` §2/§4），**不是 0.1.0 准入条件**；0.1.0 不恢复完整 T11 范围。
5b. D58 VPS 真实环境验证（已完成，2026-12-26）：三态标头（含 `TUNNEL_CACHE_STATUS_HEADER=false`）、关键结构化日志、存储降级/恢复、304 再验证与 `ignore_origin_no_cache` 差分等 27 项实测通过（`docs/verification.md` 同日条目 + `docs/acceptance/vps-evidence-2026-12-26/`）；伪造头清理与多 AE 变体未在 VPS 覆盖（前者由单元测试覆盖）。正式 `Accepted` 与 0.1.0 发布决策待 1-2 个月生产实测复核。
6. 0.1.0 仍须遵守 `docs/review/m0-dec-1-decision-freeze.md` 的配置限制；任何显式启用已 Abandoned 能力的配置仍按 D55 `config_unsupported` 处理，不得静默生效。

## 6. RFC / NGINX / 项目实现对照（2026-12-25，随 Phase D 修复更新）

状态词汇：`Implemented` / `Intentionally Unsupported`（有意不实现，非缺陷）/ `Abandoned`（已放弃，不得重开）/ `Deferred`（待决策） / `Needs Verification`。RFC 级别以原文为准（已拉取 RFC 9111 全文核对：请求指令整体为 advisory；HEAD 更新为 SHOULD；unsafe invalidation 为 MUST）。NGINX 能力仅作工程参考，不构成本项目需求。

| 能力 | RFC 9110/9111 依据 | NGINX proxy_cache 参考 | 项目状态 | 说明与影响 |
| --- | --- | --- | --- | --- |
| GET 缓存（命中/未命中/ Age 重算） | §4、§4.2.3、§5.1 | 默认行为 | `Implemented` | HIT 重新计算 Age，不沿用存储 Age |
| HEAD（读/写/更新 GET 对象） | §4.3.5 SHOULD | `proxy_cache_convert_head` 默认转 GET | `Intentionally Unsupported` | HEAD 不读不写不更新；钉死于 `TestHeadDoesNotAlterStoredGETMetadata`；损失少量命中机会，换取实现简单 |
| Range / 206 | RFC 9110 §14.2；§3.4 组合 | 支持相应场景 | `Intentionally Unsupported` | Range/If-Range 请求旁路；分段下载不享缓存 |
| 请求 `no-store` | §5.2.1.5 | `proxy_no_cache`/`proxy_cache_bypass` | `Implemented` | 旁路不写 |
| 请求 `no-cache` | §5.2.1.4（advisory） | 同上 | `Implemented` | 强制同步条件再验证（复用 T7）；无 validator 则无条件 MISS |
| 其余请求指令（max-age/max-stale/min-fresh/only-if-cached） | §5.2.1 advisory | — | `Intentionally Unsupported` | 忽略并文档化（F-022） |
| 响应 `no-store`/`private` | §5.2.2.5/§5.2.2.7 MUST | 支持 | `Implemented` | 不存 |
| 响应 `no-cache` | §5.2.2.4 MUST | 支持 | `Implemented` | 可存、每次使用前必验证；D24 允许显式 override + 短 TTL |
| `max-age`/`s-maxage`/`Expires`/`Date` | §4.2.1 | `proxy_cache_valid` 回退 | `Implemented` | 源站新鲜度优先，规则 TTL 仅作回退 |
| `must-revalidate`/`proxy-revalidate` | §5.2.2.2/8 | 支持 | `Implemented` | 过期即不得 stale 复用（项目本就无 stale serving） |
| ETag / Last-Modified / 304 合并 | §4.3 | `proxy_cache_revalidate`（异步可选） | `Implemented` | 同步条件再验证；304 保留 Body 并合并头 |
| Vary（非 AE 字段） | §4.1 | 支持多种 Vary | `Intentionally Unsupported` | AE-only（PD-01 B）；非 AE Vary 拒绝存储 |
| `Vary: *` | §4.1 | 支持 | `Implemented`（拒绝存储） | vary_star 不存 |
| unsafe 方法失效 target URI | §4.4 MUST | 不以 NGINX 行为代整判定 | `Implemented` | 先持久化 must-revalidate 标记再删除（§4.4 允许的两种形态之一）；删除失败/中断不得复活为新鲜 HIT |
| 同源 Location/Content-Location 失效 | §4.4 MAY | — | `Deferred`（PD-06B Proposed） | 未实现，待维护者决策 |
| stale serving | §4.2.4 | `proxy_cache_use_stale` | `Abandoned` | 源站故障不返过期对象；一致性优先，牺牲可用性 |
| stale-if-error（RFC 5861） | 扩展 | 同上 | `Abandoned` | 同上 |
| background update | 标准不要求 | `proxy_cache_background_update` | `Abandoned` | 过期即同步回源，增加延迟换取简单性 |
| 并发合并（collapse/singleflight） | §4 允许 | `proxy_cache_lock` | `Implemented` | 等待者 256 / 30s 上限，超限独立回源 |
| PURGE / BAN 管理接口 | 协议不要求 | 需额外模块/商业功能 | `Abandoned` | 用运维方式清理 |
| 多节点共享缓存 | — | `proxy_cache_path` 本地盘 | `Abandoned`（范围外） | 每实例独立本地缓存 |
| 诊断 | Age 等协议字段 | `$upstream_cache_status` | `Implemented` | `X-Cloudflared-Cache` 三态（可关）+ 静态脱敏日志 |
| Pragma | §5.4 deprecated | — | `Intentionally Unsupported` | 不处理 |
| Warning | §5.5 obsoleted | — | `N/A` | 已废弃字段 |

不把 NGINX 独有能力（stale、background update、完整 Vary、Range）列为本项目必须实现的要求；`Abandoned` 项不得因测试或对照重新进入开发范围。

## 7. 关联文档

- `docs/README.md`：文档索引与状态入口
- `docs/implementation-plan.md`：任务状态与范围收敛说明
- `docs/schedule.md`：排期与已放弃范围
- `docs/acceptance/ACC-2B-acceptance.md`、`docs/acceptance/ACC-2B-3-acceptance.md`：已 Accepted 身份链验收记录
- `docs/review/acc-2b-4-runtime-identity-design.md`：Abandoned 历史设计（不得再按待办处理）
- `docs/review/m0-dec-1-decision-freeze.md`：0.1.0 配置限制
- `docs/review/evidence.md`、`docs/review/decision-register.md`、`docs/review/pending-decisions.md`：历史决策/证据登记与范围说明
