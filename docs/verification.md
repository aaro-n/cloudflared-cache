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

## 未覆盖范围

- 本次不是缓存功能验收：`Engine.RoundTrip` 仍为透传骨架，缓存 key/policy/store/HIT/MISS/revalidation/stale/Admin/metrics 运行时尚未实现。
- 未运行 GoToSocial 真实部署 E2E、性能/内存测量、`go test -cover`、Release 工作流或 GitHub Actions；这些状态不能标为通过。
- 代码/测试发生变化后必须重新组装/验证；进入 PR 前应在目标提交上重跑，并把结果关联到实际提交和 CI/PR。
