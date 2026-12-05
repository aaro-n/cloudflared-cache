# 本地验证记录

> 本文记录一次真实执行的本地验证命令与结果，不替代 CI、PR 检查或缓存功能验收。

## 2026-12-06：cloudflared 2026.3.0 基线

- 工作区提交：不可用。当前编辑工作区没有 `.git` 元数据，无法记录本项目 commit hash；以下证据对应当时磁盘上的工作区快照，不是可关联 PR 的 CI artifact。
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

## 未覆盖范围

- 本次不是缓存功能验收：`Engine.RoundTrip` 仍为透传骨架，缓存 key/policy/store/HIT/MISS/revalidation/stale/Admin/metrics 运行时尚未实现。
- 未运行 GoToSocial 真实部署 E2E、性能/内存测量、`go test -cover`、Release 工作流或 GitHub Actions；这些状态不能标为通过。
- 代码发生变化后必须重新组装/验证；进入 PR 前应在具备 Git 元数据的 checkout 中重跑，并把结果关联到实际提交和 CI/PR。
