# 本次审计的基线验证记录

- 记录日期：2026-12-08
- 记录人：Zed 审计代理（只读审计阶段）
- 项目 HEAD：`4f6a1c996c1e867353a22720604fc56baa918c22`（`cache: implement D43 config-layer mechanism (stage A)`）
- 上游锁定：`2026.3.0` / `d2a87e9b93456ad7f82417400f4209d513668487`（与 `upstream.lock` 一致）
- 组装目录：`.build/2026.3.0/`（已存在；其 `cache/` 与仓库 `cache/` 逐文件一致，`diff -qr` 无输出）
- Go：`go1.24.4 linux/amd64`

> 本记录只证明“下列命令在指定目录执行并得到下列结果”，不证明缓存数据路径正确，也不替代 CI/PR 证据。未执行 `./scripts/assemble.sh` 的干净重组装。

## 1. 执行的命令与结果

| 命令 | 工作目录 | 结果 |
| --- | --- | --- |
| `git rev-parse HEAD` | 仓库根 | `4f6a1c9...` |
| `git -C upstream-cloudflared rev-parse HEAD` | 仓库根 | `d2a87e9...` |
| `diff -qr cache .build/2026.3.0/cache` | 仓库根 | 无输出（内容一致） |
| `GOPROXY=https://goproxy.cn,direct GOSUMDB=off go build ./...` | `.build/2026.3.0` | 成功 |
| `GOPROXY=https://goproxy.cn,direct GOSUMDB=off go test -count=1 ./cache/...` | `.build/2026.3.0` | `ok ... 0.024s` |
| `GOPROXY=https://goproxy.cn,direct GOSUMDB=off go test -race -count=1 ./cache/...` | `.build/2026.3.0` | `ok ... 1.098s` |
| `GOPROXY=https://goproxy.cn,direct GOSUMDB=off go test -count=1 -cover ./cache/...` | `.build/2026.3.0` | `ok ... coverage: 77.5% of statements` |
| `GOPROXY=https://goproxy.cn,direct GOSUMDB=off go vet ./cache/...` | `.build/2026.3.0` | 无输出（成功） |
| `./scripts/check-patch-boundary.sh 2026.3.0` | 仓库根 | `patch boundary OK (2026.3.0)` |
| `go run ./scripts/filesize/main.go` | 仓库根 | `file-size OK ... (0 warning(s))` |

## 2. 未执行/未证明的事项

- 未从干净目录重新运行 `./scripts/assemble.sh 2026.3.0`；`.build` 可能是既有产物。虽然 `cache/` 与 HEAD 一致、上游 commit 与锁一致，但不能据此声称“干净组装可复现”。
- 未运行完整上游测试套件；仅运行 `cache` 包测试、`-race`、`vet` 和 `go build ./...`。
- 未运行 `-skip TestConcurrentRequestsToSameDst` 的上游 `ingress` 测试；该项与缓存无关。
- 未执行 GoToSocial E2E、Edge 入站 AE 探针、X-Forwarded-Proto 实测、性能基准或故障注入。
- 未测量覆盖率之外的质量指标；77.5% 只反映当前配置/骨架测试，不代表缓存协议正确性。

## 3. 对审计结论的影响

- `2026-12-07-deepseek-full.md` 的 H-12（验证证据未绑定 commit、当前不可复现）**仍然成立**：本记录可绑定到 `4f6a1c9`，但 `docs/verification.md` 尚未更新，且未做干净组装。
- H-16（核心 HTTP 语义无可证伪测试）**仍然成立**：当前 77.5% 覆盖率是配置骨架覆盖率，测试中没有 HIT/MISS/Vary/304/unsafe invalidation 等协议路径。
- 本次运行不能把任何缓存协议问题标为“已实现”或“已验收”。
