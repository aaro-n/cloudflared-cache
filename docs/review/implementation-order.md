# 建议实施顺序与任务卡

- 建立日期：2026-12-08
- 基线：HEAD `4f6a1c9`；上游 `2026.3.0` / `d2a87e9`；缓存运行时仍是透传骨架
- 依据：`docs/review/findings.md` + `docs/review/adjudication.md` + `docs/review/pending-decisions.md`
- 性质：**建议顺序，不是实施授权。** 每个任务开始前必须确认关联决策已批准（见任务卡的“门”列）
- **2026-12-12 说明：** 本文件是 2026-12-08 的任务卡快照；基线已由 D51 切到 `2026.12.0` / Go `1.27.4`。T4 的当前计划以 `docs/review/t4-implementation-plan.md` 和 D52 为准；PD-01 已 Accepted B。
- **2026-12-17 范围收敛：** 本文件是历史任务卡。已 `Abandoned` 的只有尚未实现的产品功能/扩展（T8/T9/T10/T14、ACC-2B-4、ACC-2C/ACC-2D、SBOM/cosign/SLSA、多架构等）；E-002/E-003 采样执行不在 0.1.0 范围且非交付阻断；T11、T13、真实 CI/GHCR/Release 验证、漏洞扫描等验收/发布验证工作为 `Pending`，不标 Abandoned，不再按旧任务卡直接执行；当前功能状态见 [`docs/feature-status.md`](../feature-status.md)。

## 0. 总原则

1. **先契约、后代码**：未冻结的 RFC/项目策略不进入实现；不得在代码里“顺手决定”。
2. **一次一个可验证增量**：每个任务只改允许文件，先写失败测试，再实现。
3. **不越界**：`cache/` 不 import `proxy`/`ingress`/`connection`/`orchestration`/`config`；上游只通过 `patches/` 修改；不碰 `connection/**`、`ingress/**`、`cfio/**`、`stream/**`、`websocket/**`。
4. **验证后再声称完成**：未运行的命令不得写成通过；验证在 `.build/<tag>/` 或临时 worktree 进行。
5. **不删测试、不降安全规则**：不得为了通过测试删除安全准入或修改 Accepted 决策。
6. **核心包覆盖率 > 70%**，但覆盖率不等于协议正确性；协议项必须有表驱动/行为测试。

### 0.1 统一验收命令

在仓库根：

```sh
./scripts/assemble.sh 2026.3.0
./scripts/check-patch-boundary.sh 2026.3.0
go run ./scripts/filesize/main.go
```

在 `.build/2026.3.0/`：

```sh
GOPROXY=https://goproxy.cn,direct GOSUMDB=off go build ./...
GOPROXY=https://goproxy.cn,direct GOSUMDB=off go test ./cache/...
GOPROXY=https://goproxy.cn,direct GOSUMDB=off go test -race ./cache/...
GOPROXY=https://goproxy.cn,direct GOSUMDB=off go vet ./cache/...
```

已知环境问题：`ingress` 的 `TestConcurrentRequestsToSameDst` 在本机因 ICMPv6 不可用而失败；未修改的上游同样失败。验证时用 `-skip TestConcurrentRequestsToSameDst` 排除，不为此改上游代码。

---

## 阶段 A：设计与真值（1–2 天）

**目标**：让文档、ADR、需求、测试矩阵一致；冻结进入实现前必须确定的项目策略。**不写缓存数据路径。**

### T-A1 文档真值修订

- **关联**：F-001、F-047、F-063；ADJ-15
- **允许修改**：`README.md`、`docs/README.md`、`docs/architecture.md`、`docs/implementation-plan.md`、`docs/schedule.md`、`docs/testing.md`、`docs/phase0-recon.md`、`docs/config-reference.md`、`docs/gotosocial.md`、`docs/requirements.md`、`docs/decisions.md`（仅删除过期措辞/补链接，不改 Accepted 状态）
- **禁止**：改 `cache/`、`tests`、`patches/`；改任何决策状态；把审计建议写成 Accepted；删除历史记录
- **必须先写**：无代码测试；写一个“状态词扫描”脚本/清单（Accepted/Proposed/待确认/未实现/Deferred），作为文档 DoD
- **实现要求**：
  - D42/D43/D44 统一为 Accepted；D34–D36 仍 Proposed；
  - `architecture.md` §5.1 删除旧 AE“按 token 排序”，引用 D42b；
  - `architecture.md` §10 补 304 三份输出/validator/客户端 200/304；
  - `architecture.md` §5.1/§6 补 Vary 支持范围、请求 no-store、unsafe 失效、204/HEAD；
  - `OBS-001` 改为“X-Cache 可选；Age 复用必须生成”；
  - `gotosocial.md` 改为“无客户端条件 200+Body；条件匹配可 304”；
  - `docs/README.md` D1-D44、验证状态改为“当前 HEAD 未复跑”；
  - `CACHE-005` 负缓存承诺按 PD-19 处理。
- **验收**：状态扫描无矛盾；链接有效；`git diff` 只含文档；独立 review 无“旧状态/旧 AE/旧 304”残留。

### T-A2 冻结未决决策

- **关联**：PD-01～PD-20；ADJ-02～ADJ-17
- **允许修改**：`docs/decisions.md`（新增 Proposed/Accepted 记录）、`docs/review/pending-decisions.md`（状态标记）
- **禁止**：未批准就把 Proposed 写成 Accepted；在代码中实现未批准选项
- **要求**：逐项裁决 PD-01～PD-20；每个决策只解决一个独立问题；写明 RFC 性质（A/B/C）与项目策略（D）的区别；记录未采纳选项。
- **验收**：每个 PD 有 `Accepted`/`Deferred`/`Rejected` 状态；关联 F 的“待 PD-xx”可关闭或明确延期。

### T-A3 测试矩阵

- **关联**：F-003、F-077；ADJ-14
- **允许修改**：`docs/testing.md`；新增 `docs/review/test-matrix.md`
- **禁止**：把未实现测试标为通过；用覆盖率替代行为测试
- **要求**：矩阵列至少包含：场景、输入、观察点、需求编号、来源 F、已有/目标、阶段（B/C/D）、是否 Deferred。
- **验收**：P0 项均有目标测试；阶段 C/D 的测试可在未实现时失败；独立 review 检查矩阵没有“空验收”。

### T-A4 外部实验计划

- **关联**：F-015、F-025、F-046、F-100；ADJ-17
- **允许修改**：新增 `docs/review/experiments.md`；`docs/verification.md` 仅追加实验记录
- **禁止**：在生产请求路径记录原始头/用户内容；未获批准修改 `ingress/origin_service.go` 或 `DisableCompression`
- **要求**：
  - Edge 入站 AE 脱敏分类观测；
  - GoToSocial 普通响应 + 条件请求采样；
  - no-transform × Transport 自动解压矩阵；
  - XFP 覆盖/剥离/多值实验。
- **验收**：实验协议、脱敏字段、记录格式、决策点明确；数据足以回答 PD-01/02/15。

---

## 阶段 B：配置与验证基线（1–2 天）

**目标**：D43 严格性落到活跃路径；未实现配置不再静默生效；验证可复现。**仍不写缓存数据路径。**

### T-B1 JSON 严格化

- **关联**：F-050；D43；PD-20（YAML 部分在 T-B2）
- **允许修改**：`cache/rules.go`、`cache/rules_test.go`
- **禁止**：只靠结构体解码拒绝重复键/大小写/null；改变 D43 的缓存子树边界；改上游 JSON 解析
- **先写失败测试**：`TestJSONRulesDuplicateKey`、`TestJSONRulesCaseKey`、`TestJSONRulesNull`、`TestJSONRulesTopLevelNull`、`TestJSONRulesNestedNull`
- **实现要求**：前置 token 扫描（重复键、非小写键、null 全位置）；结构解码与前置扫描对同一输入解释一致；错误含字段路径。
- **验收**：上述测试先失败后通过；`go test ./cache/...`；`go vet`。

### T-B2 YAML 统一与严格性

- **关联**：F-051；D43；PD-20
- **允许修改**：`cache/yaml.go`、`cache/layer.go`、`cache/env.go`、对应测试
- **禁止**：保留两套运行时解析；静默忽略顶层未知键；把未使用 Anchor 当错误；未定义 Alias 静默通过
- **先写失败测试**：空文件 `{}`、顶层未知键拒绝、多文档拒绝、4 MiB 限制、未使用 Anchor 通过、Alias/merge key 按裁决、未定义 Alias 报错。
- **实现要求**：`FromEnv` 改用 `ParseYAMLLayer`；独立缓存文件只允许 `cache` 顶层键；单文档；大小限制与 `ParseYAMLConfig` 一致或更严格；删除旧 `ParseYAMLConfig` 或改为薄 adapter。
- **验收**：YAML/JSON 同语义；`TestYAMLEmptyConfig`、`TestYAMLTopLevelUnknown`、`TestYAMLMultiDocumentRejected`、`TestYAMLAnchorUnusedOK`、`TestYAMLAliasPolicy`、`TestYAMLMergeKeyPolicy`；`go test ./cache/...`。

### T-B3 主配置 `cache:` 使用 ConfigLayer

- **关联**：F-052；D43；PD-07（如涉及未实现字段）
- **允许修改**：新增 `patches/0002-config.patch`、`patches/README.md`、`docs/architecture.md`（字段类型）
- **禁止**：直接改 `.build` 中的上游文件后不生成补丁；改 `config/configuration.go` 之外的上游文件；把运行时 `Config` 指针化
- **先写失败测试**：`TestMainConfigLayerPresence`、`TestMainConfigExplicitZero`、`TestMainConfigRulesReplace`（在组装后运行）
- **实现要求**：`Cache *cache.ConfigLayer`（或等价 presence 结构）；CLI 仅显式 flag 置 Set；合并后统一 `Validate`；反射同步测试防字段漂移。
- **验收**：组装后 `go test ./cache/...` + 相关上游包；`check-patch-boundary.sh` 通过；补丁只做字段+接线。

### T-B4 未实现功能配置（D55：禁用 Cache + Warn）

- **关联**：F-053、F-054；PD-07
- **允许修改**：`cache/config.go`、`cache/config_test.go`、`docs/config-reference.md`
- **禁止**：静默接受显式启用的未实现功能；D55 要求禁用 Cache + Warn（不得 fail-fast，也不得静默）
- **先写测试**：`TestD55SetupCacheConfigUnsupportedExplicit`、`TestD55DefaultMetricsDoesNotDisableCache`
- **实现要求**：D55 下上述字段显式启用即禁用 Cache + Warn（Tunnel 继续）；解析器仍返回带字段名的错误；`metrics` 采用显式设置标记，不改默认值。
- **验收**：默认配置可启动；显式启用 → Cache 禁用 + Warn；JSON/YAML 一致；`go test ./cache/...`。

### T-B5 环境变量与 Validate 纯净性

- **关联**：F-055、F-056、F-060
- **允许修改**：`cache/env.go`、`cache/config.go`、对应测试
- **禁止**：`Validate` 做文件系统 I/O；两次读环境导致 TOCTOU
- **先写失败测试**：`TestEnvExplicitEmpty`、`TestValidateNoFilesystemIO`、`TestLoadFromInjectedEnv`、`TestSourceAfterEnvOverride`
- **实现要求**：`LookupEnv` 语义；单次 getenv 快照/`LoadFrom`；token 文件检查移到初始化；`Source` 反映最终来源。
- **验收**：三态（未设置/空/显式 false）可区分；`Validate` 纯函数；`go test ./cache/...`。

### T-B6 规则字段与匹配语义

- **关联**：F-057、F-058、F-059；PD-08
- **允许修改**：`cache/rules.go`、`cache/yaml.go`、`cache/config.go`、对应测试、`docs/config-reference.md`
- **禁止**：默认 `hosts: ["*"]` 不文档化；Key 与 matcher 使用不同 host/path 规范化
- **先写失败测试**：`TestHostsDefaultShadowing`、`TestRequestHeadersSemantics`、`TestValidateRuleFields`、`TestHostNormalizationConsistency`
- **实现要求**：显式 hosts（若 PD-08 选择必填）；头名大小写、缺失 vs 空、多值任一/全部、value 大小写策略固定；path 以 `/`、extension 以 `.`；host 小写/去尾点/端口分离统一。
- **验收**：YAML/JSON 一致；`example.com.` 与 `example.com` 一致；`go test ./cache/...`。

### T-B7 可复现验证基线

- **关联**：F-002；ADJ-14
- **允许修改**：`docs/verification.md`（追加记录）
- **禁止**：把历史结果写成当前通过；在审计工作区做破坏性修改
- **要求**：仓库外临时 worktree/副本，检出目标 commit，跑 `assemble.sh`/build/test/race/vet/门禁；记录 commit、Go 版本、命令、退出码、关键输出。
- **验收**：`verification.md` 绑定 commit；干净组装可复现；失败明确记录失败，不写通过。

---

## 阶段 C：协议纯函数（3–5 天）

**目标**：用纯函数 + httptest 固化 HTTP 语义；**不接磁盘缓存**。每项先写失败测试。

### T-C1 D42b AE/CE 纯函数

- **关联**：F-011、F-012、F-013、F-014；D42b；PD-02/03/13
- **允许修改**：新增 `cache/acceptencoding.go`、对应测试
- **禁止**：按可接受编码集合归并；用户可配置 allowlist；修改 Transport；只按原始 Header 字符串猜表示
- **先写失败测试**：q 值/wildcard/identity/q=0/多字段/重复冲突/非法语法/多行首空/CE 链/CL 一致性
- **实现要求**：`parseAcceptEncoding`、`canonicalAcceptEncoding`、`ceAcceptable`；变体 Key 保留 q/wildcard；隐式 AE 与显式 Vary 去重；未知 CE→BYPASS；存储表示与 HIT 二次校验用同一函数。
- **验收**：D42b 契约矩阵全行通过；真实 `newHTTPTransport` + `httptest` 断言；不接磁盘。

- **当前状态（2026-12-08）**：

  | 阶段 | 状态 |
  | --- | --- |
  | P0.1 入站 Header 勘容 | 已完成（本地报告） |
  | P0.2 资源预算审查 | 已完成（本地报告） |
  | P0.3 语法与预算口径核查 | 已完成（本地报告） |
  | P2 接口冻结 | 已完成 |
  | P1 测试规格与红灯测试 | 已编写，P3 后已转绿 |
  | 8 KiB 文档定义冻结 | 已完成（architecture §5.1、implementation-plan §4.3） |
  | P3 AE parser + canonical + AE 维度预算早停 | `verified`（范围限定：P6 复审无 High/Medium、cache 包测试通过；未做 RFC 逐字核对、完整回归、fuzz、真实 Transport、Engine 集成） |
  | P6 独立只读复审 | 完成（`p6-ae-review.md`） |
  | P3 收尾（F-102 补测） | 完成（q 全量 0..1000、预算组合、大小写重复、控制字符） |
  | T2 完整变体 Key 与预算 | 未开始（未获实施批准） |

  P3 只覆盖 AE 维度；CE（PD-02）、多字段合并（PD-13）与完整 Vary 预算（T2）均未实现；F-101 保持 `Verified`。F-102/F-103 保持 Open：F-102 测试已补但未关闭，F-103 在 T2 设计中重新评估头部总量与 CPU 风险。

### T-C2 Vary 支持范围与候选

- **关联**：F-010、F-011；PD-01
- **允许修改**：新增 `cache/vary.go`、`cache/key.go`（如需要）、对应测试
- **禁止**：无界全盘扫描；写入拒绝其他 Vary 但 HIT 允许旧对象；隐式 AE 与显式 Vary 重复计入
- **先写失败测试**：absent vs empty、多行、大小写、`Vary:*`、候选上限、Vary 名称变化、重启恢复（纯函数/元数据层）。
- **实现要求**：按 PD-01 选完整或 AE-only；存储与查找同一支持范围；候选索引有界；旧 schema/不支持 Vary 隔离；304 Vary 变化重建（纯函数）。
- **验收**：`TestVaryAbsentVsEmpty`、`TestVaryMultiLineAndCase`、`TestVaryVariantLookup`、`TestVaryStarNeverStored`、`TestVaryCandidateLimit`。

- **当前状态（2026-12-08）**：T2a 纯函数（Vary 解析、presence、预算、Hash）16/16 测试通过，临时哨兵已移除，并通过第三轮独立只读复审，登记为 `verified`（范围限定）。T2b 候选索引、Base Key 冻结、304 更新、持久化与 Engine 接线未开始；PD-01 仍 `proposed`；F-103 仍 Open。

### T-C3 Cache-Control / freshness / Age

- **关联**：F-024、F-036、F-037、F-038、F-042、F-049；PD-17；ADJ-05/08
- **允许修改**：新增 `cache/cachecontrol.go`、`cache/freshness.go`、对应测试
- **禁止**：逗号简单切分；把请求指令当响应 MUST；把未知指令当旁路；用本地时区/非单调时钟
- **先写失败测试**：请求/响应方向、no-store/private/no-cache、s-maxage、must-revalidate、Expires 非法、Date 缺失/非法、Age 多值/非法/溢出、unknown、immutable fresh/expired、ignore_origin_no_cache 组合
- **实现要求**：方向分离；未知忽略；非法/冲突旁路（D）；s-maxage 隐含 proxy-revalidate；Date 缺失接收时间；Expires 非法过去；Age 生成/解析；单调时钟。
- **验收**：`TestSMaxAgeImpliesProxyRevalidate`、`TestMustRevalidateNoStale`、`TestDateExpiresInvalid`、`TestAgeMultiValueAndInvalid`、`TestUnknownCacheControlIgnored`、`TestImmutableFreshAndExpired`。

### T-C4 304 纯函数

- **关联**：F-030、F-031、F-032、F-033；PD-04；ADJ-03
- **允许修改**：新增 `cache/revalidate.go`、`cache/response_headers.go`（合并部分）、对应测试
- **禁止**：泛化 `mergeHeaders` 后期待自然符合 RFC；用 304 的 CL 更新存储；把源站 304 无条件转发；把 Set-Cookie 写入共享元数据
- **先写失败测试**：strong/weak/none validator、无匹配不更新、无客户端条件 200+Body、条件匹配 304、ETag 不匹配 200、CL 不更新、CE 不更新、Vary 重建、Body 缺失→MISS、Set-Cookie 策略
- **实现要求**：三份输出分开；§3.2 添加/替换+例外；§4.3.4 选择；§4.3.2 客户端形态；v1 先 ETag/Last-Modified 两条路径。
- **验收**：`Test304StrongValidatorMatch`、`Test304NoMatchingValidatorDoesNotUpdate`、`Test304UnconditionalReturns200`、`Test304ConditionalReturns304`、`Test304DoesNotMergeContentLength`、`Test304DoesNotChangeWireContentEncoding`、`Test304VaryChangeReindex`。

### T-C5 再验证请求构造

- **关联**：F-026；ADJ-11
- **允许修改**：新增 `cache/request.go`、对应测试
- **禁止**：复用被 origin 改写的 `req`；丢失 `Connection`/空 UA/`Cf-Warp-Tag-*`/`disableChunkedEncoding`；用客户端 Context 做后台刷新
- **先写失败测试**：`TestRevalidationRequestFidelity`（URL/Host/Header 与首次对照）、hostHeader、matchSNI、tag 头、取消。
- **实现要求**：快照 key 输入；每次 origin 调用新请求；保留原始公网 Host/URL/Header；让 `httpService.RoundTrip` 重新执行改写；引擎级 Context。
- **验收**：第二次请求与首次一致；无客户端取消连带；`go test ./cache/...`。

### T-C6 HIT / 响应头合成（纯函数）

- **关联**：F-034、F-035、F-039、F-040；ADJ-04/08
- **允许修改**：新增 `cache/response_headers.go`、`cache/hit.go`、对应测试
- **禁止**：只设 `ContentLength` 不写 Header；204 写 CL/TE；把 hop-by-hop/Proxy-* 回放；无条件添加 CL 到 304/HEAD
- **先写失败测试**：200/203 HIT CL、204 无 CL、HEAD 元数据、hop-by-hop 剥离、Proxy-* 排除、未知端到端头保留、Status/Proto/Request、Body Close。
- **实现要求**：非 204 HIT 写 Header CL + 字段；204 NoBody；深拷贝 Header；剥离 hop-by-hop；设置 Status/Proto/Request；Body 关闭释放租约。
- **验收**：`TestHITContentLengthHeader`、`TestNoContentResponse`、`TestHITHopByHopStripped`、`TestHITBodyCloseReleasesLease`。

---

## 阶段 D：缓存数据路径（4–7 天）

**目标**：实现最小可靠闭环：请求/响应准入 → MISS tee → 原子提交 → HIT → 再验证/失效；再做并发与故障注入。**每个子任务只做一个可验证增量。**

### T-D1 请求/响应准入

- **关联**：F-020、F-021、F-043、F-045；PD-05/06
- **允许修改**：`cache/engine.go`、新增 `cache/policy.go`、对应测试
- **禁止**：未匹配规则写入；不安全方法读写缓存；请求 no-store 落盘；GET Body 缓存；响应 no-store/private/Set-Cookie 落盘
- **先写失败测试**：方法/Cookie/Authorization/Signature/Range/Upgrade、请求 no-store 写侧、GET Body、响应状态/CE/Vary、unsafe 2xx/3xx 失效、4xx/5xx 不失效、跨源不失效。
- **验收**：`TestRequestNoStoreDoesNotStore`、`TestGetWithBodyBypass`、`TestResponseNoStoreNotStored`、`TestUnsafeMethodInvalidatesTarget`、`TestCrossOriginLocationNotInvalidated`。

### T-D2 Store + MISS tee

- **关联**：F-071、F-072、F-073；ADJ-13
- **允许修改**：新增 `cache/store.go`、`cache/body.go`、对应测试；`cache/engine.go` 仅接线
- **禁止**：注册半成品；写失败截断客户端响应；max_size 不含在途；无界 goroutine/内存
- **先写失败测试**：临时文件/原子 rename、取消、超 max_object_size、磁盘满、写失败继续转发、客户端断开、容量预留、并发同 Key 提交。
- **验收**：`TestAtomicCommit`、`TestDiskWriteFailureKeepsClientResponse`、`TestClientAbortNoCommit`、`TestCapacityReservation`、`TestConcurrentCommitSingleWinner`。

### T-D3 HIT + FlightGroup

- **关联**：F-070、F-034、F-035；PD-16
- **允许修改**：新增 `cache/flight.go`、`cache/hit.go`（接线）、`cache/engine.go`、对应测试
- **禁止**：leader 绑定首个客户端 Context；失败/不可缓存共享结果；队列满默认 503；HIT 未预打开/校验就发头
- **先写失败测试**：100 并发成功只回源一次、leader 失败等待者各自回源、队列满直接回源、等待者取消不取消 leader、HIT CL/204/Body Close。
- **验收**：`TestConcurrentMissSingleOrigin`、`TestLeaderUncacheableWaitersRetry`、`TestWaiterLimitBypass`、`TestHITContentLengthHeader`、`-race` 通过。

### T-D4 再验证与 304 接线

- **关联**：F-026、F-030、F-031、F-032、F-033；PD-04
- **允许修改**：`cache/engine.go`、`cache/revalidate.go`、对应测试
- **禁止**：复用被改写请求；304 无条件转发；304 CL 更新存储；Body 缺失仍返回 304；Set-Cookie 入共享元数据
- **先写失败测试**：MISS→304/200 第二次请求保真、validator 匹配、无客户端条件 200、条件匹配 304、CL/CE 不变、Vary 重建、Body 缺失 MISS。
- **验收**：`TestRevalidationRequestFidelity`、`Test304StrongValidatorMatch`、`Test304UnconditionalReturns200`、`Test304MissingBodyFallsBackToMiss`。

### T-D5 失效与 generation

- **关联**：F-020、F-023；PD-06/11
- **允许修改**：`cache/engine.go`、`cache/store.go`、对应测试
- **禁止**：只删当前命中变体；跨源失效；旧 generation 复活；违反 LIFE-001
- **先写失败测试**：POST 2xx 后全部变体不命中、4xx/5xx 不失效、在途 MISS + 失效竞态、PURGE/刷新竞态、重启恢复策略。
- **验收**：`TestUnsafeMethodInvalidatesAllVariants`、`TestInvalidationRaceWithInFlight`、`TestPurgeDoesNotResurrect`、重启恢复测试。

### T-D6 GoToSocial E2E

- **关联**：F-100；ADJ-17
- **允许修改**：测试/夹具/文档；不改生产代码（除非 E2E 暴露已裁决缺陷，另开任务）
- **禁止**：用普通 GET 结果冒充 304 证据；未开启 `/fileserver` 却声称零读写；记录用户内容
- **要求**：`/assets` 缓存/304 路径；`/fileserver` 默认零读写；S3 302 旁路；带 Cookie/Authorization 不共享。
- **验收**：E2E 记录；`/assets` 命中/验证符合 D42b/304 契约；`/fileserver` 指标 BYPASS；无跨用户命中。

### T-D7 故障注入、race、性能基线

- **关联**：F-073、F-090、F-077
- **允许修改**：测试/基准/文档
- **禁止**：无数据增加 worker/分片/异步队列；用异步队列掩盖慢盘；跳过 race
- **要求**：磁盘满/权限/损坏/慢盘/取消/panic；HIT/MISS 延迟、分配、goroutine、恢复时间；disabled/BYPASS A/B。
- **验收**：故障注入通过；`-race`/`vet`；基准报告；无敏感日志。

---

## 4. 里程碑与门禁

| 里程碑 | 完成条件 | 阻塞 |
| --- | --- | --- |
| M-A 契约冻结 | T-A1/T-A2/T-A3 完成；PD-01～PD-20 有状态 | 无 |
| M-B 配置基线 | T-B1～T-B7 完成；干净组装可复现；严格 JSON/YAML；未实现功能禁用 Cache + Warn | M-A |
| M-C 协议纯函数 | T-C1～T-C6 完成；表驱动/httptest 通过；不接磁盘 | M-A（T-C2 需 PD-01） |
| M-D 最小闭环 | T-D1～T-D5 完成；MISS/store/HIT/revalidate/invalidate；race/vet/故障注入 | M-B + M-C |
| M-E 发布候选 | T-D6/T-D7；GTS E2E；性能基线；独立 review High 清零；补丁边界/文件门禁 | M-D |

## 5. 每个任务的完成定义（DoD）

1. 关联 F/ADR/规范链接已写清；未批准决策不实现。
2. 先提交失败测试（或在任务记录中保留失败输出），再实现。
3. 只改允许文件；未越界；未改 Accepted 决策。
4. `go test ./cache/...`、`-race`、`vet`、`go build ./...` 通过；相关上游测试通过（排除已知 ICMPv6）。
5. 覆盖率：核心包 > 70%；协议项有行为测试。
6. 日志无 Body/Cookie/Authorization/Signature/完整 query/token；字段符合 OBS-003。
7. 文档同步：需求/配置/架构/测试/验证记录。
8. 补丁边界/文件规模门禁通过；上游补丁未扩散。
9. 独立只读 review 完成；High 项清零或有明确延期记录。
10. 验证记录绑定 commit；未运行的检查不得写成通过。

## 6. 不建议现在做的事

- 不要实现 PROBE/EDF/SHA-256（Deferred）。
- 不要实现 Admin/metrics/CF 头注入（v1 后期）。
- 不要引入新依赖（`x/sync`/`pquerna`/rate/clock）除非有覆盖评估和 ADR。
- 不要为了“完整 Vary”先写没有候选索引的半成品。
- 不要在没有 Edge AE 数据前承诺 `/assets` 命中率。
- 不要在没有性能数据前做 64 分片/异步写盘/通用 Scheduler。
- 不要把 `no-transform` 标为已完整支持；先做 Transport 集成实验。
- 不要在未批准 PD 的情况下实现多行 AE、客户端条件请求、304 Set-Cookie 转发、同源 Location 失效等策略项。
