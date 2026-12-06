# 本地验证记录

> 本文记录一次真实执行的本地验证命令与结果，不替代 CI、PR 检查或缓存功能验收。

## 2026-12-06：cloudflared 2026.3.0 基线

- 工作区提交：验证执行时尚无 `.git` 元数据，无法记录本项目 commit hash；以下证据对应当时磁盘上的工作区快照，不是可关联 PR 的 CI artifact。之后建立的本地初始提交为 `955f077`，但该验证未在此提交上重跑。
- 工具链：`go version go1.24.4 linux/amd64`。
- 上游：`upstream.lock` 锁定 tag `2026.3.0`，commit `d2a87e9b93456ad7f82417400f4209d513668487`，Go `1.24.0`。
- 执行命令（仓库根目录）：

  ```sh
  go version && ./scripts/verify.sh 2026.3.0
  ```

- 结果：`verify OK (2026.3.0)`。
  - 文件规模门禁通过，0 warnings。
  - 按 lock 组装成功；0001、0003、0004、0005 补丁均应用成功。
  - Patch boundary 通过。
  - `go build ./...` 通过。
  - `go test` 相关包通过：`cache`、`proxy`、`ingress`、`ingress/middleware`、`ingress/origins`、`orchestration`、`config`、`cmd/cloudflared/tunnel`。
  - 按仓库已知环境限制，测试命令使用 `-skip TestConcurrentRequestsToSameDst`；该上游测试可能因本机 ICMPv6 不可用失败，不得因此修改上游代码或移除测试。
  - `go test -race ./cache/...`、`go vet ./cache/...` 通过。
  - cloudflared 二进制构建成功，`version` 命令可运行，显示 `DEV (built unknown)`。

## 2026-12-06：文档回填与配置校验修正（未提交，工作区状态）

- 工作区提交：本次验证在未提交的工作区上执行，无对应 commit hash；工作区同时包含尚未提交的 D42 系列文档改动和本轮改动。提交后须在目标 commit 上重跑。
- 本轮内容：文档回填（`config-reference.md` 校验表/解析语法/probe 说明、D34 措辞、T1 补丁清单、组装目录示例、架构章节号）与两项代码修正（`probe.scheduler` 枚举校验、决策日志移除 `method` 字段）。
- TDD 记录：`TestValidateProbeSchedulerEnum`、`TestEngineLogFixedFields` 先确认失败（后者暴露 `method` 字段），实现修正后通过；`TestEngineDisabledEmitsNoLog` 为回归锁（当前行为已正确，不做实现变更）。
- 执行命令：`./scripts/verify.sh 2026.3.0`，结果 `verify OK (2026.3.0)`：文件门禁 0 warnings、组装 4 补丁、patch boundary、`go build ./...`、相关包测试（按约定 `-skip TestConcurrentRequestsToSameDst`）、`go test -race ./cache/...`、`go vet ./cache/...`、二进制构建均通过。
- 仍然未覆盖：见下节；缓存数据路径仍未实现。

## 2026-12-06：RULE-001 范围修正与 D44（Accepted）

- 本轮内容：新增 D44（v1 规则匹配仅限请求阶段属性；响应头规则匹配条件延期至 v2；JSON/YAML 均支持 `request_headers`），经维护者当日确认状态为 Accepted；`requirements.md` RULE-001 收窄；`testing.md`/`config-reference.md`/`implementation-plan.md`/`schedule.md` 同步；`cache/rules.go` JSON 规则补齐 `request_headers` 解析。
- TDD 记录：`TestParseRulesJSONRequestHeaders` 先确认失败（`unknown field "request_headers"`），实现后通过。
- 提交拆分：`01ab7a4`（docs：D42/D43 决策记录、排期与配置文档对齐）、`eda8c46`（cache：scheduler 枚举校验与决策日志字段修正）已先行提交；本条对应的 D44 变更在包含上述两个提交的工作树上执行下述门禁，并以同一内容提交。
- 执行命令：`./scripts/verify.sh 2026.3.0`，结果 `verify OK (2026.3.0)`：文件门禁 0 warnings、组装 4 补丁、patch boundary、`go build ./...`、相关包测试（按约定 skip ICMPv6 用例）、`go test -race ./cache/...`、`go vet ./cache/...`、二进制构建均通过。门禁在提交前于与提交内容一致的工作树上执行。
- 待办：D42/D43 仍为 Proposed 门槛，未决前不进入 T1 merge 接线与 T2/T3 运行时。

## 2026-12-06：D42a Transport 事实调查与 D42/D43 决策细化

- 工作区提交：D42/D43 决策细化与 D42a 证据分两个 docs 提交入库（见下）；门禁在下述工作树状态运行。
- D42a：在 `.build/2026.3.0/ingress/` 放置临时夹具（源码存档于 `docs/fixtures/ingress-ae-probe_test.go.txt`，不进门禁、不进 tracked 上游/补丁），用真实 `newHTTPTransport` + `httptest` 采集 2 源站模式 × 6 AE 输入共 12 例：自动补 gzip、透明解压删 CE/CL 头与 `ContentLength=-1`、空值等价缺失、显式 AE 透传含协议违规情形。数据与结论记录于 `phase0-recon.md` §4.4.1。该证据只供 D42b 契约决策，不代表缓存行为已实现或 D42 已决。
- 决策细化：D42 拆分 D42a/D42b、加入表示边界与存储表示问题；D43 加入 ConfigLayer 方向与未决问题；D34–D36 补充延期与专项安全评审要求；testing/schedule/README 同步。
- 执行命令：`cd .build/2026.3.0 && go test ./ingress/ -run TestAEProbeTransportBehavior -v`（全部 PASS，仅观察日志）；`./scripts/verify.sh 2026.3.0` → `verify OK (2026.3.0)`（门禁含全部常规项，且夹具留存于 .build 时不影响既有测试套件）。
- 待办：D42b 契约决策（维护者确认后才翻 Accepted）；D43 最终机制确认；D42/D43 未决前不进入 T1 merge 接线与 T2/T3 运行时。

## 2026-12-06：D43 解析器探针（YAML/JSON 字段显式状态）

- 实验性质：只验证 yaml.v3 与 encoding/json 对字段出现/缺失/null/重复键/大小写的识别能力，不修改正式 `cache.Config`，不接线任何来源。夹具存档于 `docs/fixtures/cache-config-layer-probe_test.go.txt`，复制为 `.build/2026.3.0/cache/zz_layer_probe_test.go` 后运行 `go test ./cache/ -run TestConfigLayerParserProbe -v`。
- 结果（两侧一致的部分）：`enabled: false`、`max_size: 0`、`ttl: ""` 均能经自定义 Unmarshaler 正确识别为显式设置（Set=true）；`rules: []` 两侧均识别为显式空列表；未知字段、类型错误两侧均报错；空文档两侧均为 EOF 错误（实现时需显式决定空文件的语义）。
- 危险差异（供 D43 机制选型）：
  1. **YAML `rules: null` 被静默当作未设置**（Set=false、无错误）：yaml.v3 对 null 不调用 UnmarshalYAML，Optional 的 Set/Null 机制在 YAML 路径无法拒绝 null；如需拒绝，必须先解码为 `yaml.Node` 检查或在其他层校验。JSON 路径经自定义 UnmarshalJSON 能正确报错。
  2. **JSON 重复键静默 last-wins**（无错误），YAML 重复键报错。JSON 要拒绝重复键需自定义逐 token 解码或后置校验，标准 encoding/json 无开关。
  3. **大小写行为不一致**：YAML 对 `Enabled` 报未知字段错误；JSON 对 `{"Enabled":true}` 大小写不敏感回退匹配并被接受。D43 需统一（建议显式拒绝非精确小写键或明确文档化）。
  4. **`rules: [null]` 元素**：YAML 静默丢弃 null 元素（结果空列表）；JSON 产生一个零值规则（Name=""，会被现有 CFG-005 空名规则校验拦截）。两侧都不在解析层报错。
- 结论：Optional/ConfigLayer 机制可行，但 YAML null、JSON 重复键、JSON 大小写回退三处需要 D43 机制设计明确处理；本实验不改变任何决策状态。

## 2026-12-06：D42b/D43 裁决入库 + D43 配置层机制阶段 A

- 决策：D42（含 D42b 缓存表示契约，变体 Key 修正为保留 q 值/wildcard 的规范化完整协商指令）与 D43（ConfigLayer + 前置严格校验，限定缓存配置子树）经维护者裁决改为 Accepted，记录于 `01284a2`。
- 实现（阶段 A，机制不接线）：新增 `cache/layer.go`：`Optional[T]`、`ConfigLayer`（与 Config 字段一一对应）、`FlexDuration`/`FlexByteSize`/`Rate` 的 YAML 解码、`ParseYAMLLayer` 两遍严格解析（小写规范键、拒绝 null 全位置/重复键/别名，限定 `cache:` 子树，空文件视为空层）、反射 `applyLayer`（rules 整体替换，显式空清空）。新增 `cache/layer_test.go`：字段同步、单字段覆盖、显式 false、rules 四态、层链、YAML 矩阵（含 `1d`/`2/min` 语法）、规则元素严格解码与端到端 parse→apply。
- TDD：测试先行（`ConfigLayer` 未定义时编译失败），实现后全部通过；`TestLayerConfigFieldSync` 抓住 Source/Warnings 非配置字段并加入跳过表。
- 执行：`./scripts/verify.sh 2026.3.0` → `verify OK (2026.3.0)`（含 `go test ./cache/...`、`-race`、`vet`、门禁 0 warnings；`layer.go` 331 行 / `layer_test.go` 320 行）。未覆盖：env/CLI/主配置来源接线、`TUNNEL_CACHE_RULES` JSON 严格化、D42b AE 纯函数（下一阶段）。

## 未覆盖范围

- 本次不是缓存功能验收：`Engine.RoundTrip` 仍为透传骨架，缓存 key/policy/store/HIT/MISS/revalidation/stale/Admin/metrics 运行时尚未实现。
- 未运行 GoToSocial 真实部署 E2E、性能/内存测量、`go test -cover`、Release 工作流或 GitHub Actions；这些状态不能标为通过。
- 代码/测试发生变化后必须重新组装/验证；进入 PR 前应在目标提交上重跑，并把结果关联到实际提交和 CI/PR。
