# cloudflared-cache 项目级技术审查

- 审查性质：只读调查、源码对照与实现比较；**不是**设计批准、不是编码授权、不改变任何决策状态。
- 审查基线：`cf55a72d1a414d03c46c296703402f161406e163`（`Implement D50 fixed scheme identity`），2026-12-11 09:21:27 +0800。
- 审查边界：未修改 Go 源码、测试、补丁、`architecture.md`、`requirements.md`、决策登记册、R-01/R-02/T4 计划和测试矩阵；未提交、未推送；未开放 HIT/MISS；未启动 T4/T5/T6/T7。
- 本文件是本次唯一新增文件。
- 证据标记：
  - **[L]** 已由本地源码或本地仓库文档证实。
  - **[D]** 已由官方公开资料证实。
  - **[I]** 基于源码的技术推论，仍需实测。
  - **[A]** 尚待验证的假设。

---

## 0. 结论摘要（先回答验收问题）

### 0.1 主要发现

1. **项目正在从“静态目录缓存”扩大为完整共享 HTTP 缓存代理。** 当前代码已覆盖 T2 请求准入、T2b Vary identity、T3a 响应准入、T3b freshness/Age、T3c 响应头快照、T3d 管线；这些本身是正确缓存所必需的，但叠加未实现的 T4 存储、T5 EOF/Trailer、T6 singleflight、T7 304、T8 stale、T9 PROBE 后，复杂度已接近成熟反向代理缓存。**[L]**（`cache/`、`docs/architecture.md`、`docs/implementation-plan.md`）
2. **T4 存储计划明显比成熟实现复杂，且被 R-01/R-02 阻断。** 当前计划包含每 generation 一个 Body、独立 JSON 元数据、64 分片、写/读租约、trash、fsync 目录语义；Nginx 的成熟做法是“单文件对象（头+Body）+ 临时文件 rename + 共享内存 rbtree/LRU + 不 fsync”，崩溃后靠 loader 校验。**[L]**（`references/nginx/src/http/ngx_http_file_cache.c`、`ngx_http_cache.h`）
3. **Vary 查找缺少候选索引，是当前设计最关键的未闭环点。** 最终对象键是 `baseKey || variantHash`，但请求到达时尚未读取存储响应的 `Vary`，无法直接计算 `variantHash`；Nginx 用“先主键打开、读头、再按 variant 二次键 reopen”解决，Squid 用独立 vary marker 对象解决。当前 T4 计划中的 `meta/<key>.json` 没有 variant 维度，正是 R-01。**[L]**（`docs/architecture.md` §5.1/§8.1；`ngx_http_file_cache.c:547-620,1277-1306`；`squid/src/store.cc:665-737`）
4. **存在明确的重复实现与漂移风险。** `cache/candidate_decision.go`（采样候选）重新实现了 `scanVary`、`varyBudget`、`classifyCacheControl`、`classifyContentType`，且**没有检查 `Content-Encoding`**，与真正生产管线 `response_admission.go` 不一致；`sample_observe.go` 已达 695 行并触发文件规模警告。配置侧也仍有 `ParseYAMLConfig` 与 `ParseYAMLLayer` 两套路径，`FromEnv` 仍在用前者。**[L]**（`cache/candidate_decision.go:61-241`、`cache/response_admission.go:144-162`、`cache/env.go:80`、`scripts/filesize/main.go` 输出）
5. **标准库可以替代一部分自研，但不能替代核心策略。** Host/Port 解析可用 `net/netip` 显著简化；LRU 可用 `container/list` + map；临时文件/rename 可用 `os.CreateTemp`/`os.Rename`/`os.Root`；`golang.org/x/sync/singleflight` **不能**直接表达“leader 边转发边落盘、等待者读已提交文件”的流式语义；`pquerna/cachecontrol` 不是当前严格解析器的 drop-in 替代。**[L]/[D]**

### 0.2 对八个验收问题的直接回答

| 问题 | 结论 |
| --- | --- |
| 1. T2/T2b/T3/D50 是否真的有必要自研？ | **T2 请求准入、T3 响应准入/新鲜度/快照、D50 固定 scheme 身份有必要自研**：没有现成库同时满足 cloudflared 的 `RoundTrip` 接入、共享缓存安全边界、D42/D50 语义和严格 fail-closed。**T2b 的复杂度可以显著降低**：若 PD-01 选择 AE-only + 非 AE Vary 旁路，则不需要通用 Vary 候选索引。 |
| 2. 哪些功能已被成熟项目解决？ | 变体查找（Nginx 二次键 / Squid vary marker）、缓存锁（Nginx shared mutex + updating + timeout）、busy object 等待（Varnish `HSH_Lookup`/waitinglist）、Grace/Keep（Varnish `EXP_Ttl`/`EXP_Ttl_grace`）、文件对象与恢复（Nginx 单文件 + loader）、304 头更新（Nginx `ngx_http_file_cache_update_header`、Souin `refreshStoredHeaders`）、LRU（Nginx queue / Squid repl / `container/list`）。 |
| 3. 哪些 Go 标准库/现有库能替代自研？ | `net/netip` 替代 host/port 手工解析；`container/list` + map 替代自研 LRU；`os.CreateTemp`/`os.Rename`/`os.Root` 替代临时文件与路径安全；`io.TeeReader`/`io.MultiWriter`/`io.LimitReader` 替代部分 tee 逻辑；`mime.ParseMediaType`、`http.ParseTime`、`net/textproto` 已在正确使用。`pquerna/cachecontrol` 只能作为测试 oracle/参考，不宜直接替换严格解析器。 |
| 4. T4 是否按现有计划实现？ | **不建议按现计划直接编码。** 先裁决 PD-01/PD-02，再简化布局：优先“单文件对象（头+Body）”或“稳定 Body 路径 + 元数据 sidecar”，取消 generation 目录、默认取消 fsync、取消 64 分片；用启动校验和 per-key commit lock 保证正确性。 |
| 5. T6 是否真的需要自己实现并发合并？ | **需要自定义，但应借鉴成熟状态机。** `x/sync/singleflight` 只共享一个函数返回值，不能直接承载流式 tee/等待者读文件；应实现有界、可取消、leader 独立 Context 的 FlightGroup，状态机参考 Varnish busy object/waitinglist 与 Nginx cache lock。 |
| 6. T7 是否有成熟实现可直接借鉴？ | **有。** Nginx `ngx_http_file_cache_update_header` 的“校验 uniq/长度后原地更新头”与 Souin `Revalidate`/`refreshStoredHeaders` 的 304 合并规则可直接借鉴；但 RFC 9111 §4.3.4 的强/弱 validator 选择、Vary 变化重索引、缺 Body 回 MISS 仍需自研补全。 |
| 7. 是否在不知不觉中承担完整 HTTP Cache Proxy 复杂度？ | **是。** Vary/AE/CE/Trailer/framing/freshness/revalidation/storage/lease/LRU 都已进入范围；其中 PROBE、Range v2、Admin CRUD、Cloudflare 头注入、完整 Vary 对当前静态目录目标并非必要。 |
| 8. 哪些功能应删除/推迟/不实现？ | 采样器（E-002/E-003 候选判定）不应进入发布路径；PROBE/T9、Range/206 v2、Admin CRUD/reload、Cloudflare-CDN-Cache-Control 注入、完整 Vary（若 AE-only 足够）、64 分片/复杂 LRU/后台淘汰器、`allow_cookie_public`/`assume_public_media` 运行时能力，建议删除、推迟或仅保留配置拒绝。 |

### 0.3 对当前路线影响最大的 5 个问题

1. **PD-01 未决直接决定 T4/R-01。** 完整 Vary 会引入候选索引、变体元数据、304 重建、候选上限；AE-only + 非 AE Vary 旁路可把问题缩小到少量编码变体。当前项目目标（GoToSocial `/assets` 静态资源、可选 `/fileserver`）没有证据表明必须支持完整 Vary。**[L]/[I]**
2. **T4 当前计划过度工程化。** generation 目录、独立元数据、64 分片、读/写租约、trash、目录 fsync 都不是 v1 静态缓存的必要条件；Nginx 用更简单结构解决了同类问题。**[L]**
3. **Vary 候选查找未闭环。** 没有 baseKey→Vary 名称/候选的索引，`baseKey || variantHash` 无法在请求阶段计算；必须先解决，否则 T6 HIT 无法正确实现。**[L]**
4. **重复策略实现会造成安全漂移。** 采样器 `candidate_decision.go` 与生产 `response_admission.go` 判定不一致（例如 CE 完全未检查）；任何未来修改都可能只改一边。**[L]**
5. **存储设计应服从“缓存可丢弃”事实。** 缓存不是源站真相，掉电丢失可接受；默认 `fsync` 会带来写放大、目录同步、平台差异和测试矩阵膨胀，收益远低于正确性校验。**[L]/[I]**
6. **上游基线出现文档与锁文件不一致。** `docs/decisions.md` D1 仍写“上游基线锁定 cloudflared 2026.3.0（Accepted）”，但 `upstream.lock` 已写 `2026.12.0`/Go `1.27.4`，工作区 `docs/upstream-maintenance.md` 也已改为 `2026.12.0`；未见新 ADR 取代 D1。**[L]** 这不是缓存实现问题，但会让“按哪个版本验收”失去唯一事实来源，建议在下一阶段开始前单独裁决/修订 D1 或锁文件。

## 1. 审查范围和当前 Git 基线

### 1.1 Git 状态

| 项 | 值 |
| --- | --- |
| HEAD | `cf55a72d1a414d03c46c296703402f161406e163` |
| HEAD 提交时间 | 2026-12-11 09:21:27 +0800 |
| 分支 | `main` |
| 与 origin | `main...origin/main [ahead 8]` |
| 已 staged | 无 |
| 未 staged | `docs/upstream-maintenance.md`、`patches/README.md` |
| 未跟踪 | `docs/review/e003-test-tunnel-verification-plan.md`、`image-test-memo.md`、`r01-pd01-variant-metadata-options.md`、`r02-fsync-rename-durability-options.md`、`t4-implementation-plan-independent-review.md`、`t4-implementation-plan.md`、`t4-test-matrix.md` |
| 本轮新增 | 仅本文件 `docs/review/project-implementation-audit.md` |

**[L]** 上述状态由 `git --no-pager log -1`、`git --no-optional-locks status --short --branch`、`git --no-pager diff --cached --stat` 直接读取。

### 1.2 上游与工具链基线

| 项 | 值 | 影响 |
| --- | --- | --- |
| `upstream.lock` | tag `2026.12.0`，commit `735442ba3f83806cb7e9c350d94b1b3904de1638`，Go `1.27.4` | 当前锁定上游已从文档中的 `2026.3.0` 切到 `2026.12.0` |
| 本机 Go | `go1.24.4 linux/amd64` | 不能直接构建/测试 `2026.12.0`（要求 Go 1.27.4） |
| `.build/2026.12.0/cache` | 与当前 `cache/` 一致（`diff -rq` 无差异） | 当前实现已复制到该组装树，但本机工具链不满足 |
| `.build/2026.3.0/cache` | **过期**，缺 freshness/response_admission/pipeline 等文件 | 直接在该目录跑测试会失败（`TestBaseKeyUsesURLHostFallback`），**不能作为当前代码结论** |
| D1 基线一致性 | D1 仍写 `2026.3.0`（Accepted）；`upstream.lock` 已写 `2026.12.0`；工作区 `docs/upstream-maintenance.md` 已改 `2026.12.0` | **未见取代 D1 的 ADR**；验收基线不唯一，需维护者裁决 |

**[L]** `.build/2026.3.0` 的失败已核实为旧测试与旧代码，不是当前 `cache/` 的失败。

### 1.3 本轮实际执行的验证

为避免改动组装树，当前 `cache/` 被复制到临时模块 `/tmp/cfc-audit`（使用 `.build/2026.3.0/go.mod` 与 vendor），执行：

| 命令 | 结果 |
| --- | --- |
| `go test ./cache/... -count=1` | PASS |
| `go test -race ./cache/... -count=1` | PASS |
| `go vet ./cache/...` | PASS |
| `go test -coverprofile ...` | 语句覆盖率 **86.9%** |
| `./scripts/check-decisions.sh` | PASS（18 decision items、16 proposed、76 findings、45 ADRs） |
| `go run ./scripts/filesize/main.go` | PASS，2 个警告：`cache/sample_observe.go` 695 行、`scripts/decisioncheck/validate.go` 404 行 |

**[L]** 覆盖率与测试通过只证明当前 `cache` 包纯函数/单元测试状态；**没有**证明 T4-T7、真实 Transport、Edge→cloudflared 或崩溃恢复。**[L]**

### 1.4 未执行事项

- 未在 Go 1.27.4 下构建 `2026.12.0`；未运行组装后的完整 `go build ./...`。
- 未运行真实 cloudflared + origin 的代理回归、真实 Edge `Accept-Encoding` 采样、崩溃/掉电注入、Windows/macOS 测试、benchmark/pprof。
- 未修改任何源码、测试、补丁、既有文档；未提交、未推送。

---

## 2. 本地参考资料目录清单

### 2.1 实际目录与状态

所有路径均为绝对路径；均为浅克隆（`--depth 1`），只保留最新提交。**[L]**

| 项目 | 绝对路径 | 提交/日期 | 文件数/体积 | 完整性 | 与 HTTP Cache 相关的重点文件 | 值得研究 |
| --- | --- | --- | --- | --- | --- | --- |
| Nginx | `/home/li/cloudflared-cache/references/nginx` | `e76b6746c92d8b1167f361977032d123f8f92393`，2026-11-27 | 544，11M | 源码完整（`src/`、`conf/`、`docs/`） | `src/http/ngx_http_file_cache.c`、`ngx_http_cache.h`、`ngx_http_upstream.c` | 文件对象、key/Vary、cache lock、update/304、inactive/max_size、loader |
| Varnish Cache（经典树） | `/home/li/cloudflared-cache/references/varnish-cache` | `0038dd19804fd92cd8bd4bfe92e5a515a57d5e8e`，2026-02-16 | 1738，16M | 源码完整（`bin/varnishd/cache/`、`storage/`、`bin/varnishd/builtin.vcl`） | `cache_hash.c`、`cache_vary.c`、`cache_obj.c`、`cache_expire.c`、`storage/*` | busy object、waitinglist、Grace/Keep、object lifecycle、stevedore |
| Varnish Cache（新树） | `/home/li/cloudflared-cache/references/varnish` | `b650a2c29552be2ae5b9eeeb9c825dc8f7af5ca8`，2026-12-07 | 1906，18M | 源码完整；目录已改名为 `bin/vinyld/` | `bin/vinyld/cache/cache_hash.c`、`cache_vary.c`、`cache_obj.c`、`cache_expire.c` | 与经典树基本同源；可用于核对新命名/当前行为 |
| Caddy | `/home/li/cloudflared-cache/references/caddy` | `23ef0d17ecbf79da414e48e2918886d4d1356d34`，2026-12-02 | 780，9.3M | 源码完整 | `modules/caddyhttp/`、`storage.go`、`modules/caddyhttp/encode/` | Go HTTP 中间件、`Storage` 接口、`Vary: Accept-Encoding` 记账；**核心无通用 HTTP 缓存** |
| Souin | `/home/li/cloudflared-cache/references/souin` | `723b259feecebe7725702114105e93403a1d3caa`，2026-12-03 | 5358，75M | 源码完整 | `pkg/rfc/*.go`、`pkg/middleware/middleware.go`、`pkg/storage/types/types.go`、`plugins/souin/storages/*` | Go 共享缓存参考：pquerna 解析、singleflight、Age、Revalidator、304 合并 |
| Envoy | `/home/li/cloudflared-cache/references/envoy` | `34ff794cde3ec780abde3be90e0603ebd5a1d00b`，2026-12-10 | 15788，282M | 源码完整 | `source/extensions/filters/http/cache/`、`cache_v2/` | HTTP Filter 架构、cacheability、`VaryAllowList`、cache key proto、insert/lookup context |
| Squid | `/home/li/cloudflared-cache/references/squid` | `76d813169215a82dea60b8a0820d0b100120263e`，2026-11-07 | 2095，25M | 源码完整 | `src/store.cc`、`src/store/*`、`src/repl/lru|heap/*`、`src/refresh.cc`、`src/client_side_reply.cc` | Vary marker、StoreEntry 生命周期、replacement policy、refresh/304 |
| Apache Traffic Server | `/home/li/cloudflared-cache/references/trafficserver` | `5dd1476b52b7f62573817fa8435dd928c4565d06`，2026-12-10 | 7308，119M | 源码完整 | `src/proxy/http/HttpTransact.cc`、`src/iocore/cache/*`、`src/iocore/cache/HttpTransactCache.cc` | cache lookup/write lock、variant quality、CacheDir/CacheWrite、恢复/淘汰 |

### 2.2 缺失与不一致

- **缺失**：未发现 Gately、Pingap、CF Tunnel Gate、Trickster、Kasumi、Parapet、`bartventer/httpcache` 的本地源码目录；本轮未下载。**[L]**
- `references/README.md` 只列 Nginx/Varnish/Caddy/Souin 四项，实际有八项；`varnish` 与 `varnish-cache` 是同一项目的两个浅克隆（新树/经典树）。**[L]**
- `docs/review/r02-fsync-rename-durability-options.md` 第 8 行称“本地 references/nginx 等目录在本工作区为空（未填充）”；该描述已过时，本轮实际读取到完整源码。**[L]** 该文件是历史决策材料，本轮不修改它，只在本报告纠正事实。
- 未声称已检查所有源码；ATS/Squid/Envoy 只做了目标函数与目录级审查，未做全仓逐行审计。**[L]**

---

## 3. 当前项目已实现功能盘点

### 3.1 已实现模块

| 模块 | 主要文件/函数 | 测试 | 生产状态 | 备注 |
| --- | --- | --- | --- | --- |
| T1 配置 + 引擎骨架 + 总开关 | `cache/config.go` `Config.Validate`；`cache/env.go` `FromEnv`/`Load`；`cache/rules.go` `ParseRulesJSON`；`cache/yaml.go` `ParseYAMLConfig`；`cache/engine.go` `New`/`RoundTrip` | `config_test.go`、`env_test.go`、`rules_test.go`、`yaml_test.go`、`layer_test.go` | 默认关闭；关闭时严格透传；enabled 时只记录决策 | `ConfigLayer`/`ParseYAMLLayer` 已实现但未接线；`FromEnv` 仍用 `ParseYAMLConfig` |
| T2 Base Key + 规则 + 请求准入 | `cache/key.go` `parseRequestTarget`/`baseKeyForTarget`/`splitAuthority`；`cache/matcher.go` `compileMatcher`/`match`；`cache/policy.go` `evaluateRequest` | `key_test.go`、`matcher_test.go`、`policy_test.go` | 计算 `requestDecision`，但无 lookup/store/HIT | D50 已实现：固定 `keySchemeToken="https"`、`keyDefaultPort="443"`、`baseKeyVersion="v2"` |
| T2b Vary 运行时身份 | `cache/vary.go` `parseVaryNames`/`variantKeyForCanonicalAE`/`variantBudget`；`cache/variant_runtime.go` `evaluateResponseVariant` | `vary_test.go`、`variant_runtime_test.go` | 计算 `variantDecision`，结果被丢弃 | 隐式 AE 始终参与；无候选索引；`Vary: Host` 未处理 |
| T3a 响应准入 | `cache/response_admission.go` `evaluateResponseAdmission`；`cache/cachecontrol.go` `parseCacheControlPolicy` | `response_admission_test.go`、`cachecontrol_test.go` | 纯函数；不接 Engine、不存储 | 三态 `admissible`/`notAdmissible`/`undecidable`；CE 任何非空值均 `undecidable` |
| T3b Freshness/Age | `cache/freshness.go` `evaluateFreshness`/`currentAge` | `freshness_test.go`、`freshness_age_test.go` | 纯函数 | 优先级 `s-maxage > max-age > Expires-Date > RuleTTL`；禁用启发式 |
| T3c 响应头过滤与快照 | `cache/response_headers.go` `filterResponseHeaders`；`cache/response_snapshot.go` `buildResponseSnapshot` | `response_headers_test.go`、`response_snapshot_test.go` | 纯函数 | 过滤 hop-by-hop/代理专属头；删除 Age/CL；Trailer pending |
| T3d Engine 管线 | `cache/pipeline.go` `evaluateResponsePipeline`/`cacheCandidate`；`cache/engine.go:141-158` | `pipeline_test.go`、`pipeline_engine_test.go`、`pipeline_passthrough_test.go` | 串联 T2b→T3a→T3b→T3c，形成候选并丢弃 | 不读/关/替换 Body；panic fail-open |
| D50 固定 scheme 身份 | `cache/key.go:23-33,107-175`；`cache/matcher.go:149-174` | `key_test.go`、`matcher_test.go` | 已实现 | `X-Forwarded-Proto` 不参与身份；`URL.Scheme` 仅有效性检查 |
| 采样器（E-002/E-003） | `cache/sample_observe.go`、`sample_stats.go`、`candidate_decision.go`、`candidate.go` | `sample_observe_test.go`、`sample_stats_test.go`、`candidate_test.go`、`candidate_decision_test.go` | 仅在 cache disabled 且设置 `TUNNEL_CACHE_SAMPLE` 时启动 | **重复实现生产策略**；`sample_observe.go` 695 行 |
| 配置层（D43） | `cache/layer.go` `ConfigLayer`/`Optional`/`applyLayer`/`ParseYAMLLayer` | `layer_test.go` | 未接线 | 活跃路径仍 `ParseYAMLConfig`；JSON 严格重复键/大小写未落到 `rules.go` |

### 3.2 未实现模块

- T4 存储、索引、恢复、租约、容量、淘汰。
- T5 MISS tee、EOF 校验、Trailer 最终检查、原子提交。
- T6 HIT、MISS singleflight、等待者上限。
- T7 条件再验证、304 合并、200 替换。
- T8 Grace/Keep/stale-on-error/后台刷新。
- T9 PROBE/EDF/SHA-256 主动探测（Deferred from v1）。
- T10 Admin、Prometheus、完整结构化日志。
- CF 头注入、静态规则扩展、Range v2、D43 活跃接线。

**[L]** 依据 `cache/README.md` 与 `docs/implementation-plan.md` §13。

### 3.3 测试与重复逻辑观察

- 当前覆盖率高（86.9%），但集中在纯函数；**没有**存储、网络、崩溃、并发集成覆盖。**[L]**
- `candidate_decision.go` 的采样判定与 `response_admission.go` 不一致：
  - 采样判定只允许 `StatusOK`，生产允许 200/203/204；
  - 采样判定没有 `Content-Encoding` 检查，生产对任何非空 CE 返回 `undecidable`；
  - 采样判定使用 `requestView.shapes` 的 `valueBytes`/`lineCount`，生产使用规范化 Vary 值和 8 KiB 预算；
  - 采样判定没有 T3c 的 `resp.Uncompressed`、`TransferEncoding`、协议头、CL 头一致性检查。
  **[L]**（`cache/candidate_decision.go:61-143`、`cache/response_admission.go:144-171`、`cache/response_snapshot.go:87-134`）
- 配置侧：`env.go:80` 调用 `ParseYAMLConfig`，`layer.go:221-329` 提供另一套 `ParseYAMLLayer`；两套结构体/默认值/严格性不同。**[L]**
- `cache/config.go` 的 `Config.Validate` 包含 `os.Stat`/`os.Open` token 文件，校验不纯（既有 F-056）。**[L]**

---

## 4. 已实现功能与参考项目逐项对比

> 本节只列“已实现”的 T1/T2/T2b/T3/D50/采样器/配置。每项给出当前代码位置、参考源码位置、差异、优缺点、复用/替换成本、推荐方案、对架构决策/T4 的影响。

### 4.1 Base Key、Host/Port 解析与 D50

**当前实现 [L]**

- `cache/key.go:23-33`：`baseKeyVersion="v2"`、`keySchemeToken="https"`、`keyDefaultPort="443"`。
- `cache/key.go:87-154`：`parseRequestTarget` 取 `req.Host`，为空回退 `req.URL.Host`；`baseKeyForTarget` 对 `version/host/port/scheme/escapedPath/rawQuery` 做 SHA-256。
- `cache/key.go:179-297`：手工 `splitAuthority`、`validAuthorityChars`、`normalizeHostname`、`canonicalPort`。
- `cache/matcher.go:149-174`：规则 host/port 匹配使用同一 `requestTarget`，端口默认 443。

**参考实现 [L]**

- Nginx `src/http/ngx_http_file_cache.c:228-261`：`ngx_http_file_cache_create_key` 对配置的 key 组件做 MD5+CRC32；默认 key 由 `proxy_cache_key` 决定（通常含 scheme/host/URI）。
- Nginx `ngx_http_cache.h:26`：`NGX_HTTP_CACHE_KEY_LEN=16`；文件头同时保存 key/variant。
- Envoy `source/extensions/filters/http/cache/key.proto`：`Key{cluster_name,host,path,query,scheme,custom_fields}`；scheme 可显式 UNSPECIFIED 以共享 http/https。
- Varnish `bin/varnishd/cache/cache_hash.c:427` 使用 `req->digest`（默认 `vcl_hash` 只含 URL+Host，见 `builtin.vcl`）。

**差异与评价**

| 维度 | 当前 | Nginx/Envoy | 评价 |
| --- | --- | --- | --- |
| 哈希 | SHA-256 | Nginx MD5+CRC32；Envoy 由存储实现 | SHA-256 更安全；但当前对象身份只用哈希，碰撞概率不是主要风险 |
| scheme | 固定 `https` token（D50） | Nginx 默认含 scheme；Envoy 可选 | D50 更防御 XFP 欺骗；牺牲 scheme 区分，已记录假设 H1 |
| host/port 解析 | 手工 110+ 行 | Nginx 解析配置；Envoy 直接用 header | **当前实现过度手写**；`net/netip` 可覆盖大部分，少 60-90 行 |
| key 可配置性 | 不支持（D35 Proposed） | Nginx `proxy_cache_key` | v1 不需要；保持安全默认 |

**分类：保留自研（核心身份），建议替换（Host/Port 解析实现）。**

**成本与推荐**

- 用 `net.SplitHostPort` + `net/netip.ParseAddr`/`ParseAddrPort` + `strings.TrimSuffix`/`ToLower` 重写 `splitAuthority`/`normalizeHostname`/`canonicalPort`；保留 `validAuthorityChars` 的保守拒绝与 DNS label 校验。
- 预计减少 60-100 行、减少手工边界错误；语义可通过现有 `key_test.go` 表驱动回归。
- **不影响 D50**：固定 scheme token 与 443 默认端口保持不变。
- **不影响 T4**：Base Key 版本仍 `v2`；但 T4 必须区分 `baseKeyVersion` 与磁盘 schema 版本。

### 4.2 请求准入与规则匹配

**当前实现 [L]**

- `cache/policy.go:66-147`：`evaluateRequest` 依次检查 enabled、URL、方法 GET/HEAD、Upgrade、Range/If-Range、Authorization、Cookie、Signature、请求 `no-store`、GET/HEAD Body、Accept-Encoding、规则首条匹配、规则 enabled。
- `cache/policy.go:168-182`：`pathHasUnsafeSegments` 拒绝 dot-segment 与 `%2e`/`%2f`/`%5c`。
- `cache/matcher.go:121-252`：host/path/extension/method/request_headers 首条匹配；`/media` 不匹配 `/mediator`。
- `cache/matcher.go:236-251`：`request_headers` 要求所有字段值等于期望值（大小写不敏感、OWS 裁剪）。

**参考实现 [L]**

- Nginx `src/http/ngx_http_upstream.c:875-1001`：`ngx_http_upstream_cache` 按 `cache_methods`、`cache_bypass`、`proxy_cache_lock` 决定是否缓存；方法掩码而非默认安全旁路。
- Varnish `bin/varnishd/builtin.vcl`：`vcl_recv` 对非 GET/HEAD、Authorization、Cookie、Range 等做 pass 决策；策略由 VCL 可编程。
- Squid `src/refresh.cc:253` 与 `src/client_side_reply.cc`：请求/响应条件与 revalidation；规则模型更复杂。
- Souin `pkg/middleware/middleware.go`：handler 式准入，依赖 `pquerna/cachecontrol` 解析请求指令。
- ATS `src/proxy/http/HttpTransact.cc:6673`：`is_request_cache_lookupable` 做方法、Range、Authorization 等判断。

**差异与评价**

- 当前默认比 Nginx 更安全（Cookie/Authorization/Signature 默认旁路；Range/Upgrade/GET Body 默认旁路）；这是共享 Tunnel 场景的合理项目策略。**[L]**
- 但当前**没有** RFC 9111 §4.4 的非安全方法失效：POST/PUT/DELETE 2xx/3xx 后目标 URI 的缓存对象不会失效（既有 F-020，Verified）。**[L]** 这不是参考项目差异，而是协议缺口。
- 当前 `request_headers` 的“所有值必须相等”是保守策略，未采用逗号列表语义；已记录为未来决策点。**[L]**

**分类：保留自研。** 没有成熟库能直接嵌入 cloudflared 的 `RoundTrip` 并同时满足 D12/D44/D50。

**成本与推荐**

- 不需要引入库；保留纯函数。
- 增加 unsafe-method invalidation（需先裁决 PD-06/相关需求），否则“缓存正确性”不完整。
- 规则匹配可继续简化：`host.go` 的 `validRuleHost` 与 `key.go` 的 `splitAuthority` 重复，建议统一为一个 authority 规范化函数，减少规则/Key 漂移（F-059）。

### 4.3 Vary、Accept-Encoding 与变体身份（T2b）

**当前实现 [L]**

- `cache/acceptencoding.go:62-119`：解析单个 AE 字段，保留 token+q，拒绝重复/多字段/非法/超 8192。
- `cache/acceptencoding.go:213-239`：`canonicalAcceptEncoding` 排序、去 q=1、保留 q=0/wildcard/identity。
- `cache/vary.go:50-91`：`parseVaryNames` 解析 Vary，`Vary:*` 不存储，跳过显式 `accept-encoding`（隐式维度已存在）。
- `cache/vary.go:122-181`：预算检查先于 Hash；`variantKeyForValidated` 写 `variantHashVersion="v1"`、维度数、名称/存在性/值。
- `cache/variant_runtime.go:49-78`：仅对 eligible 请求、非空 canonical AE、可解析 Vary 计算 key。
- **缺口**：请求阶段无法知道响应 `Vary` 名称；没有 baseKey→Vary 名称/候选索引。`Vary: Host` 只查 `req.Header`，Host 不在 Header 中，会被当作 missing。**[L]**（`vary.go:270-275`、`variant_runtime.go:68`）

**参考实现 [L]**

- Nginx `src/http/ngx_http_upstream.c:5534-5608`：`ngx_http_upstream_process_vary` 处理 `Vary:*`，多字段拼接；`vary.len > 128` 直接不可缓存。
- Nginx `src/http/ngx_http_file_cache.c:1125-1170`：`ngx_http_file_cache_vary` 计算 `variant = MD5(main key + lowercase(vary names) + normalized header values)`；`ngx_http_file_cache_vary_header` 只对 `Accept-Charset`/`Accept-Encoding`/`Accept-Language` 做规范化，其他头保留原值。
- Nginx `src/http/ngx_http_file_cache.c:547-620,1277-1306`：先按主键打开，读文件头中的 `vary`/`variant`；若请求计算的 variant 不匹配，`ngx_http_file_cache_reopen` 以 `c->variant` 为二次键重新打开。
- Varnish `bin/varnishd/cache/cache_vary.c:80-177,290`：`VRY_Create` 生成“头名:值”的二进制 vary 字符串；`VRY_Match` 在 lookup 时比较；gzip 模式下可忽略 AE。
- ATS `src/iocore/cache/HttpTransactCache.cc:304`：`calculate_quality_of_match` 对缓存对象与请求做 Vary 匹配和 quality 排序；`src/iocore/cache/CacheWrite.cc` 用 alternate vector 保存多个变体。
- Squid `src/store.cc:665-737`：`StoreEntry::adjustVary` 创建独立 “vary marker” 对象，marker 记录 Vary 头并指向变体。
- Envoy `source/extensions/filters/http/cache/cache_headers_utils.cc:375-412`：`createVaryIdentifier` 拼接允许的 Vary 值；`VaryAllowList`（`cache_headers_utils.h:127-143`）只允许配置中的头，否则不缓存。
- Souin `pkg/rfc/vary.go`：`GetVariedCacheKey` 使用 `{-VARY-}` 分隔符扫描候选键，不做通用小写。

**差异与评价**

| 维度 | 当前 | 成熟方案 | 评价 |
| --- | --- | --- | --- |
| 查找 | 只有 `baseKey||variantHash`，请求阶段不知道 Vary 名称 | Nginx 主键→读头→variant 二次键；Squid vary marker；ATS alternate vector | **当前缺少闭环**；必须先解决才能 HIT |
| Vary 上限 | 8 KiB 预算 | Nginx 128 字节 Vary 名总长 | 当前更宽松但更贵；Nginx 更简单 |
| AE 规范化 | 完整 q/wildcard/identity，严格 D42 | Nginx 只排序/去空格；Varnish 忽略 AE | 当前更符合 D42，但实现约 300 行 |
| 非 AE Vary | 完整支持（受 8 KiB 预算） | Nginx 支持；Envoy 只允许 allowlist；Souin 扫描 | 当前范围最大、风险最高 |
| `Vary: Host` | 被当作 missing | HTTP 语义要求 Host 参与 | **当前缺陷**（F-104 Open） |

**分类：借鉴改造 + 建议缩小范围。**

**推荐**

1. **先裁决 PD-01。** 对当前 GoToSocial `/assets`/`/fileserver` 目标，推荐评估 **AE-only + 非 AE Vary 整体旁路**：这仍然满足 D42 的隐式 AE 变体，但消除通用 Vary 候选索引、Vary 名称存储、304 Vary 重建和候选上限的大部分复杂度。**[I]**（不是替维护者接受 PD-01）
2. 若选择完整 Vary：
   - 采用 Nginx 的两阶段查找，或 Squid 的 vary marker；
   - 在 baseKey 级保存 Vary 名称/变体清单，限制候选数；
   - 显式处理 `Vary: Host`（或对 `Vary: Host` 直接 BYPASS，直到有批准方案）。
3. `variantHashVersion` 必须与 PD-01 一起定版；不要让旧对象被新语义误读。
4. 保持当前 AE 严格解析；不要用 `pquerna/cachecontrol` 替代。

### 4.4 响应准入（T3a）

**当前实现 [L]**

- `cache/response_admission.go:78-171`：状态码 200/203/204；Set-Cookie；`parseCacheControlPolicy` 的 no-store/private；Vary；Content-Encoding；Content-Length；Content-Type SSE；Trailer；HEAD。
- 三态：零值 `undecidable`，`candidate()` 只对 `responseAdmissible` 为真。
- `cache/response_admission.go:184-195`：CE 缺失才继续；任何非空 CE 都 `undecidable`（PD-02 未决）。
- `cache/response_admission.go:224-249`：Trailer 声明/实际条目拒绝；HTTP/2 空 Trailer 候选但 pending。

**参考实现 [L]**

- Nginx `src/http/ngx_http_upstream.c`：`u->cacheable` 由状态码、`Set-Cookie`、`Cache-Control`、Vary、CL 等决定；`ngx_http_upstream_process_vary` 处理 Vary。
- Envoy `source/extensions/filters/http/cache/cacheability_utils.cc:41-70`：`isCacheableResponse` 只检查 no-store、可缓存状态码、存在验证数据（no-cache/max-age/s-maxage/Date+Expires）、VaryAllowList；**不**在这里做 CE/Trailer 的严格拒绝。
- Souin `pkg/middleware/middleware.go:462+`：`Store` 根据状态码/指令决定是否存储。

**差异与评价**

- 当前比 Nginx/Envoy **更保守**：CE 任何非空值、Trailer、CL 头/字段不一致、HTTP/1.1 chunked 都可能 `undecidable`；这符合“宁可旁路，不存错对象”。
- 但 CE 的“全部 undecidable”意味着**当前根本无法缓存 gzip 响应**；如果 Edge 默认带 `Accept-Encoding: gzip`，缓存收益会接近 0，直到 PD-02 裁决。**[I]**
- 当前 `parseCacheControlPolicy` 是严格、状态化解析器；Envoy 用简单 `StrSplit(',')`，Nginx 用专门的 HTTP 头解析器。当前实现更安全。**[L]**

**分类：保留自研。**

**推荐**

- 保留三态与 fail-closed。
- 尽快裁决 PD-02（identity/gzip 支持集合），否则 T4/T5 无法定义存储表示。
- 合并 `parseCacheControl`（只查 no-store/private，供 sampler/request 用）与 `parseCacheControlPolicy`，避免两个语义入口；请求侧只需 `no-store` 时调用一个小函数，不要保留两套完整 parser。

### 4.5 Freshness 与 Age（T3b）

**当前实现 [L]**

- `cache/freshness.go:99-155`：`evaluateFreshness` 要求 T3a candidate；解析 Date；`freshnessLifetime` 优先级；`currentAge`；`revalidate`/`staleAllowed`/`immutable`。
- `cache/freshness.go:179-200`：`s-maxage > max-age > Expires-Date > RuleTTL > undecidable`；禁用启发式。
- `cache/freshness.go:226-272`：Age 列表首成员、非法/负数忽略、溢出饱和 2^31。
- `cache/freshness.go:84-94`：`usableWithoutValidation` 再次校验 admission；`canServeStale` 仅表示协议允许。

**参考实现 [L]**

- Nginx `src/http/ngx_http_upstream.c:2877-2930`、`3102`、`4894-4905`：`valid_sec`/`updating_sec`/`error_sec`、revalidate、stale-updating。
- Varnish `bin/varnishd/cache/cache_expire.c:69-96`：`EXP_Ttl`/`EXP_Ttl_grace`；`EXP_Insert` 定时器堆。
- Squid `src/refresh.cc:139-194`：`refreshStaleness` 按 `refresh_pattern` 计算 fresh/stale；`253` `refreshCheck`。
- Souin `pkg/rfc/age.go`：`ParseAge`/`InitialAge`（RFC 9111 §4.2.3）；`pkg/rfc/revalidation.go` 解析条件请求。
- `pquerna/cachecontrol` `ExpirationObject`/`UsingRequestResponse`：RFC 7234 风格，能给出 expiration time，但不含当前项目的三态与严格冲突处理。**[D]**

**差异与评价**

- 当前实现比 Nginx `valid_sec` 更结构化，比 `pquerna` 更严格；适合本项目。
- 当前 `Date` 多值/非法返回 `undecidable`（PD-17 仍 proposed）；这会使部分源站响应不缓存，但安全。
- 当前没有把 `Age` 写回 HIT 响应（T3c 删除 Age，`ageSeconds` 仅保存）；这是 T6 的职责，不是 T3b 缺陷。**[L]**

**分类：保留自研。**

**推荐**

- 保留；用 Souin `age_test.go`、Nginx 行为、RFC 9111 表驱动用例做交叉验证。
- 不要用 `pquerna` 替换 runtime；可把它作为独立 oracle 生成边界用例。

### 4.6 响应头过滤与快照（T3c）

**当前实现 [L]**

- `cache/response_headers.go:8-36`：固定 hop-by-hop 清单 + 受保护语义头清单。
- `cache/response_headers.go:56-84`：动态 `Connection` token 过滤；删除 Age/Content-Length；若动态删除受保护头则 `undecidable`。
- `cache/response_snapshot.go:68-150`：状态码、协议、TransferEncoding、CL 头一致性、Set-Cookie、CE、Uncompressed、Trailer、Body 存在性；深拷贝 canonical Header。

**参考实现 [L]**

- Nginx：文件头 + 原始响应头块（`ngx_http_file_cache_set_header` 1310+）；回放时从 `body_start` 发 Body。Nginx 不做现代 Go 的 `Uncompressed` 语义。
- Squid `src/store.cc` / `src/store/SwapMeta*`：StoreEntry 元数据与 swap 文件；头处理在 `HttpReply`。
- Envoy `cache_headers_utils.cc` 与 `http_cache.h`：缓存条目头与 lookup/insert context；`LookupResult` 重新计算 Content-Length。
- 当前实现的 hop-by-hop/动态 Connection 过滤比 Envoy 更完整；与 RFC 9110 §7.6.1 对齐。

**分类：保留自研。**

**推荐**

- 保留；T5/T6 必须复用同一个过滤函数，禁止在回放时另写一套。
- `protectedSnapshotHeaders` 的 canonical 名称（如 `Etag`）应通过 `http.CanonicalHeaderKey` 表生成，减少手写错误。

### 4.7 采样器与候选判定（E-002/E-003）

**当前实现 [L]**

- `cache/candidate_decision.go`：`evaluateCandidate` 用 `requestView` 重新判断方法、Upgrade、状态、Set-Cookie、Cache-Control、Vary、预算、CL、Content-Type、Trailer。
- `cache/candidate_decision.go:145-241`：自有 `classifyCacheControl`、`scanVary`、`varyBudget`、`classifyContentType`。
- `cache/sample_observe.go` 695 行；`sample_stats.go`、`sample_stats_test.go`、`candidate_test.go`、`candidate_decision_test.go`。
- 仅在 cache disabled 且 `TUNNEL_CACHE_SAMPLE` 设置时启用（`engine.go:70-83`）。

**参考实现**

- 没有参考项目需要这种“采样候选判定”；它是本项目 E-002/E-003 的证据工具，不是缓存产品功能。**[L]**

**差异与风险**

- **不检查 CE**：`candidateReasons` 没有 CE 字段；生产 T3a 对任何非空 CE 返回 `undecidable`。采样结果可能高估可缓存率。**[L]**
- 只允许 200，生产允许 203/204。**[L]**
- 预算计算使用 `requestView.shapes` 的 `valueBytes`/`lineCount`，与 `vary.go` 的规范化维度/缺失标记/8 KiB 预算不是同一算法。**[L]**
- 任何未来策略修改都要同步两处，容易漂移。

**分类：暂不需要（发布路径）。**

**推荐**

- 完成 E-003 证据目标后，将采样器移出默认构建（build tag/独立命令），或删除；不要让它进入 v1 二进制。
- 若仍需采样，改为消费 `responsePipeline` 的同一判定函数，避免重复；但这会把采样耦合到生产管线，需评估 instrumentation 成本。
- 短期至少给采样器加 CE/203/204/T3c 条件，或明确标注“采样口径不等于生产准入”。

### 4.8 配置解析与 D43

**当前实现 [L]**

- `cache/env.go:42-86`：`FromEnv` 先 `DefaultConfig`，若 `CLOUDFLARED_CACHE_CONFIG` 则 `ParseYAMLConfig`，再用环境变量逐字段覆盖。
- `cache/layer.go:221-329`：`ParseYAMLLayer` 严格解析 `ConfigLayer`；`applyLayer` 反射合并；`layer_test.go` 检查字段漂移。
- `cache/rules.go:22-60`：`ParseRulesJSON` 用 `json.RawMessage` + `DisallowUnknownFields`；重复键 last-wins、键名大小写不敏感（F-050）。
- `cache/config.go:169-338`：`Validate` 含文件系统检查（F-056）。

**参考实现**

- Nginx/Caddy 的配置继承模型不同；没有可直接复用的 Go 库。**[L]**
- `gopkg.in/yaml.v3` 是现有依赖；严格语义仍需自研 token/Node 层校验。**[L]**

**分类：保留自研，但必须收敛到一条路径。**

**推荐**

- 按 D43 把 `FromEnv` 改为产出 `ConfigLayer`，统一合并；`ParseYAMLConfig` 变薄 adapter 或删除。
- JSON 严格化（重复键/大小写/null）按 F-050 实现；不要用 `encoding/json` 的直接结构体解码作为唯一防线。
- `Validate` 拆分纯值与 I/O：token 文件检查移到 Engine 初始化。

---

## 5. 尚未实现功能的参考方案

### 5.1 T4：存储、索引、恢复、容量、租约

**当前计划 [L]**

- `docs/architecture.md` §8.1：`bodies/<key>/<generation>.body` + `meta/<key>.json` + `tmp` + `trash`。
- §8.2：Body 临时文件→fsync→rename→元数据临时文件→fsync→rename→索引；崩溃后清理孤儿。
- §8.3：64 分片 map、每项 size/last access/expiry/generation/refcount、读租约、LRU、trash。
- `docs/review/t4-implementation-plan.md`：T4a-T4f、R-01/R-02 阻断；`t4-implementation-plan-independent-review.md` 确认 R-01 未解。

**参考实现 [L]**

- Nginx：
  - `ngx_http_cache.h:33-144`：文件缓存节点与单文件头（`version/valid_sec/updating_sec/error_sec/last_modified/date/crc32/header_start/body_start/etag/vary/variant`）。
  - `ngx_http_file_cache.c:228-261`：key 计算；`1310-1372`：写头；`1425-1500`：`ngx_http_file_cache_update` 临时文件 rename；**无 fsync**。
  - `1501-1629`：`ngx_http_file_cache_update_header` 校验 `uniq/length` 后原地更新头（304）。
  - `404-543`：cache lock（shared mutex + `updating` + lock timeout + wait）。
  - `1769-2026`：expire/forced_expire/delete（LRU queue、`count`/`deleting`、`inactive`）。
  - `2029-2113`：manager（`max_size`、`min_free`）；`2116-2159`：loader 启动扫描。
- Varnish：
  - `cache_obj.c:30-81`：objcore 生命周期；`cache_hash.c:427-690`：busy object、waitinglist、grace；`cache_expire.c:69-96,181`：TTL/grace/keep 定时器。
  - `storage/storage.h:54-128`：stevedore 抽象；`storage_file.c`/`storage_persistent.c`/`storage_simple.c` 提供不同后端。
- ATS：
  - `src/proxy/http/HttpTransact.cc:2254` `DecideCacheLookup`、`3341` `handle_cache_write_lock`；`src/iocore/cache/CacheWrite.cc` 写 vector/alternate；`CacheDir.cc` 目录；`Cache.cc:535` 扫描。
- Squid：
  - `src/store.cc` StoreEntry 生命周期；`src/store/SwapMeta*` 磁盘元数据；`src/repl/lru/store_repl_lru.cc`、`heap/store_repl_heap.cc` replacement。
- Souin：
  - `pkg/storage/types/types.go:12-26`：简化的 `Get/Set/Delete` 存储接口；默认内存存储，不含磁盘流式/原子提交。**[L]**

**差异与评价**

| 维度 | 当前计划 | Nginx | 评价 |
| --- | --- | --- | --- |
| 对象文件 | Body 独立 + 元数据独立，每 generation 一个 Body | 单文件头+Body | Nginx 少一个 rename 崩溃窗口；当前多一个窗口，但便于 304 只改元数据 |
| 变体 | `meta/<key>.json` 无 variant 维度（R-01） | 文件头内 `vary`/`variant`，主键+二次键 | **当前不一致**；必须先解决 |
| 索引 | 64 分片 map + 租约 | 共享内存 rbtree + LRU queue + `count` | Nginx 更简单；64 分片是未测量优化（F-091） |
| 持久性 | durability none/meta/full + 目录 fsync | 只 rename，无 fsync | Nginx 接受“掉电丢缓存”；当前默认 `meta` 仍增加复杂度 |
| 淘汰 | 索引移除→租约归零→trash→删除 | `count`/`deleting` + unlink；manager | Nginx 更简单；Linux 上打开 fd 可继续读已 unlink 文件 |
| 恢复 | 启动扫描、配对校验、schema 隔离 | loader 扫描文件头，删除临时/损坏 | 目标一致，Nginx 结构更少 |

**分类：借鉴改造 + 建议替换 T4 计划。**

**推荐方案（条件性，需维护者裁决）**

1. **先裁决 PD-01/PD-02。** 若 AE-only，对象变体只有编码维度，T4 可大幅简化；若完整 Vary，必须增加 baseKey 级 Vary manifest 或采用 Nginx 二次键。
2. **优先单文件对象**（Nginx 式）：文件头（JSON 或 length-prefixed binary）+ Body。优点：一个 rename、恢复简单、304 可原地更新头（校验 uniq/长度/哈希）；缺点：修改头需重写文件（但 304 只改头，Nginx 已证明可行）。
3. 若必须 Body/元数据分离：使用**稳定 Body 路径**（每 variant 一个当前 Body 文件），不要 generation 目录；更新时写临时文件→rename 覆盖；Linux 上旧读者持有 fd 可继续读。元数据用独立 JSON，rename 原子替换。generation 仅作为元数据字段，不作为文件名。
4. **取消 64 分片与复杂租约**：先用单个 `map[objectKey]*entry` + `container/list` LRU + `sync.RWMutex`；用 per-key commit lock 串行提交。用基准数据决定是否需要分片（F-091/F-090）。
5. **默认 durability=none**：缓存可丢弃；临时文件+rename+启动校验已经保证“不命中半成品”。`full` 作为可选，仅在明确需要掉电持久性时启用；不要把目录 fsync 变成默认路径。若采用 `full`，对 Body/元数据各自 fsync 文件与父目录，并按 R-02 平台策略仅承诺 Linux。
6. **容量账本**：可见对象 + 临时文件 + trash + 在途预留 ≤ `max_size`；写入前预留，完成/失败/取消释放；磁盘剩余低于阈值停止写入。
7. **淘汰**：先清理失效/超 Keep，再 LRU；索引移除后，Linux 上直接 unlink，旧读者 fd 保持；Windows 不支持时禁用缓存（PD-18）。
8. **恢复**：启动扫描，校验 schema/长度/哈希/配对；临时文件删除；孤儿 Body 删除；缺 Body 的元数据删除；不兼容 schema 隔离；过期恢复为 stale。

**对 T4 计划的影响**

- T4a（布局）必须等 PD-01；建议把“单文件 vs 双文件”作为显式决策，而不是默认双文件。
- T4b（durability）建议默认 `none`；`full` 可选；R-02 的 5 个剩余决策需维护者裁决。
- T4c（恢复）可简化为单文件/稳定路径扫描。
- T4d（租约）可简化为 per-key commit lock + reader fd；不需要复杂 generation 租约。
- T4e（容量/淘汰）用简单 LRU + 账本，不做 64 分片/后台淘汰器。
- T4f（故障注入）保持，但测试目标应按简化布局调整。

### 5.2 T5：MISS tee、EOF、Trailer、原子写入

**当前计划 [L]**

- `docs/implementation-plan.md:666-671`：单请求 MISS，边转发边写临时 Body；只有完整 EOF 且可缓存才提交；客户端关闭/读错误/CL 不符/超限不提交。
- T3a/T3c 已标记 `trailerPending`，T5 必须在 EOF 后复查。

**参考实现 [L]**

- Nginx：`ngx_http_file_cache_create`/`ngx_http_file_cache_update` 使用临时文件；传输失败 `ngx_http_file_cache_free` 删除；`ngx_http_file_cache_update` 在完整响应后 rename。
- Souin：`Upstream` 把整个 Body 缓存在内存 `CustomWriter.Buf`；不适合大文件。
- Envoy：`InsertContext::insertBody` 按 fragment 流式插入，`insert_complete` 提交；接口设计可参考。
- Varnish：busy object 边 fetch 边写 storage，`ObjExtend` 提交内容；完整后 `HSH_Unbusy`。

**推荐**

- 使用标准库 `io.TeeReader`/`io.MultiWriter`/`io.LimitReader`，不要引入流框架。
- leader 的 Body 包装：读 origin → 写临时文件 + SHA-256 + 计数；EOF 后校验 CL/哈希/Trailer；满足条件才 commit。
- 写失败/客户端取消：放弃临时文件，继续把 origin Body 完整转发给客户端（写失败不能破坏客户端响应）。
- 不要 `io.ReadAll`；不要为缓存读取 Body 两次。
- `trailerPending` 必须在 EOF 后按 T3c/T3a 统一规则复查；不能在 T4 自行裁决。

**分类：借鉴改造（实现用标准库）。**

### 5.3 T6：HIT + singleflight

**当前计划 [L]**

- `docs/architecture.md` §9：leader 注册 flight；origin；返回 tee Body；EOF+valid 后 commit；waiter 等 done 后 open committed object；等待者上限默认 32。
- `docs/implementation-plan.md:673-678`。

**参考实现 [L]**

- Varnish `cache_hash.c:427-690`：先查对象；有 busy 对象则挂 waitinglist；`HSH_Unbusy` 后 rush；grace 内不等待，直接返回 stale + 后台 fetch。
- Nginx `file_cache_lock` 404-543：shared mutex + `updating` + `lock_timeout`；等待者轮询，超时后自行回源；不共享 Body。
- ATS `HttpTransact.cc:2551`：`DOC_BUSY` 当 MISS；`handle_cache_write_lock`。
- Souin `middleware.go:768-930`：`singleflight.DoChan` + `Forget` + private/Set-Cookie `disableCoalescing` + Vary 不匹配时重试。**[L]**

**差异与评价**

- `x/sync/singleflight` 的 `Do`/`DoChan` 只共享“函数完成后的返回值”；如果 leader 要流式返回 Body，不能把整个响应塞进一个返回值再结束。可以用 `DoChan` 让 leader 在 goroutine 中写盘，但等待者仍需读文件、leader 仍需 tee；这实际上就是自定义 FlightGroup，`singleflight` 只提供等待表。**[L]/[I]**
- Varnish 的 busy object/waitinglist 是最接近的成熟状态机；Nginx 的 lock+retry 更简单但等待者会各自回源（cache lock 只保证一个 updater）。
- Souin 的经验说明：必须处理 private/Set-Cookie/Vary 不匹配，不能盲目合并；当前请求准入已排除 Cookie/Auth，响应准入排除 Set-Cookie/private，但仍需在 leader 响应不可缓存时让等待者各自回源。

**推荐**

- 自定义 `FlightGroup`（约 150 行），不要直接用 `x/sync/singleflight` 替换。
- leader 使用独立的有界 Context，不绑定第一个客户端；等待者取消只取消自己。
- 等待者上限满：直接回源，不默认 503（CONC-003）。
- leader 失败/响应不可缓存：等待者各自回源（有界），不共享身份相关结果。
- 可借鉴 Varnish：过期但在 Grace 内时，不等待 busy，直接返回 stale 并后台刷新。
- 只有在基准证明需要时，才引入 `x/sync` 作为内部等待原语；需先更新依赖白名单/ADR。

**分类：保留自研（借鉴改造）。**

### 5.4 T7：条件再验证、304、200 替换

**当前计划 [L]**

- `docs/architecture.md` §10：ETag→`If-None-Match`，否则 Last-Modified→`If-Modified-Since`；304 保留 Body 合并头；200 原子替换；404/410 确认；5xx 保留旧对象。
- T3c 已提供 snapshot/freshness 输入。

**参考实现 [L]**

- Nginx `ngx_http_file_cache_update_header` 1501-1629：打开旧文件，校验 `uniq/length/version/header_start/body_start`，更新 `valid_sec/date` 等头，原地写回；文件已被替换则不做。
- Nginx `ngx_http_upstream_cache_revalidate`/`ngx_http_upstream_process_header`：条件请求与 304 处理。
- Souin `middleware.go:941-1019` `Revalidate`；`1455-1486` `refreshStoredHeaders`：保留 `Content-Length`/内部头，删除 `Age`，应用 304 头，移除 hop-by-hop。
- Squid `src/client_side_reply.cc:462-468`：origin 304 后刷新现有 entry；`src/refresh.cc:253` `refreshCheck`。
- ATS `HttpTransact.cc` freshness/304 状态机。

**推荐**

1. 按 RFC 9111 §4.3.4 选择目标：强 validator 必须匹配；弱 validator 取最近匹配；无 validator 仅限单对象且双方无；无匹配 MUST NOT 更新。
2. 按 §3.2 合并：添加/替换，保留存储响应依赖字段（CL、CE/wire 表示），删除 Age，重新过滤 hop-by-hop；`Set-Cookie` 不写入共享对象（本项目策略）。
3. 客户端响应：无客户端条件→200+Body；条件匹配→304；ETag 不在客户端 `If-None-Match`→200（F-031）。
4. Vary 变化→重建变体索引；存储 Body 缺失/损坏→MISS。
5. 5xx/超时/连接错误→保留旧对象并退避，不得当作内容变化。

**存储影响**：304 只需更新元数据/头。单文件对象可原地更新头（Nginx 已验证）；双文件可用元数据 rename。**这是 T4 选择单文件或稳定 Body 路径的重要理由。**

**分类：借鉴改造（RFC 逻辑自研）。**

### 5.5 T8：Grace/Keep/stale-on-error

**参考实现 [L]**

- Varnish `EXP_Ttl`/`EXP_Ttl_grace`；`HSH_Lookup` 在 grace 内返回 stale 并触发 background fetch。
- Nginx `use_stale`、`cache_background_update`、`stale_updating`/`stale_error`（`ngx_http_upstream.c:875-1001,4715`）。
- ATS `HIT_STALE`/`HIT_WARNING`/`serving_stale_due_to_write_lock`。

**推荐**

- 当前 T3b 的 `staleAllowed` 已编码 `must-revalidate`/`proxy-revalidate`/`s-maxage`；T8 只需在其上叠加 Grace/Keep/max_stale/错误分类。
- 先实现 T7，再实现 T8；不要提前在 T4 中混入 stale 状态。
- 保留 Varnish 的“Grace 内不等待 busy object”优化，但必须确保 `must-revalidate` 不被绕过。

**分类：借鉴改造。**

### 5.6 Admin、指标、日志

- Nginx `X-Cache` 状态名（`HIT/MISS/BYPASS/EXPIRED/STALE/UPDATING/REVALIDATED`）已被需求采用；这是命名借鉴，不是代码复用。**[L]**
- Varnish/ATS/Envoy 的 stats 可参考指标命名，但本项目只应注册低基数指标；不要引入完整管理面。
- 当前 `log.go` 已使用 zerolog，字段固定；保持。**[L]**

**分类：暂不需要（完整 Admin/指标）；保留最小日志。**

### 5.7 PROBE、Range、Cloudflare 头、GTS 特殊逻辑

| 功能 | 参考 | 结论 |
| --- | --- | --- |
| PROBE/EDF/SHA-256 | Varnish background fetch、ATS cache scan | **暂不需要**；v1 依赖 TTL/正常请求回源；不要实现调度器 |
| Range/206 v2 | Nginx/Envoy range utils、ATS | **暂不需要**；v1 旁路，D30 已 Deferred |
| Cloudflare-CDN-Cache-Control 注入 | 无直接参考 | **暂不需要**；不影响本地缓存正确性，且需实测 CF-Cache-Status |
| GTS `/assets`/`/fileserver` 特殊代码 | 无 | **不写特殊代码**；只通过配置规则表达；`/fileserver` 默认关闭 |
| Admin CRUD/reload | Nginx purge 模块、Varnish CLI | **暂不需要**；重启足够；D36 Proposed |

---

## 6. Go 标准库、第三方库和框架替代分析

### 6.1 可直接替代或简化

| 能力 | 候选 | 当前代码 | 可减少 | 语义是否满足 | 依赖/许可 | 结论 |
| --- | --- | --- | --- | --- | --- | --- |
| Host/Port 规范化 | `net.SplitHostPort`、`net/netip` | `cache/key.go:179-297` 手工解析 | 约 60-100 行 | 满足；需保留保守拒绝与 DNS label 校验 | 标准库 | **建议替换** |
| 路径安全 | `os.Root`（Go 1.24+） | T4 计划尚未实现 | 避免 `..`/符号链接逃逸 | 满足对象路径在 root 内 | 标准库 | **T4 使用**（按 toolchain 核实） |
| 临时文件/原子替换 | `os.CreateTemp`、`os.Rename` | T4 计划尚未实现 | 基础原语 | 满足可见性原子；不保证掉电持久 | 标准库 | **直接复用** |
| 原子写封装 | `github.com/google/renameio/v2` | T4 计划尚未实现 | 约 50-100 行 | 原子替换、同文件系统、fsync；**Windows 不导出函数** | Apache-2.0，v2.0.2（2026-01）**[D]** | 可选；非必要 |
| LRU | `container/list` + map | T4 计划 64 分片/复杂 LRU | 约 50-100 行 | 满足；需要自定义容量/过期 | 标准库 | **建议直接复用** |
| LRU（第三方） | `github.com/hashicorp/golang-lru/v2` | T4 计划 | 约 50 行 | 满足；线程安全、可回调 | MPL-2.0，v2.0.7（2023）**[D]** | 不推荐：MPL 与额外依赖，收益低 |
| Tee/限流 | `io.TeeReader`、`io.MultiWriter`、`io.LimitReader` | T5 计划 | 部分 | 满足；需自行处理 Close/取消 | 标准库 | **直接复用** |
| 哈希 | `crypto/sha256` | `key.go`/T4 计划 | 0 | 满足 | 标准库 | **保留** |
| 头规范化 | `net/textproto`、`http.CanonicalHeaderKey` | `key.go`/`matcher.go`/`response_headers.go` | 部分 | 满足 canonical 名称；不要手写 | 标准库 | **保留/继续使用** |
| Content-Type | `mime.ParseMediaType` | `candidate_decision.go:193` | 0 | 满足 SSE 判定 | 标准库 | **保留** |
| HTTP 日期 | `http.ParseTime` | `freshness.go:172` | 0 | 满足 RFC 1123/850/asctime | 标准库 | **保留** |
| JSON 严格解析 | `encoding/json` token/Decoder | `rules.go` 当前不严格 | 0 | 重复键/大小写/null 需 token 扫描 | 标准库 | **保留 + 补严格层** |
| YAML | `gopkg.in/yaml.v3` | `yaml.go`/`layer.go` | 0 | 满足；保留现有依赖 | 已有 | **保留** |
| 日志/指标 | `zerolog`/`prometheus` | `log.go`/计划 | 0 | 满足 | 已有 | **保留** |

### 6.2 不能直接替代

| 库 | 结论 | 原因 |
| --- | --- | --- |
| `golang.org/x/sync/singleflight` | **不建议直接替换 FlightGroup** | `Do`/`DoChan` 只共享完成后的值；不能表达 leader 流式 tee/等待者读文件；需自定义包装。[D] |
| `golang.org/x/sync/semaphore`/`errgroup` | 可选，不必要 | 简单信号量/`sync.WaitGroup` 足够；引入需白名单/ADR。 |
| `github.com/pquerna/cachecontrol` | **不作为 runtime 替代** | v0.2.0（2023）基于 RFC 7234 风格；解析器对重复/冲突指令、未知语法、qualified 处理不如当前严格；`parse` 对多字段/引号/冲突不具备当前三态语义。可作为测试 oracle。[D] |
| `github.com/bartventer/httpcache` | 不适用 | 私有客户端 RoundTripper 缓存，不是共享反向代理缓存。 |
| Souin | 不适用为依赖 | 完整框架/存储抽象；只借鉴 RFC 辅助函数与 304 合并。 |
| bbolt/Badger/Pebble/NutsDB/Redis | 不引入 | 与 D4 标准库文件存储冲突；变更需新 ADR。 |
| `log/slog` | 不替换 | 沿用 cloudflared zerolog。 |
| `golang.org/x/time/rate` | 不引入 | 未在上游模块；仅为限速增加依赖不值得；v1 不做 PROBE。 |

### 6.3 结论

- **不需要新增第三方依赖即可完成 v1 核心**：标准库 + 现有 `zerolog`/`yaml.v3`/`prometheus` 足够。
- 唯一值得认真评估的第三方库是 `renameio/v2`（原子写），但标准库 `os.CreateTemp`/`os.Rename` + 显式 fsync 已能覆盖；不要为了少写 100 行引入额外许可/平台限制。
- `net/netip` 和 `container/list` 是最明确的“替换自研、零依赖”收益点。
- `pquerna/cachecontrol` 只能作为对照/测试 oracle；不要用它替换 `cachecontrol.go`。

---

## 7. 建议直接复用

| 内容 | 具体来源 | 用法 |
| --- | --- | --- |
| `net/netip`、`net`、`net/url` | Go 标准库 | Host/Port/IPv6/默认端口规范化 |
| `os.CreateTemp`、`os.Rename`、`os.Root`、`os.File.Sync` | Go 标准库 | T4 临时文件、原子替换、路径 containment、可选持久化 |
| `io.TeeReader`、`io.MultiWriter`、`io.LimitReader` | Go 标准库 | T5 边转发边落盘、大小上限 |
| `container/list` + map | Go 标准库 | T4 简单 LRU |
| `sync`、`sync/atomic`、`context` | Go 标准库 | 锁、独立计数、取消、生命周期 |
| `crypto/sha256` | Go 标准库 | Base Key、Body 哈希 |
| `mime.ParseMediaType`、`http.ParseTime`、`net/textproto` | Go 标准库 | SSE、HTTP 日期、头 canonical 化 |
| `testing`、`net/http/httptest`、`t.TempDir` | Go 标准库 | 纯函数、集成、临时存储测试 |
| `github.com/rs/zerolog` | 现有依赖 | 结构化日志 |
| `gopkg.in/yaml.v3` | 现有依赖 | 缓存 YAML 配置 |
| Nginx `X-Cache` 状态命名 | `ngx_http_cache.h:17-24` | 只复用命名/语义，不复用 C 代码 |
| Varnish Grace/Keep 语义 | `cache_expire.c:69-96` | 只复用概念，不复用 C 代码 |

---

## 8. 建议借鉴改造

| 主题 | 参考实现 | 具体借鉴 | 改造点 |
| --- | --- | --- | --- |
| 变体查找 | Nginx `ngx_http_file_cache_read` 547-620、`reopen` 1277-1306 | 主键打开→读 Vary 名称→计算 variant→二次键打开 | 用 Go index/manifest；处理 `Vary: Host`；限制候选数 |
| 变体 marker | Squid `StoreEntry::adjustVary` 665-737 | 独立 marker 对象记录 Vary 头并指向变体 | 用内存/元数据 manifest，不存伪 HTTP 对象 |
| Vary allowlist | Envoy `VaryAllowList` 127-143、`createVaryIdentifier` 375-412 | 默认只允许已知 Vary 头，未知头不缓存 | v1 可固定 AE-only；或配置 allowlist |
| 文件对象 | Nginx `ngx_http_cache.h:128-144`、`file_cache_set_header` 1310-1372 | 单文件头+Body；头含 key/variant/freshness/validator | 用 JSON/二进制头；保留 Body 偏移 |
| 304 头更新 | Nginx `update_header` 1501-1629 | 校验 uniq/长度/关键头后原地更新 | 单文件直接写头；双文件 rename 元数据 |
| 304 合并 | Souin `refreshStoredHeaders` 1467-1486 | 保留 CL/内部头、删 Age、过滤 hop-by-hop | 增加 RFC 9111 §4.3.4 validator 选择、Vary 重建 |
| cache lock | Nginx `file_cache_lock` 404-543 | 单 updater + timeout + wait | Go 用 per-key mutex/条件变量；等待者上限 |
| busy object | Varnish `HSH_Lookup` 427-690、`HSH_Unbusy` 1036 | busy/waitinglist、grace 不等待 | Go channel + flight 状态机；leader 独立 Context |
| Grace/Keep | Varnish `EXP_Ttl`/`EXP_Ttl_grace` | TTL/grace/keep 分离 | 复用 T3b `staleAllowed`；T8 实现 |
| LRU/淘汰 | Nginx `file_cache_expire` 1868+、Squid `store_repl_lru.cc` | LRU + 失效/超 Keep 优先 | 先简单 map/list；不预做 64 分片 |
| 恢复 | Nginx loader 2116-2159 | 启动扫描、临时文件跳过、头校验 | 单文件/稳定路径扫描；schema 隔离 |
| 容量 | Nginx manager 2029-2113 | `max_size`/`min_free` | 账本含临时文件/trash/在途预留 |
| 请求失效 | RFC 9111 §4.4 | unsafe 方法后失效目标 URI | 当前未实现；需先裁决 PD-06 |
| 条件请求 | Souin `Revalidator`/`rfc/revalidation.go` | If-None-Match/If-Modified-Since 解析 | 用 `net/http` 头 + 自研 RFC 选择 |
| 缓存策略接口 | Envoy `CachePolicy`（`cache_policy.h`） | key/cacheability/freshness 分离 | 当前 policy/pipeline 已接近；无需引入 Envoy |

---

## 9. 建议保留自研

| 模块 | 理由 | 备注 |
| --- | --- | --- |
| T2 Base Key/D50 | cloudflared 的 `RoundTrip` 接入、XFP 信任边界、固定 scheme token 均为项目特有 | 保留；Host/Port 解析可换 `net/netip` |
| T2 请求准入 | Cookie/Authorization/Signature 默认旁路、unsafe path、GET Body 等共享 Tunnel 安全边界 | 保留；补 unsafe 失效 |
| T2b AE 解析/规范化 | D42 要求 q/wildcard/identity 完整保留；没有现成 Go 库满足 | 保留；Vary 范围可缩小 |
| T3a 三态响应准入 | fail-closed、CE/Trailer/CL 严格检查比参考项目更保守 | 保留 |
| T3b freshness/Age | RFC 9111 严格实现；pquerna 不够严格 | 保留 |
| T3c 响应头快照 | hop-by-hop/动态 Connection/受保护头处理完整 | 保留 |
| 严格 Cache-Control parser | 需要“未知忽略/非法旁路/重复冲突”三分类；pquerna 不满足 | 保留；合并两个 parser |
| FlightGroup（T6） | 流式 tee + 等待者读文件 + 取消/上限，标准库无等价物 | 自定义；借鉴 Varnish |
| 日志字段/低基数指标 | 复用 zerolog，满足 OBS | 保留 |
| 配置层（D43） | 字段级覆盖/规则整体替换是项目决策 | 保留；必须接线 |

---

## 10. 建议替换

| 当前实现/计划 | 替换为 | 理由 | 影响 |
| --- | --- | --- | --- |
| `cache/key.go:179-297` 手工 host/port 解析 | `net.SplitHostPort` + `net/netip` | 减少边界错误与代码量；标准库 | 不影响 D50/Key 版本；需回归测试 |
| `cache/candidate_decision.go` 采样候选判定 | 删除/移出发布构建，或消费 `responsePipeline` | 与生产准入不一致；无产品价值 | 减少 ~1,500 行采样代码；E-003 证据工具需另存 |
| `cache/env.go:80` `ParseYAMLConfig` 活跃路径 | `ParseYAMLLayer` + `ConfigLayer` 合并 | 消除两套 YAML/默认值/严格性 | D43 接线；删除重复结构 |
| T4 `bodies/<generation>.body` + `meta/<key>.json` + 64 分片 + 复杂租约 | 单文件对象或稳定 Body 路径 + per-key commit lock + 简单 LRU | Nginx 证明更简单；减少崩溃窗口/文件数/测试矩阵 | 需改 architecture §8；R-01/R-02 裁决后 |
| T4 默认 `durability=meta/full` + 目录 fsync | 默认 `none`；`full` 可选 | 缓存可丢弃；Nginx 不 fsync；避免平台/写放大 | R-02 裁决；T4b 简化 |
| T4 64 分片/后台淘汰器 | 单 map + `container/list`；按数据再分片 | 未测量优化（F-091） | T4c/T4e 简化 |
| `hashicorp/golang-lru/v2`（若考虑） | `container/list` | 避免 MPL/依赖；LRU 很小 | 无依赖 |
| `pquerna/cachecontrol` 作为 runtime | 保留自定义 parser；它只作 oracle | 语义/严格性不匹配 | 不新增依赖 |

---

## 11. 建议暂不实现

| 功能 | 原因 | 处理 |
| --- | --- | --- |
| PROBE/T9/EDF/SHA-256 调度 | Deferred from v1；复杂度高；当前目标可用 TTL/PURGE | 保持 Deferred；不要写 `probe.go`/`scheduler.go` |
| Range/206 v2（D30） | 边界/If-Range/压缩复杂；v1 旁路已安全 | 保持 Deferred；不要为 Range 改存储 |
| Admin CRUD/reload（D36） | 重启足够；暴露面/认证需单独评审 | 只保留最小 status/purge（若批准） |
| Cloudflare-CDN-Cache-Control 注入（D21） | 不影响本地缓存；需实测 CF-Cache-Status | 默认关闭；可后续 |
| 完整 Vary（PD-01 A） | 当前目标无证据需要；候选索引/T4 成本高 | 先评估 AE-only；由维护者裁决 |
| `allow_cookie_public`/`assume_public_media` 运行时 | v1 不实现；安全风险 | D55：显式 true 禁用 Cache + Warn（F-053/054） |
| GTS `/assets`/`/fileserver` 特殊代码 | 配置规则已能表达 | 不写特殊分支；`/fileserver` 默认 false |
| 完整 Admin/Prometheus 指标集 | 先保证 HIT/MISS 正确 | 只保留必要计数；后续扩展 |
| Windows 原子缓存 | Go `os.Rename` 非 Unix 不保证原子；R-02/PD-18 | 默认禁用或 best-effort；只承诺 Linux |
| 64 分片/复杂 LRU/访问时间持久化 | 未测量；Nginx 结构更简单 | 先用简单结构；基准后再优化 |
| 自定义 `Scheduler`/`Rate`/EDF 接口 | PROBE 未实现 | 不要进入 v1 代码 |

---

## 12. 对现有架构、requirements、R-01、R-02、T4 计划的影响

### 12.1 `architecture.md`

| 章节 | 当前 | 本报告建议 | 影响 |
| --- | --- | --- | --- |
| §5.1 变体 | `baseKey || variantHash`；隐式 AE；完整 Vary | 先裁决 PD-01；若 AE-only，去除通用 Vary 名称/候选；若完整 Vary，增加 manifest/二次键 | 影响 T2b/T4/T6 |
| §8.1 布局 | Body 每 generation + 单 Base Key meta | 单文件或稳定 Body 路径 + variant 维度；不要 generation 目录 | **R-01** |
| §8.2 原子提交 | Body 先、meta 后、fsync 可配 | 保持“Body 先、meta 后/单文件 rename”；默认不 fsync；增加启动校验 | **R-02** |
| §8.3 索引/租约 | 64 分片、refcount、LRU、trash | 单 map/list + per-key commit lock + fd 读取；按数据再分片 | T4c/T4d/T4e |
| §9 Flight | leader tee + waiter 读文件 | 保留；借鉴 Varnish busy/waitinglist | T6 |
| §10 再验证 | ETag/LM、304 合并 | 保留；补 RFC 9111 §4.3.4 选择、Vary 重建、CL/CE | T7 |
| §12 PROBE | Deferred | 保持 Deferred；不要实现 | 范围 |

### 12.2 `requirements.md`

- CACHE-003 的“支持 `Vary`”若按完整 Vary 实现，会显著推高 T4/T6；建议通过 PD-01 明确 v1 范围（AE-only + 非 AE 旁路），必要时走 RCP。**[L]/[I]**
- STORE-003/004 的容量/恢复要求可保留，但实现方式应允许“单文件/稳定路径 + 启动校验”，不必强制 generation/64 分片。**[I]**
- STATIC-003 的 singleflight/后台更新/stale 需要 T6/T7/T8；当前仍未实现，不能标记完成。
- HTTP-003 的“不得无界 `io.ReadAll`”与 T5 设计一致；应保留。
- **D1 与 `upstream.lock` 不一致**：D1 仍写 `2026.3.0`，锁文件已写 `2026.12.0`/Go `1.27.4`；在修订 D1 或回退锁文件前，不应把任一版本称为“唯一验收基线”。**[L]**

### 12.3 R-01（Variant 元数据路径）

- 当前 `meta/<key>.json` 无 variant 维度，与 `baseKey || variantHash` 不一致；**T4a 不能按现布局定稿**。**[L]**
- 本报告推荐：先裁决 PD-01；若 AE-only，`meta/<key>/<aeVariant>.json` + `bodies/<key>/<aeVariant>` 即可；若完整 Vary，采用方案 A（每 variant 独立文件）或 baseKey manifest，并增加候选上限。
- R-01 的“旧 generation 读租约保护”在单文件/稳定路径方案下可由打开 fd 语义解决（Linux），但需测试。

### 12.4 R-02（fsync/rename durability）

- 本报告推荐默认 `durability=none`：临时文件+rename+启动校验；只有显式 `full` 才 fsync 文件与父目录。理由：缓存可丢弃；Nginx 不 fsync；掉电丢对象可接受，但不能命中半成品。**[L]/[I]**
- Linux 上 `rename` 可见性原子；目录 fsync 保证目录项持久；Windows 不保证；PD-18 应明确只承诺 Linux。
- `renameio/v2` 可作为可选实现，但标准库足够；不要为 Windows 假装原子。

### 12.5 T4 计划

- **不建议按现计划直接编码**；先完成 PD-01/PD-02 和 R-02 裁决，再修订 T4a/T4b/T4c/T4d/T4e。
- 建议保留 T4f 故障注入测试目标，但按简化布局调整。
- T4 完成仍不等于允许 HIT/MISS；T5/T6/T7 仍需独立授权。**[L]**

---

## 13. 按优先级排序的后续工作建议

### P0（阻断正确性与路线）

1. **裁决 PD-01/PD-02**：建议评估 AE-only + 非 AE Vary 旁路；明确 CE 支持集合。未裁决前不要实现 HIT/存储。
2. **修订 T4 设计**：单文件或稳定 Body 路径；取消 generation 目录/64 分片/默认 fsync；用 per-key commit lock + 启动校验；更新 R-01/R-02/T4 文档后再编码。
3. **移除采样器出发布路径**：E-003 完成后删除或 build tag 隔离；至少修复 CE/203/204/T3c 口径差异。
4. **修复 Vary 查找前置条件**：`Vary: Host` 处理、候选索引/二次键、候选上限；未解决前不得开放 HIT。
5. **收敛配置路径**：`FromEnv` 走 `ConfigLayer`；删除/变薄 `ParseYAMLConfig`；补 JSON 严格化。

### P1（首个可用闭环）

6. T5：`io.TeeReader`/`io.LimitReader` 流式写临时 Body；EOF 校验 CL/哈希/Trailer；取消不提交。
7. T6：自定义 FlightGroup；leader 独立 Context；等待者上限；不可缓存/失败各自回源；Grace 内不等待。
8. T7：条件请求、304 选择/合并、200 替换、Vary 重建、缺 Body 回 MISS；借鉴 Nginx `update_header`/Souin `refreshStoredHeaders`。
9. 替换 Host/Port 解析为 `net/netip`；统一规则/Key authority 规范化。
10. 简单 LRU + 容量账本；用基准决定是否分片。

### P2（健壮性/可观测）

11. T8 Grace/Keep/stale-on-error；在 T7 稳定后实现。
12. 最小指标/日志；Admin 仅保留最小、默认关闭。
13. 崩溃/掉电/磁盘满/inode 不足故障注入；真实 Transport/Edge 采样。
14. 上游 `2026.12.0` + Go 1.27.4 的完整组装/代理回归。

### P3（明确不做/延后）

15. PROBE/T9、Range v2、Admin CRUD、Cloudflare 头注入、完整 Vary（若 AE-only 足够）、Windows 原子缓存。

---

## 14. 尚未核实的事项和证据缺口

| ID | 事项 | 状态/影响 |
| --- | --- | --- |
| G-01 | 未在 Go 1.27.4 下运行 `2026.12.0` 的 `go build ./...`/`go test ./...` | 本机 Go 1.24.4；当前 `cache` 测试在临时模块（`2026.3.0` go.mod）通过，**不能替代** 2026.12.0 验证 |
| G-02 | 未运行真实 cloudflared + origin + Edge 的集成回归 | HIT/MISS 仍关闭；T3d 只透传 |
| G-03 | 未测量 Edge→cloudflared 的 `Accept-Encoding` 分布 | D42 的 AE 旁路可能使缓存收益接近 0（F-015） |
| G-04 | 未做崩溃/掉电/磁盘满/inode 不足注入 | T4 设计仍是计划；R-02 未裁决 |
| G-05 | 未验证 Windows/macOS | PD-18 仍 proposed；Go `os.Rename` 非 Unix 不保证原子 |
| G-06 | 未做 benchmark/pprof/内存测量 | F-090；64 分片/复杂 LRU 无数据支持 |
| G-07 | 未逐行审计 ATS/Squid/Envoy 全部源码 | 只审查目标文件/函数；结论限于所列路径 |
| G-08 | `pquerna/cachecontrol` 只核对 v0.2.0；未做安全/维护状态评估 | 官方 pkg.go.dev：Apache-2.0，2023 发布；不作为 runtime 依赖 |
| G-09 | `os.Root`/Go 1.24+ API 细节未在 `2026.12.0` 工具链下实测 | 需按实际 Go 版本核实 |
| G-10 | PD-01/02/12/17 仍 proposed | 本报告不改变状态；所有推荐均为条件性 |
| G-11 | `references/README.md` 未更新；R-02 中“references 为空”已过时 | 本轮只记录事实，不修改旧文档 |
| G-12 | 未运行 `scripts/check-patch-boundary.sh 2026.12.0` | 无代码变更；留待后续组装验证 |
| G-13 | D1 与 `upstream.lock` 的版本不一致未裁决 | 影响“按 2026.3.0 还是 2026.12.0 验收”；需维护者先统一基线 |

---

## 15. 最终结论

### 15.1 推荐保留/替换/复用

| 类别 | 内容 |
| --- | --- |
| **保留自研** | T2 Base Key/请求准入、T2b AE 规范化（范围可缩小）、T3a 三态响应准入、T3b freshness/Age、T3c 快照、严格 Cache-Control parser、FlightGroup、D43 配置层 |
| **借鉴改造** | Nginx 变体二次键/Vary marker、Nginx 文件头/update_header/cache lock/loader/LRU、Varnish busy object/Grace/Keep、Souin 304 合并、Envoy VaryAllowList/策略接口 |
| **直接复用** | `net/netip`、`os.CreateTemp`/`os.Rename`/`os.Root`、`io.TeeReader`/`MultiWriter`/`LimitReader`、`container/list`、`crypto/sha256`、`http.ParseTime`、`mime.ParseMediaType`、`net/textproto`、现有 zerolog/yaml.v3 |
| **建议替换** | 手工 Host/Port 解析→`net/netip`；采样候选判定→删除/复用生产管线；两套 YAML→ConfigLayer；T4 generation/64 分片/默认 fsync→单文件或稳定路径+简单 LRU+默认 none |
| **暂不需要** | PROBE/T9、Range v2、Admin CRUD、Cloudflare 头注入、完整 Vary（若无证据）、GTS 特殊代码、Windows 原子缓存、复杂 LRU/分片 |

### 15.2 对“是否自研”的最终判断

- **T2/T3/D50 自研是合理的**：它们是共享 Tunnel 缓存的安全与协议边界，成熟项目没有可直接嵌入 cloudflared `RoundTrip` 的 Go 实现。
- **T2b 不应继续扩张**：完整 Vary 的成本高于当前目标收益；建议先按 PD-01 缩小到 AE-only 或增加最小 manifest。
- **T4/T6 不应从零发明**：应借鉴 Nginx/Varnish 的成熟结构，把自研限制在 Go 适配层和错误处理；不要把 C 项目的完整功能照搬。
- **采样器不是产品**：应在证据目标完成后退出发布路径，避免与生产策略双轨漂移。

### 15.3 工作区与边界确认

- 本轮只新增本报告；未修改 Go 源码、测试、补丁、`architecture.md`、`requirements.md`、决策登记册、R-01/R-02/T4 计划和测试矩阵。
- 未执行 `git commit`、`git push`、`git add`。
- HIT/MISS 仍未开放；T4/T5/T6/T7 未启动。
- 报告中的推荐**不构成决策**；PD-01/02/12/17 状态仍以 `docs/review/decision-register.md` 为准。
- **D1 与 `upstream.lock` 的版本不一致仍需维护者裁决**；本轮未修改 D1、未回退锁文件。

---

## 16. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-11 | 初版：盘点 8 个本地参考项目、当前 T1/T2/T2b/T3/D50 实现、T4-T9 未实现项；按“直接复用/借鉴改造/保留自研/建议替换/暂不需要”分类；给出 T4/T6/T7 的具体参考实现、标准库替代分析与优先级建议。未修改任何源码/测试/补丁/既有文档。 |
