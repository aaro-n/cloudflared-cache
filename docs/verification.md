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

## 未覆盖范围

- 本次不是缓存功能验收：`Engine.RoundTrip` 仍为透传骨架，缓存 key/policy/store/HIT/MISS/revalidation/stale/Admin/metrics 运行时尚未实现。
- 未运行 GoToSocial 真实部署 E2E、性能/内存测量、`go test -cover`、Release 工作流或 GitHub Actions；这些状态不能标为通过。
- 代码/测试发生变化后必须重新组装/验证；进入 PR 前应在目标提交上重跑，并把结果关联到实际提交和 CI/PR。
