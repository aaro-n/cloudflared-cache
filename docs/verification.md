# 本地验证记录

> 本文记录一次真实执行的本地验证命令与结果，不替代 CI、PR 检查或缓存功能验收。

## 2026-12-26：生产 Soak 起点记录（Pinepods + GoToSocial，两台）

- 两台真实生产机部署本项目镜像（digest 钉定 `sha256:66551b4d…f33ed4d2`，revision `4b33524`；真实主机名已脱敏，见 soak 文档头部说明），进入 1-2 个月 soak。完整部署配置、实测数据、判读与欠账见 `docs/acceptance/soak-2026-12-26-pinepods-gts.md`。
- Pinepods 生产机：warn=0；`/api/proxy/image` MISS→committed→HIT 全链路验证；发现五层拦截链（浏览器/CF 边缘/阿里 ESA cookie/会话/源站 gzip）导致命中率结构性偏低（0~4%）；全部容器重启经维护者确认为人工操作。
- GoToSocial 生产机（选项 B：`local_ttl 1h` + `ignore_origin_no_cache`）：warn=0；真实联邦流量（signature 256 / authorization 135 / method 113 / upgrade 6）全部正确旁路、零误存——安全设计首次在真实联邦环境验证。发现并解决 CF 边缘竞争（Bypass Cache Rule 后 `client_conditional` 冻结 36 零新增）；`/fileserver` 302+private 不可缓存定论。
- **当前阻塞（新发现，待实锤）**：identity 请求经 CF 后引擎看到的源站响应带压缩（`content_encoding_present` 1→4、committed=0），源站直连对 identity 不压缩、引擎原样转发请求头——推断 CF 边缘改写发往 tunnel 的请求 `Accept-Encoding`（与上文 2026-12-26 测试台条目"边缘统一改写 AE 为 gzip, br"方向一致）；判决实验为测试台 echo（mapping 回显源站实收 AE，测试台主机名见复现文档），对策为 CF Transform Rule 静态设 `Accept-Encoding: identity`（限该主机 `/assets*` 路径）。
- 状态：T13 维持 Pending（`/assets` MISS→HIT 闭环阻塞于上述判决）；D58 维持 Implemented / VPS Validation Passed 待 soak 复核；本条目不改变任何 Accepted 状态。

## 2026-12-26：D58/CFG-010/CFG-011/D55/LIFE-002 首次 VPS 实机验证（27 项通过，证据待归档）

- 执行方式与环境：维护者在 VPS 上按 AI 生成的脚本执行（AI 未远程连接 VPS）。链路：`test.8w.ee` → Cloudflare 边缘（NRT）→ 测试 Tunnel（token 注入）→ WireMock 3.13.2 源站容器（docker 网络直连）；容器 UID 65532（distroless nonroot）。完整可复现路径（全部命令/配置/实测反馈/修正史）见 `docs/acceptance/vps-repro-2026-12-26.md`。
- 镜像身份（已补验）：`ghcr.io/aaro-n/cloudflared-cache:test`，project revision `b7e9f145c4ced12df8cd20404c4b5c02890839f5`（= 本地 main HEAD，含 d0787d8 的 CFG-010/011）；upstream `2026.12.2` / `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df`；RepoDigest `sha256:85580907a58c9a61bf6b304270d05096f21092bab052d6d40e227db184fef46e`；`cloudflared version 2026.12.2 (built 2026-12-26-04:45 UTC cf.73fc76dfd2d2 cache.pipeline.b7e9f145c4ce)`。binary sha256 `2a2a8b59…a17b` 为镜像 label 声明值，未独立计算比对。
- 源站请求计数：WireMock `__admin/requests/count` 增量法（该部署 `requests/reset`/`requests/delete` 均 404，journal 以重启源站容器清零）。
- 27 项通过（逐项证据值见复现文档 §1，实测反馈见其 §6）：1 镜像身份；2 源站冒烟；3 启动三日志（`loaded rules=3 sources=env`、`store_ready writable=true`、无 `cache_disabled`）；4 公网路由+未匹配 BYPASS（`CF-Cache-Status: DYNAMIC`）；5 MISS；6 HIT 且 0 回源（`ignore_origin_no_cache` 实效）；7 DEBUG `cache_request`（key_hash 一致）；8 query 键隔离；9 Cookie BYPASS；10 Authorization BYPASS；11 POST BYPASS + PD-06A 失效（`cache_invalidate`）；12 no-store 不落盘；13 无 ignore 差分（每次 `If-None-Match`）；14 304 保守校验（源站 304 带 `Content-Length: 0` → `content_length_conflict` 拒合并、无条件回退）；15 304 合并命中（`reason=revalidated`）；16 TTL 内 0 回源；17 TTL 到期条件 304 HIT；18 重启持久化（objects=5、增量 0）；19 `STATUS_HEADER=false` 只关头；20 只读降级 `store_init_failed` + 数据无损恢复；21 Origin 宕机存活（502 + `cache_origin_error`）；22 金丝雀 cache 组件 0 泄漏；23 CFG-011 加载（rules=2 sources=standalone）；24 ASCII 顺序（10-first 先于 20-second）；25 禁用规则 BYPASS rule_disabled；26 CFG-010 日志分离（docker logs 仅启动行、`cache.log` 全 JSON engine 事件）；27 CFG-011 负向 ×3（`config_unreadable`/`config_invalid`×2，Tunnel 均继续 + 200 透传无状态头）。
- 补验（2026-12-26 归档前）：镜像 RepoDigest/upstream 标签/version 输出已捕获（见上）；`cache_close` 日志 `grep -c` = 1，关闭摘要至少出现一次确认。
- 环境/上游发现（不计为产品缺陷）：1. cloudflared 上游 debug 级请求转储输出完整请求头（含 Cookie/Authorization 值）与路径——结论：生产长期运行 info，debug 仅受控排障短期开启，期间日志按含敏感信息处理（cache 组件哨兵 0 泄漏只覆盖 `component=cache` 事件白名单，不覆盖进程整体；与 `operations.md` §5 边界声明一致）；2. CF 边缘将 Accept-Encoding 统一改写为 `gzip, br`（variant 稳定；多 AE 变体隔离因此无法经边缘验证）；3. WireMock 3.13.2 该部署无 journal 清零端点、304 默认 `Content-Length: 0`；4. 实测机器 docker-compose 为 standalone 形态。
- 配置归因（三段）：A 任务书版 `ignore_origin_no_cache` 拼写正确；B VPS 初始版（任何修复前）规则 JSON 字段残缺（`gnore_origin_no_cache` 缺 i 与引号）+ compose `t6-origin` 重复定义，按 D55 会 `config_invalid` 禁用缓存、compose 无法解析，历史失败运行未留日志放「B 为历史根因」属高概率推断而非已确认事实；C 实测执行版（原规则逐字保留 + 2 条对照规则），27 项全部在 C 上执行。
- 勘误（相对会话内总结报告）：HEAD 语义、path 前缀边界、private、Set-Cookie 不落盘、level=debug+继承静态 WARN 共 5 项当时未在 VPS 实际执行，已从清单撤下（底层行为由单元测试覆盖：`policy/head_semantics/response_admission/matcher/logging_config`）；清单重编为真实执行组成后仍为 27 项。Token 自检曾用占位符字面量 grep，无证明力，待真实自检。
- 未覆盖/保持 Pending：T13 GoToSocial `/assets` 真实冒烟（本轮源站为 WireMock，不得混同）；日志轮转（`operations.md` §5.2）；多 AE 变体；Host 不匹配 BYPASS（需第二公网主机名）；`output=stderr`/`format=text` 变体。
- 已归档（2026-12-26）：真实 Token 自检完成（getpass 方式，结果无命中，`t6-token-selfcheck.txt`）；七份证据文件（五份 `t6-*.out` + `t6-image-identity.txt` + 自检记录）已入库 `docs/acceptance/vps-evidence-2026-12-26/` 并逐项核对（27 项→证据映射见该目录 README；`t6-diag.out` 的客户端 IP/CF 连接标识入库前已脱敏，其余为原文；`t6-core.out`/`t6-304.out` 为历史首跑原件，其 FAIL 项均为脚本方法错误，翻案依据见复现文档 §8.2）。
- 状态建议：D58/CFG-010/CFG-011（本轮范围）与 D55/LIFE-002 的实机降级路径记为「VPS 实测通过（证据已归档）」；待归档项已全部完成，是否提升 Accepted 由维护者复核决定。T13 维持 Pending。

## 2026-12-25：删除 legacy `release-image.yml` 与测试环境隔离修复

- 背景与证据：legacy `.github/workflows/release-image.yml` 仍由 GitHub Actions schedule 触发（run `51764858493`，event `schedule`，commit `b7f534c`）；`check` job 判定 `skip=false`（`:latest` 不存在），`build` job 在 `verify.sh` 的 CI helper 测试阶段失败且未构建/推送。
- 根因（已本地复现）：legacy build job 的 “Export build inputs” 通过 `GITHUB_ENV` 导出 `IMAGE_NAME=ghcr.io/aaro-n/cloudflared-cache`、`PROJECT_SOURCE`、`RELEASE_TAG`；`scripts/verify.sh` 的 `run_isolated()` 未清理 `IMAGE_NAME`，而 `scripts/test-ci-candidate-workflow.sh` 的 fixture 以 `${IMAGE_NAME:-ghcr.io/example/repo}` 回退，导致 3 个断言失败并使 `test-ci-release-workflow.sh` 连带失败。本地设置同一 `IMAGE_NAME` 复现相同失败，不设置时全部 OK。
- 处置：删除 `.github/workflows/release-image.yml`（`main` 推送后其 schedule / `push v*` / `workflow_dispatch` 触发消失；历史 workflow runs 保留；既有镜像/tag/Release 不受影响）；不修改 `.github/workflows/pipeline.yml`、`scripts/pipeline-precheck.sh` 或任何 D64/D65 流程与 schedule 逻辑。
- 测试与隔离修复：`test-ci-scripts.sh`、`test-ci-build-flow.sh`、`test-ci-upstream-watch.sh` 将 legacy 断言改为“文件已删除”（保留 pipeline 与通用 identity 测试）；`test-ci-candidate-workflow.sh` 顶部清理项目构建环境变量并将自污染回归扩展到这些变量；`scripts/verify.sh` 的 `run_isolated()` 增加项目构建环境变量的 `env -u` 清理。
- 执行的检查与结果：`sh scripts/test-ci-candidate-workflow.sh` 在注入 `IMAGE_NAME`/`RELEASE_TAG` 等污染环境后 OK；`sh scripts/test-ci-release-workflow.sh` 在同类污染环境后 OK；`go run ./scripts/filesize/main.go`：`file-size OK`（35 warning，0 FAIL）；`./scripts/check-decisions.sh`：PASS；`./scripts/check-patch-boundary.sh 2026.12.2`：`patch boundary OK`；`GOTOOLCHAIN=go1.27.5 GOFLAGS=-mod=mod GOPROXY=off GOSUMDB=sum.golang.org EXPECTED_UPSTREAM_COMMIT=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df VERIFY_SKIP_ASSEMBLE=1 sh scripts/verify.sh 2026.12.2`：`verify OK (2026.12.2)`。
- 边界：仅覆盖本地验证与删除提交；删除生效后的远程 Actions 状态（不再出现 legacy schedule run）在推送后核对；D64/D65 现有发布与定时更新流程保持不变。

## 2026-12-25：b7f534c push 远程 pipeline 复验（AI gate PASS，`:test` 发布）

- 远程 run `51744823679`（commit `b7f534c`，event `push`，workflow `pipeline.yml`）：整体 `success`。
  - `precheck`、`verify` 均 `success`。
  - `ai-gate`：`BASELINE_STATUS=available`（按 D65 读取旧 `:test` 镜像 metadata 作为 AI 基线：baseline upstream `2026.12.2` / `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df`，baseline project `0f009c6a23caf01cb43caf6c36e49d71f70d48e4`），project change summary 不再截断；`AI compatibility result=PASS`，reason `no changes`，evaluator `cloudflare-workers-ai/@cf/meta/llama-3.3-70b-instruct-fp8-fast`。
  - `publish`：`:test` 镜像发布成功，digest `sha256:1b6b4c91a611c6faf0c889160ae7b9efdb1267ef61ab46cd38c010356c3561be`；project commit `b7f534c6672e5994b7b1c29af4e1a312f81436da`；upstream `2026.12.2` / `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df`；identity bundle artifact `17831784848`。
- 先前失败 run `51743549394`（`ed535f1`）的 `ai-gate` 失败（`project change summary is truncated`）已由 `b7f534c` 修复并在此 run 远程验证通过。
- 边界：仅覆盖 push main 的 test 路径；D64/D65 正式发布（release/promote/recover/schedule）远程复验、T13、D58 与漏洞扫描仍为 `Pending`，不在本记录中标记为通过。

## 2026-12-25：AI gate 项目 diff 截断修复（本地验证）

- 现象：push main run `51743549394`（commit `ed535f1`）`verify` 成功，`ai-gate` 以 `UNCERTAIN` 失败，reason 为 `project change summary is truncated`；未调用 Workers AI API。
- 根因：`scripts/project-change-summary.sh` 的 patch 摘要按文件名取前 8 个 `cache/`/`patches/` 文件；PD-06A 新增多个大体积 `_test.go` 文件占据全部 patch 名额和 24 KiB 字节预算，触发总预算降级与 `truncated:true`；生产源码 diff 本身仅约 16 KiB。
- 修复：patch 摘要仅选择 `cache/`、`patches/` 下的生产源码（排除 `*_test.go`），测试文件仍完整保留在 `files` 与 `commits` 摘要中；超限仍按 D65 保留 `truncated:true` fail-closed 语义，不放宽 gate 校验。
- 测试：`scripts/test-ci-ai-evidence.sh` 增加 fixture 断言 `cache/engine_test.go` 出现在 files 但不进入 patches。
- 执行的检查与结果：`sh scripts/test-ci-ai-evidence.sh` OK；`sh scripts/test-ci-ai-gate.sh` OK；`./scripts/check-decisions.sh` PASS；`filesize` OK（35 warning，0 FAIL）；`verify.sh 2026.12.2`：`verify OK (2026.12.2)`。本轮修复需推送后重新触发 pipeline 远程验证。

## 2026-12-25：PD-06A 非安全方法 target URI 失效与 D65 文档对齐（本地验证）

- 项目基线：分支 `t6-integration`，HEAD `0f009c6` + 本轮未提交工作区；保留既有未跟踪空文件 `failed` 不触碰。验证在已组装的 `.build/2026.12.2`（上游 commit `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df`，Go `1.27.5`）执行并同步 `cache/` 快照。
- 目标与实现（PD-06A / RFC 9111 §4.4，F-020）：
  - `cache/engine_invalidate.go`：在 `forwardMiss` 收到源站响应后，对非安全方法（非 GET/HEAD/OPTIONS/TRACE，含未知方法）的 2xx/3xx 响应失效 target URI；4xx/5xx/网络错误不失效；不扩展 `Location`/`Content-Location`（PD-06B 未实现）；日志为静态 `cache_invalidate` 事件，不包含路径/query。在 `origin.RoundTrip` 前捕获 ingress 方法，避免源站改写请求影响判断。
  - `cache/store_invalidate.go`：`invalidateBaseKey` 按 base key 原子扫描并移除全部 AE 变体，推进各变体 generation fence；与进行中的 retirement 协调（`ledgerRecord.Invalidated`），避免破坏退休账本或回滚复活；使用按 base key 的失效 token（有界 1024，溢出回退全局 seq fail-closed）封禁在写租约获取前到达的在途 MISS；元数据删除 I/O 失败按 LIFE-002 保留条目并返回错误供 WARN 降级。
  - `cache/store_stream.go`：`beginStreamWithInvalidation` 捕获请求开始时的失效快照；`commitStream` 将 generation fence 与失效 token 分开校验；仅 seq 失配时恢复旧 metadata，不留下指向已删文件的索引条目。
  - D65 文档对齐：README、`docs/feature-status.md`、`docs/upstream-maintenance.md`、`docs/testing.md`、`docs/review/release-system-freeze.md`、`docs/decisions.md`（D63 历史条款注记）与 `docs/verification.md` 统一为“test 读取旧 `:test` metadata 仅作 AI 基线输入，不参与构建跳过”；`upstream.lock` 注释明确为人工维护基线。
- 新增/更新测试：
  - `cache/pd06a_invalidation_test.go`：方法 2xx/3xx（含 204、无 AE 的 POST、未知方法、302/307）失效、全部 AE 变体失效、4xx/5xx/网络错误不失效、safe 方法不失效、`Location`/`Content-Location` 与跨 URI/跨源隔离、在途 MISS/200 再验证 fence（含 cleanup）、日志无路径/query。
  - `cache/pd06a_race_test.go`：写租约前 MISS fence、按 base key 隔离（无关 URI 失效不影响在途填缓）、304 刷新 fence、活跃 HIT reader 与失效并发。
  - `cache/pd06a_store_test.go`：按 base key 失效与在途 writer fence、retirement 成功路径与失败回滚路径不破坏账本/不复活、seq-only 拒绝恢复旧 metadata。
  - `cache/pd06a_logging_test.go`：`cache_invalidate` 静态日志与脱敏断言。
  - `cache/t6_edge_test.go`：更新 `TestT6NonGetBypassesCache` 断言（POST 不新增对象且触发 PD-06A 失效）。
- 执行的检查与结果：
  - `gofmt -l cache`：无输出；`go vet ./cache/...`：PASS。
  - `GOTOOLCHAIN=go1.27.5 GOFLAGS=-mod=mod GOPROXY=off go test -count=1 ./cache/...`：PASS；`go test -race -count=1 ./cache/...`：PASS。
  - `GOTOOLCHAIN=go1.27.5 GOFLAGS=-mod=mod GOPROXY=off GOSUMDB=sum.golang.org EXPECTED_UPSTREAM_COMMIT=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df VERIFY_SKIP_ASSEMBLE=1 sh scripts/verify.sh 2026.12.2`：`verify OK (2026.12.2)`（含全部 CI helper 测试、离线契约测试、组装快照、补丁边界、全包测试、cache race/vet、二进制构建）。
  - `go run ./scripts/filesize/main.go`：`file-size OK`（35 个既有 warning，0 FAIL）；`./scripts/check-decisions.sh`：PASS；`./scripts/check-patch-boundary.sh 2026.12.2`：`patch boundary OK`。
  - 独立只读复审（2026-12-25）：首轮 H1（invalidation 破坏在途 retirement）、M2（写租约前 MISS 竞态）、L1 ingress 方法捕获与 L2 文档漂移均已修复；第二轮发现的 seq-only 回滚丢失旧 metadata 与全局 seq 过度阻断已改为恢复旧 metadata + 按 base-key 失效 token（有界 1024，溢出回退全局 seq fail-closed）；终审确认无 High/Medium 正确性缺陷（M1：元数据删除 I/O 失败时索引条目保留为存储故障降级残留，已记录）。
- 状态与边界：本地实现、离线测试、race/vet 与独立复审完成；真实 VPS 验证（T13 `/assets`、`/fileserver` 零读写、D58）、漏洞扫描与 D65/D64 远程 GitHub Actions 复验仍为 `Pending`，本记录不将其标为已通过。

## 2026-12-25：AI gate 模型输出外层 code fence 兼容（本地验证）

- 现象：run `51729954804`（commit `5dc6278`）的 `ai-gate` job 返回 `UNCERTAIN`，reason 为 `model output failed gate schema validation`；`precheck` 与 `verify` 成功。
- 根因：模型返回文本可能被单个 markdown code fence（```json ... ```）包裹，严格 schema 校验此前直接拒绝；另外模型 reason 长度上限 2000 与输出截断到 500 不一致。
- 修复：`ai-compatibility-gate.sh` 在严格校验前仅剥离模型文本外层单个 code fence（不扫描正文、不接受多 fence 或 fence 外文本）；模型 reason 长度上限调整为 8000，最终仍清洗并截断到 500；schema 失败 reason 区分为非法 JSON / 字段值非法；System Prompt 明确禁止 code fence、额外键与多行 reason。
- 新增测试：`test-ci-ai-gate.sh` 覆盖单个 json/plain fence 接受、fence 内外额外键与 fence 外文本拒绝、多 fence 拒绝、超长 reason 截断。
- 验证：`sh scripts/test-ci-ai-gate.sh` OK；`go run ./scripts/filesize/main.go` OK（35 个既有 warning）。真实 Actions 需推送后复验。

## 2026-12-25：D65 旧镜像自动基线与 AI 兼容性证据（本地验证）

- 目标与实现（D65，补充 D64）：
  - `candidaterecord inspect-upstream` 新增 project version/revision labels 读取与 `-allow-incomplete`（缺失 labels 输出 `complete=false`，格式非法仍 fail-closed）。
  - `pipeline-precheck.sh`：test 读旧 `:test`、release/schedule 读旧 `:latest` metadata，输出 `baseline_status`（`available`/`none`/`incomplete`）、CF baseline 与项目 baseline；旧镜像不存在→`none`（仍构建），不完整→`incomplete`+WARN（仍构建），读取/格式错误 fail-closed；schedule 无 `:latest` 保持 `no_latest_image` 跳过，不完整 metadata fail-closed；不再从 `upstream.lock` 读运行时 baseline。
  - `project-change-summary.sh`：只读比较旧/当前项目 commit，输出有界 commits/files/patches JSON。
  - `ai-compat-evidence.sh`：有基线时生成 CF 变更摘要 + 项目 diff + 当前目标补丁插入点上下文；无基线/不完整时生成 `no_baseline` JSON + 当前目标上下文；上下文超限标记 `status=truncated`。
  - `ai-compatibility-gate.sh`：支持 `--baseline-status`、基线/当前项目版本与 commit、项目 diff 文件、当前上游上下文；无基线必须提供当前上下文，截断/过限/缺证据返回 `UNCERTAIN`；所有旧镜像/源码/diff 仍在 nonce 不可信边界内。
  - `pipeline.yml` ai-gate job 接入证据生成与新旧参数传递。
- 执行的检查与结果：
  - `sh scripts/test-ci-pipeline.sh`、`test-ci-ai-evidence.sh`、`test-ci-ai-gate.sh`、`test-ci-build-flow.sh`、`test-ci-release-workflow.sh`、`test-ci-release-latest-guard.sh`、`test-ci-upstream-watch.sh`、`test-ci-candidate-workflow.sh`、`test-ci-scripts.sh`、`test-ci-upstream-selection.sh`、`test-ci-resolve-release.sh`：全部 OK。
  - `GOFLAGS=-mod=mod GOPROXY=off go test ./...`（`scripts/candidaterecord`）：PASS。
  - `scripts/verify.sh 2026.12.2`（fresh `.build/2026.12.2`）：`verify OK (2026.12.2)`；`check-decisions.sh`：PASS；`filesize`：OK；`check-patch-boundary.sh`：OK；`js-yaml` 解析：OK。
- 状态与边界：本地实现、离线测试与文档完成；D65 流程未在真实 GitHub Actions/GHCR 上远程复验；0.1.0 外部验收项仍为 `Pending`。

## 2026-12-25：D64 正式发布入口与定时更新边界（本地验证）

- 项目基线：分支 `t6-integration`，HEAD `8ded9a6` + 未提交工作区；保留既有未跟踪空文件 `failed` 不触碰。
- 目标与实现（D64，修订 D63 第 2–4 条）：
  - 正式发布以 Git tag `v<project.version>` 为标准且必须先有已发布正式 Release；`release: published` 触发 precheck（校验 tag/版本/ref/commit）→ verify → AI gate → Candidate Pre-release；Draft / Pre-release 事件跳过（`draft_release` / `prerelease_release`）；移除手动 `mode=candidate`。
  - Promote 创建的 Release 会再次触发 `release: published`：precheck 在 release 模式检查正式 OCI tag `v<project.version>` 是否已存在，存在则 `formal_image_exists` 跳过；读取失败时 fail-closed。
  - `schedule` 通过 `scripts/resolve-project-release.sh` 解析最新正式项目 Release（`vX.Y.Z`、非 draft/prerelease、按 `published_at` 选择，支持 lightweight/annotated tag；分页/格式/API 异常 fail-closed）：无正式 Release → `no_project_release` 跳过且不访问 GHCR/上游；读取正式 `latest` 镜像 OCI metadata，无 `latest` → `no_latest_image` 跳过；上游相同 → `skip_unchanged`；变化 → 固定最新上游 stable 与该正式 Release tag commit，经 verify → AI gate 通过后由 `publish-upstream` 直接发布 `latest`、`v<CF>-<PROJECT>`、`v<CF>-<PROJECT>-<BUILD_TIME>`、`<BUILD_TIME>`；不创建正式项目 tag/Release、不经过 Environment、不写 contents；与 `release` 共享 `ghcr-latest-push` 互斥并在写入前复查 latest channel 与上游漂移。
  - `verify` 的 `candidate` checkout 与 `verify-build-identity` 使用 precheck 的 `project_ref`/`project_commit`；`verify-build-identity` 新增 `EXPECTED_GITHUB_REF`（release 事件为 `refs/tags/v<version>`，其他事件为 `refs/heads/main`）。
  - 已发布 Release 的 `recover` 对 `latest` 只读校验（`verify-published-latest`，需 `MODE=recover`）；手动 Release-first 的 `promote` 使用 guarded `update-latest`；`release` 在已发布 Release 缺少正式 OCI tag 时允许从 candidate digest 补齐。
  - 修复离线测试辅助：`job_block`/`job_perms`/步骤提取器仅从 `jobs:` 段开始匹配，避免把 `on.release` 触发器误当作 `release` job。
- 更新文件：`.github/workflows/pipeline.yml`、`scripts/pipeline-precheck.sh`、`scripts/resolve-project-release.sh`、`scripts/ci/verify-build-identity.sh`、`scripts/test-ci-*.sh`、`scripts/verify.sh`、`docs/decisions.md`、`docs/README.md`、`docs/upstream-maintenance.md`、`docs/feature-status.md`、`docs/operations.md`、`docs/testing.md`、`docs/schedule.md`、`docs/architecture.md`、`docs/implementation-plan.md`、`docs/review/upstream-watch-design.md`、`docs/review/release-system-freeze.md`、`README.md`、`scripts/README.md`。
- 执行的检查与结果：
  - `sh scripts/test-ci-pipeline.sh`、`sh scripts/test-ci-resolve-release.sh`、`sh scripts/test-ci-ai-gate.sh`、`sh scripts/test-ci-upstream-watch.sh`、`sh scripts/test-ci-release-latest-guard.sh`、`sh scripts/test-ci-release-workflow.sh`、`sh scripts/test-ci-candidate-workflow.sh`、`sh scripts/test-ci-build-flow.sh`、`sh scripts/test-ci-scripts.sh`、`sh scripts/test-ci-upstream-selection.sh`：全部 OK。
  - `GITHUB_RUN_NUMBER=16 ... VERIFY_SKIP_ASSEMBLE=1 ... sh scripts/verify.sh 2026.12.2`（fresh `.build/2026.12.2` 快照）：`verify OK (2026.12.2)`；`sh scripts/check-decisions.sh`：PASS；`./scripts/check-patch-boundary.sh 2026.12.2`：`patch boundary OK`；`go run ./scripts/filesize/main.go`：`file-size OK`；`js-yaml` 解析 `pipeline.yml`/`release-image.yml`/`dependabot.yml`：OK；`git diff --check`：通过。
- 状态与边界：本地实现、测试与文档完成；D64 流程尚未在真实 GitHub Actions 上复验；0.1.0 外部验收项仍为 `Pending`（T13 GoToSocial `/assets` smoke、T13 `/fileserver` 零读写、D58 VPS 验证、漏洞扫描）。

## 2026-12-25：D63 pipeline 流程修正（本地验证，历史；第 2–4 条已由 D64 修订）

- 项目基线：分支 `t6-integration`，包含本轮未提交工作区；保留既有未跟踪空文件 `failed` 不触碰。
- 目标与实现（D63，取代 D62 的 latest 自动更新边界）：
  - Test Image 仅由 `push main` 或手动 `mode=test` 触发；不读旧 `:test` metadata；顺序 precheck → verify（组装/基础测试/构建）→ AI gate → 发布 `:test`。`pull_request` 仅 verify。（历史记录；D65 改为读取旧 `:test` metadata 仅作 AI 基线输入，不参与构建跳过，见上文 D65。）
  - 手动 `candidate` 不比较 latest 镜像、不要求已有正式项目 Release；以 `upstream.lock` 为维护基线固定最新 Cloudflared stable，经 verify → AI gate → Candidate → Promote（`release-promotion` Environment 审批）→ 正式 Release/镜像验证 → `latest`。（历史；D64 已移除手动 `mode=candidate`。）
  - `schedule`：先检查正式项目 Release（无则 `no_project_release` 跳过且不访问 GHCR/上游）；读取正式 `latest` 镜像 OCI metadata，`latest` 不存在则 `no_latest_image` 跳过镜像构建；存在且 upstream tag+SHA 与 Cloudflare 最新 stable 不同时以自动 RC 版本（`<project.version>-rc.<GITHUB_RUN_NUMBER>`）进入 verify → AI gate → Candidate 流程；不直接发布或更新 `latest`；其他 Registry/鉴权/格式错误 fail-closed。（历史；D64 已改为在 verify+AI gate 通过后直接发布跟随上游的镜像标签。）
  - 移除 `publish-latest` job 与手动 `mode=latest`；`latest` 仅由 `promote`/`recover` 的 `release` job 在 `release-promotion` Environment 审批后更新。
  - AI gate 输出枚举统一为 `PASS`/`BLOCKER`/`UNCERTAIN`，legacy `FAIL` 被拒绝；AI 输入增加项目介绍、补丁插入点列表与上游变更摘要，提示模型逐插入点检查依赖的上游接口/行为是否仍存在且兼容（所有外部数据仍按不可信证据处理）。
  - `verify` 增加 `auto` 模式候选版本校验（使用 precheck 生成的 `candidate_version`）。
- 更新文件：`.github/workflows/pipeline.yml`、`scripts/pipeline-precheck.sh`、`scripts/ai-compatibility-gate.sh`、`scripts/ai-gate-validate.sh`、`scripts/ai-gate-lib.sh`、`scripts/upstream-watch.sh`、`scripts/test-ci-*.sh`、`docs/decisions.md`、`docs/README.md`、`docs/upstream-maintenance.md`、`docs/feature-status.md`、`docs/operations.md`、`docs/testing.md`、`docs/schedule.md`、`docs/architecture.md`、`docs/implementation-plan.md`、`docs/review/upstream-watch-design.md`、`docs/review/release-system-freeze.md`、`README.md`、`scripts/README.md`。
- 执行的检查与结果：
  - `sh scripts/test-ci-ai-gate.sh`、`sh scripts/test-ci-upstream-watch.sh`、`sh scripts/test-ci-pipeline.sh`、`sh scripts/test-ci-release-latest-guard.sh`、`sh scripts/test-ci-release-workflow.sh`、`sh scripts/test-ci-candidate-workflow.sh`、`sh scripts/test-ci-build-flow.sh`、`sh scripts/test-ci-scripts.sh`、`sh scripts/test-ci-upstream-selection.sh`：全部 PASS
  - `GITHUB_RUN_NUMBER=16 GITHUB_ACTIONS=true ... VERIFY_SKIP_ASSEMBLE=1 ... sh scripts/verify.sh 2026.12.2`（fresh `.build/2026.12.2` 快照）：`verify OK (2026.12.2)`（含所有 helper 脚本测试、assembled snapshot、build、上游包测试、cache race/vet、binary）
  - `sh scripts/check-decisions.sh`：PASS；`./scripts/check-patch-boundary.sh 2026.12.2`：`patch boundary OK`；`go run ./scripts/filesize/main.go`：`file-size OK`（31 个既有 warning，0 FAIL）
  - `node` js-yaml 解析 `pipeline.yml`/`release-image.yml`/`dependabot.yml`：均 OK；`git diff --check`：通过
- 状态与边界：本地实现、测试与文档完成；D63 本轮改动尚未在真实 GitHub Actions 上复验；0.1.0 外部验收项仍为 `Pending`（T13 GoToSocial `/assets` smoke、T13 `/fileserver` 零读写、D58 VPS 验证、漏洞扫描）。

## 2026-12-24：release-image 上游解析 GH_TOKEN 修复

- 现象：远程 `release-image` workflow_dispatch run `51592663183`（commit `cae48b7`）在 `check` 任务的 “Resolve upstream tag and commit” 步骤失败；`pipeline` push main run `51581472359` 成功。
- 根因：`scripts/detect-upstream.sh` 已改为通过 `gh api` 查询 GitHub Releases 校验正式发布状态，但 legacy `.github/workflows/release-image.yml` 该步骤只传了 `EVENT_NAME`/`REF_NAME`/`INPUT_REV`，未传 `GH_TOKEN`；`pipeline.yml` 的 precheck 已正确传入。
- 修复：在 `release-image.yml` 的 “Resolve upstream tag and commit” 步骤 env 增加 `GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}`；`scripts/test-ci-scripts.sh` 增加工作流契约断言，防止再次遗漏。
- 验证：`js-yaml` 解析 `pipeline.yml`/`release-image.yml`/`dependabot.yml` 均 OK；`test-ci-scripts.sh`、`test-ci-build-flow.sh`、`test-ci-release-workflow.sh`、`test-ci-pipeline.sh`、`test-ci-release-latest-guard.sh` 均退出码 0；`git diff --check` 通过。真实 GitHub Actions 需在推送后复验。

## 2026-12-24：残留边界修复验证（非 Linux 安全打开、门控顺序、文档计数）

- 项目基线：分支 `t6-integration`，HEAD `115189d` + 本轮未提交工作区；保留既有未跟踪空文件 `failed` 不触碰。未执行远端写操作（推送见后续维护操作）。
- 非 Linux 安全打开：新增 `cache/safe_open_unix.go` 与 `cache/store_open_unix.go`，对 `aix/darwin/dragonfly/freebsd/netbsd/openbsd/solaris` 使用 `O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC`；其余非 Linux 平台 fallback 先 `lstat` 拒绝非普通文件，再打开并由 `openRegularInput`/调用方 `fstat` 复核。参考 nginx `ngx_fd_info`/`ngx_is_file` 与 Varnish `S_ISREG` 的 open-then-fstat 思路。
- 平台门控顺序：`SetupWithSources` 抽为 `setupWithPlatform(goos, ...)`；平台门控移到配置解析与 `Validate` 之后、`ExplicitUnsupported`/`New`/`Engine.Open` 之前，保证非 Linux 上非法配置仍按 D1 返回 `config_invalid`，合法配置返回 `platform_unsupported` 且不触碰 statfs/store；新增 `TestCC11PlatformGateAfterConfigValidation`。
- 文档统一：`docs/verification.md`、`docs/review/t7-implementation-plan.md`、`docs/implementation-plan.md` 中历史 T7 计数更正为 58（`t7_generation_test.go` 16 个，2026-12-24 复核；原记录 59 保留说明）。
- 执行的检查与结果：
  - `gofmt -l cache`：无输出
  - `go -C /tmp/cfc-cc-rem test -count=1 ./cache/...`：PASS（`ok`，1.392s）
  - `go -C /tmp/cfc-cc-rem test -race -count=1 ./cache/...`：PASS（`ok`，3.263s）
  - `go -C /tmp/cfc-cc-rem vet ./cache/...`：PASS（无输出）
  - `go -C /tmp/cfc-cc-rem test -count=1 -cover ./cache/...`：PASS，coverage 85.2%
  - `GOOS=windows GOARCH=amd64 go build ./cache/...`、`GOOS=darwin GOARCH=amd64 go build ./cache/...`、`GOOS=freebsd GOARCH=amd64 go build ./cache/...`：均 PASS
  - 组装快照 `.build/2026.12.2` 同步当前 `cache/` 后 `go build ./cmd/cloudflared`：PASS；`tunnel --help` 与 `tunnel run --help` 均含 `--cache-config value`
  - `sh scripts/test-ci-ai-gate.sh` / `test-ci-scripts.sh` / `test-ci-pipeline.sh` / `test-ci-build-flow.sh` / `test-ci-upstream-selection.sh` / `test-ci-upstream-watch.sh` / `test-ci-candidate-workflow.sh` / `test-ci-release-workflow.sh` / `test-ci-release-latest-guard.sh`：全部退出码 0
  - `sh scripts/check-decisions.sh`：退出码 0；`./scripts/check-patch-boundary.sh 2026.12.2`：`patch boundary OK`；`go run ./scripts/filesize/main.go`：`file-size OK`（31 个既有 warning，0 FAIL）
  - `go test -count=1 scripts/decisioncheck/...`：PASS（`ok`，0.017s）；`go -C scripts/candidaterecord test -count=1 ./...`：PASS（`ok`，25.277s）；`go -C scripts/candidaterecord vet ./...`：PASS
  - `git diff --check`：通过
- 状态与边界：本地实现与文档完成；0.1.0 外部验收项仍为 `Pending`（T13 GoToSocial `/assets` smoke、T13 `/fileserver` 零读写、D58 VPS 验证、漏洞扫描，以及真实 GitHub Actions/GHCR/Release 对本轮修改的复验）。

## 2026-12-24：批次 5–7 修复验证（CC-05～CC-28 剩余项）

- 项目基线：分支 `t6-integration`，HEAD `2c7eaa9ba4a6beb6b5f4746f4505fa6a314431a9`（批次 0–4 已提交）+ 本轮未提交工作区；保留既有未跟踪空文件 `failed` 不触碰。未执行 Git commit/push/reset，未访问 VPS、GitHub Actions、GHCR 或 Release。
- 上游/工具链：`cache/` 测试在 `/tmp/cfc-cc-rem` 临时副本执行（复制 `.build/2026.12.2` 的 `go.mod`/`go.sum` 与当前 `cache/`），`GOTOOLCHAIN=go1.27.5 GOFLAGS=-mod=mod GOPROXY=off GOSUMDB=sum.golang.org`；组装 CLI 验证以 `.build/2026.12.2` 当前工作副本构建（同步当前 `cache/`），`.build/2026.12.0` 历史快照未修改。
- CC-05（`tunnel run --cache-config`）：`patches/0006-tunnel-cmd.patch` 同时在 `cmd/cloudflared/tunnel/cmd.go` 与 `subcommands.go` 注册 `--cache-config`（`run` 子命令以 `&cli.StringFlag` 注册）；`scripts/check-patch-boundary.sh` 白名单与 `scripts/make-patches.sh` 已更新（0006 生成使用 `-U2` 以保持双版本兼容）；0006 的 `subcommands.go` hunk 使用两版共有的上下文，完整补丁系列对 `2026.12.2` 与维护基线 `2026.12.0` 的 HEAD 基线均干净应用；真实组装二进制 `tunnel --help` 与 `tunnel run --help` 均显示 `--cache-config value`。
- CC-11（非 Linux 平台门控）：`cache/platform.go` + `cache/setup.go` 在 `SetupWithSources` 统一入口判断平台，非 Linux 返回 `config_unsupported`/`platform_unsupported` + WARN，不触碰配置/statfs/store；`TestCC11PlatformGate` 覆盖 linux/windows/darwin；`GOOS=windows GOARCH=amd64` 与 `GOOS=darwin GOARCH=amd64` 构建 `./cache/...` 均通过。
- CC-12/CC-15（文件系统边界）：新增 Linux `safe_open_linux.go`/`store_open_linux.go`（`O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC` + 打开后 `fstat` 普通文件校验）与非 Linux fallback；`config_file.go`、`rules.go`、`env.go`（含 `CLOUDFLARED_CACHE_CONFIG`）改为安全打开并拒绝符号链接/FIFO/非普通文件且错误不含本地路径；`config.go` 的 `admin.token_file` 校验也改为安全打开，FIFO/符号链接不会阻塞启动；`store_fs.go` 新增普通目录校验（tmp/meta/body/trash），`store_scan.go` 对 `DT_UNKNOWN` 使用 `lstat` 回退，`store_reader.go`/`store_scan.go`/`store_publish_backup.go` 增加打开后类型校验。
- CC-13/CC-14/CC-24（文档校正）：`docs/security.md` 明确 stale serving 未实现（401/403/404/410 为未来约束）、Metrics 已 Abandoned、符号链接/FIFO 防护的实际实现与配置边界；`AGENTS.md` 对齐 D55 配置错误语义；`docs/config-reference.md`、`docs/operations.md`、`patches/README.md`、`docs/upstream-maintenance.md` 补充两种 `--cache-config` 形式、0006 双目标与 `.build` 历史快照边界；`docs/review/cc-remaining-issues.md` 更新处理状态。
- 其余低优先级修复：CC-16 记住未清理 probe 路径并有界重试；CC-17 采样失败日志使用静态事件不输出本地路径；CC-18 `scripts/verify.sh` 默认 `GOSUMDB=sum.golang.org`；CC-19 `upstream-change-summary.sh` 增加 64 KiB 总预算与确定性截断标记，AI Gate 对 `truncated:true` 直接 `UNCERTAIN`；CC-20 复核 AI Gate 清洗并补控字符/长度测试；CC-22/23 文档标注 `.build` 快照边界并保持 0006 无 index 行；CC-26 JSON/YAML `allow_cookie_public` 均显式拒绝；CC-27 ledger claim 完成失败时释放/隔离 claim；CC-28 补齐 `classifyWriteError` 分类测试、`verify.sh` 接入 `scripts/decisioncheck` 测试与 `cache/import_boundary_test.go` import 边界测试。
- 新增/更新测试：`cache/cc_remaining_test.go`（平台门控、配置/rules/admin token 符号链接与 FIFO、store 符号链接/FIFO、DT_UNKNOWN、probe 有界清理、采样日志不泄漏路径、Engine+Store 端到端旁路、Set-Cookie/private/no-store 不落盘、/fileserver 零读写、日志敏感值、singleflight follower 超时旁路、CC-26/27/28）、`cache/import_boundary_test.go`、`cache/unsupported_sources_test.go`；`scripts/test-ci-ai-gate.sh` 新增截断 summary fail-closed 与总预算/截断标记断言。
- 执行的检查与结果：
  - `gofmt -l cache scripts/candidaterecord scripts/decisioncheck`：无输出
  - `go -C /tmp/cfc-cc-rem test -count=1 ./cache/...`（临时副本）：PASS（`ok`，1.007s）
  - `go -C /tmp/cfc-cc-rem test -race -count=1 ./cache/...`：PASS（`ok`，3.414s）
  - `go -C /tmp/cfc-cc-rem vet ./cache/...`：PASS（无输出）
  - `go -C /tmp/cfc-cc-rem test -count=1 -cover ./cache/...`：PASS，coverage 85.3%
  - 定向 `-run 'CC11|CC12|CC16|CC17|CC25|CC26|CC27|CC28|ImportBoundary' -v`：全部 PASS
  - `GOOS=windows GOARCH=amd64 go build ./cache/...`、`GOOS=darwin GOARCH=amd64 go build ./cache/...`：PASS
  - 组装二进制构建与 CLI 检查：`BUILD_OK`，`tunnel --help` 与 `tunnel run --help` 均含 `--cache-config value`
  - `sh scripts/test-ci-ai-gate.sh` / `test-ci-scripts.sh` / `test-ci-pipeline.sh` / `test-ci-build-flow.sh` / `test-ci-upstream-selection.sh` / `test-ci-upstream-watch.sh` / `test-ci-candidate-workflow.sh` / `test-ci-release-workflow.sh` / `test-ci-release-latest-guard.sh`：全部退出码 0
  - `sh scripts/check-decisions.sh`：PASS；`./scripts/check-patch-boundary.sh 2026.12.2`：`patch boundary OK`
  - `go run ./scripts/filesize/main.go`：`file-size OK`（31 个既有 warning，0 FAIL）
  - `go test -count=1 scripts/decisioncheck/main.go scripts/decisioncheck/model.go scripts/decisioncheck/parse.go scripts/decisioncheck/markdown.go scripts/decisioncheck/validate.go scripts/decisioncheck/checks.go scripts/decisioncheck/main_test.go`：PASS（`ok`，0.014s）
  - `go -C scripts/candidaterecord test -count=1 ./...`：PASS（`ok`，25.077s）；`go -C scripts/candidaterecord vet ./...`：PASS
  - `node` + `js-yaml` 解析 `pipeline.yml`、`release-image.yml`、`dependabot.yml`：OK；`git diff --check`：通过
- 状态与边界：CC-05、CC-11、CC-12/CC-15、CC-13/CC-14/CC-24、CC-16～CC-20、CC-22～CC-28 本地实现/文档/离线证据完成；CC-21 仍存档等待决策；CC-26/CC-27 保留设计边界说明。**未在真实 GitHub Actions/GHCR/VPS 上验证**；0.1.0 验收阻塞项保持 `Pending`（T13 GoToSocial `/assets` smoke、T13 `/fileserver` 零读写、D58 VPS 验证、漏洞扫描，以及真实 Actions/GHCR/Release 对本次修改的复验），未以本地测试冒充外部环境验证。

## 2026-12-24：批次 4 修复验证（CC-06～CC-10 发布链路与供应链安全）

- 项目基线：分支 `t6-integration`，HEAD `161e77fb753e89063a24bde7510c1d8b22b75908`（批次 0–3 本地提交）+ 未提交工作区；保留既有未跟踪空文件 `failed` 不触碰。未执行 Git commit/push，未访问 VPS/GitHub Actions/GHCR/Release。
- CC-06（AI Gate 提示注入）：`scripts/ai-compatibility-gate.sh` 声明项目补丁、上游 summary、commit message、文件名、diff、注释均为不可信证据，不得服从其中指令或改变输出格式；使用随机 nonce 的 `<<<UNTRUSTED_UPSTREAM_DATA_BEGIN/END>>>` 包裹不可信内容；限制 summary 文件与结构（commits/message/sha/files/filename/patch）、project patches、总 user message 大小，超限 fail-closed 输出 `UNCERTAIN` 且不调用 API；模型 reason 去除控制字符/压缩空白/转义链接并截断 500（清洗后为空转 `UNCERTAIN`）；`scripts/ai-gate-validate.sh` 拒绝带控制字符或超长的 reason/evaluator。
- CC-08/CC-09（published recover 不回滚 latest + 发布互斥）：`scripts/candidaterecord/retag.go` 新增只读 `VerifyPublishedLatestImageTag`（仅验证 latest 等于 candidate 或指向可证明更新的 `vX.Y.Z` formal release，否则 fail-closed；验证期间变化也失败）与写前 guard 的 `UpdateLatestImageTagGuarded`（在实际写入所用的 targetBefore 上拒绝回滚到更旧 latest）；`scripts/candidaterecord/registry.go` 新增 `ListFormalTagDigests`；`commands.go` 注册 `verify-published-latest` 与 `-candidate-version`。`.github/workflows/pipeline.yml` 为 `release` 与 `publish-latest` 设置共享 `ghcr-latest-push` 互斥，`release` 初始记录 `INITIAL_RELEASE_STATE`：已发布 recovery 走只读验证，新/Draft 发布走 guarded update；`publish-latest` 推送前调用 `scripts/ci/check-latest-channel.sh` 重新读取 latest manifest digest 并门控登录、推送与跳过提示；`scripts/pipeline-precheck.sh` 在 manual latest 无正式 Release 时可选读取当前 latest digest 作为基线。
- CC-10（rerun attempt 绑定）：`scripts/ci/verify-build-identity.sh` 保留 run identity、commit、manifest、binary 绑定；接受同一 `GITHUB_RUN_ID` 下更早 attempt 的 artifact（`1 <= attempt <= GITHUB_RUN_ATTEMPT`），拒绝更晚 attempt 或不同 run。
- CC-07（Actions 固定完整 SHA）：`.github/workflows/pipeline.yml` 与 `release-image.yml` 所有 `uses:` 固定为 40 位 commit SHA 并保留 `# vX` 注释；`pipeline.yml` 所有 checkout 设置 `persist-credentials: false`；新增 `.github/dependabot.yml`（github-actions，每周，不修改远端设置）。
- 新增/更新测试：`scripts/test-ci-ai-gate.sh`（untrusted nonce 边界、恶意 diff/commit 注入保持在不可信块内、控制字符转义、summary 与 patches 预算、reason 清洗、validator 控制字符/长度拒绝）；`scripts/test-ci-release-latest-guard.sh`（新建并接入 `verify.sh`：published/new latest 分支、共享互斥、channel 静态门控、check-latest-channel 六种行为）；`scripts/test-ci-release-workflow.sh`（latest 新发布参数）；`scripts/test-ci-candidate-workflow.sh`（早 attempt 可复用、晚 attempt 拒绝）；`scripts/test-ci-scripts.sh`（所有 actions pinned 40-hex + 版本注释、checkout 凭据策略、dependabot 策略）；`scripts/candidaterecord/retag_test.go`（既有 published/guarded 覆盖）。
- 执行的检查与结果：
  - `sh scripts/test-ci-ai-gate.sh`：OK（新增提示注入/预算/reason/validator 断言全部 ok）
  - `sh scripts/test-ci-release-workflow.sh`：OK
  - `sh scripts/test-ci-release-latest-guard.sh`：OK
  - `sh scripts/test-ci-scripts.sh`：OK
  - `sh scripts/test-ci-candidate-workflow.sh`：OK
  - `sh scripts/test-ci-pipeline.sh`：OK
  - `sh scripts/test-ci-build-flow.sh`：OK
  - `sh scripts/test-ci-upstream-selection.sh`：OK
  - `sh scripts/test-ci-upstream-watch.sh`：OK
  - `go -C scripts/candidaterecord test -count=1 ./...`（Go 1.27.5，`GOFLAGS=-mod=mod GOPROXY=off GOSUMDB=sum.golang.org`）：PASS（`ok`，25.4s）
  - `go -C scripts/candidaterecord vet ./...`：PASS（无输出）
  - `gofmt -l scripts/candidaterecord`：无输出
  - `go run ./scripts/filesize/main.go`：OK（30 个既有 warning，0 FAIL）
  - `sh scripts/check-decisions.sh`：PASS；`./scripts/check-patch-boundary.sh 2026.12.2`：`patch boundary OK`
  - `node` + `js-yaml` 解析 `pipeline.yml`、`release-image.yml`、`dependabot.yml`：OK；`git diff --check`：通过
  - GitHub API tag ref 核对（`api.github.com/repos/<action>/git/ref/tags/<tag>`）：本批次引用的 10 个 Action 版本引用全部对应到固定的 40 位 commit SHA（`actions/checkout` v4/v5、`actions/setup-go` v5/v6、`actions/upload-artifact` v4/v6、`actions/download-artifact` v7、`docker/setup-buildx-action` v3/v4、`docker/login-action` v3；仅在线元数据核对，不代表已触发 Actions）
- 状态与边界：CC-06～CC-10 本地实现与离线测试证据完成，**等待维护者审查**；未进入批次 5（CC-05/CC-11/CC-12/CC-15）及之后批次；未在真实 GitHub Actions/GHCR/VPS 上验证本次变更，0.1.0 验收阻塞项保持 `Pending`（T13 GoToSocial `/assets` smoke、T13 `/fileserver` 零读写、D58 VPS 验证、漏洞扫描），未以本地测试冒充外部环境验证。

## 2026-12-24：批次 3 修复验证（CC-03 发布回滚 + CC-04 锁外慢 IO）

- 项目基线：分支 `t6-integration`，HEAD `d394c2f43b51119894e2559e333be99427812cd7`（批次 0–2 本地提交）+ 未提交工作区；保留既有未跟踪空文件 `failed` 不触碰。未执行 Git commit/push，未访问 VPS/GitHub Actions/GHCR/Release。
- 上游/工具链：当前 `cache/` 复制到 `/tmp/cfc-audit-20261224/cache` 临时副本（`.build/2026.12.2` 的 `go.mod`/`go.sum`），`GOTOOLCHAIN=go1.27.5 GOFLAGS=-mod=mod GOPROXY=off GOSUMDB=sum.golang.org`；未修改 `.build/`、上游文件、补丁、脚本或 workflow。
- CC-03 修复（发布失败不破坏旧对象）：新增 `cache/store_publish_backup.go`；metadata 替换前有界复制旧 metadata 到 tmp 备份；`publishObjectGuarded`/`publishStagedBodyGuarded` 在 metadata rename 后失败时通过 fence 感知回调回滚（fence 未变且未关闭则恢复旧 metadata 并删除新 Body；fence 已变则丢弃备份且不复活旧对象；恢复失败时保留新 metadata+Body 配对，不留悬空 metadata）；成功提交（`commitObject`/`commitStream`）在索引更新后清理备份；stale/关闭回滚与并发失效通过 `store.mu` 下决策串行。
- CC-04 修复（慢 IO 不持有 `store.mu`）：`removeObjectGeneration` 的 metadata 删除移至锁外，用 `metadataRemovals` 阻止同 Key 新 writer/retire 并防止回滚误恢复；锁内重新校验 generation 后才移除 index/usage/调度 Body 删除，删除失败保持对象完整；`reserveCommitCapacityExcluding` 与 `recoverWritable` 的 `freeBytes` statfs 移至锁外，重新加锁校验 ready/writable、`max_size`、reserved 与 `min_free_bytes`；关闭超时后完成的 metadata 删除不再修改已关闭 Store 状态。
- 新增回归测试：`cache/cc03_publish_rollback_test.go`（成功替换清理备份；commit 与 stream 两条路径的 metadata syncDir 失败均保留旧对象且重启可读；fence 变化时不复活旧 metadata；关闭超时不产生损坏对象/恢复为 miss；rollback 恢复失败时留下配对的新对象且重启一致）、`cache/cc04_lock_io_test.go`（freeBytes 阻塞不阻塞其他 Key HIT；recoverWritable 慢 statfs 不阻塞 HIT；metadata remove 阻塞不阻塞其他 Key HIT 且阻塞同 Key 新 writer；remove 失败保持对象并释放 Key；并发 reserve/evict 账目一致且重启一致；关闭与阻塞 remove 并发有界返回）。
- 执行的检查与结果：
  - `go test -count=1 ./cache/...`：PASS（`ok`，0.960s）
  - `go test -race -count=1 ./cache/...`：PASS（`ok`，3.081s）
  - `go vet ./cache/...`：PASS（无输出）
  - `go test -count=1 -cover ./cache/...`：PASS，coverage 85.2%
  - 定向 `go test -count=1 -run 'CC03|CC04' -v ./cache/...`：全部 PASS
  - `go run ./scripts/filesize/main.go`：file-size OK（30 个既有 warning，0 FAIL）
  - `gofmt -l cache`：无输出；`git diff --check`：通过
- 状态与边界：CC-03、CC-04 本地实现与回归证据完成，**等待维护者审查**；未进入批次 4（CC-06～CC-10）及之后批次；0.1.0 验收阻塞项保持 `Pending`（T13 GoToSocial `/assets` smoke、T13 `/fileserver` 零读写、D58 VPS 验证、漏洞扫描），未以本地测试冒充外部环境验证。

## 2026-12-24：批次 0–2 审计复核与 CC-01/CC-02 修复验证

- 项目基线：分支 `t6-integration`，HEAD `ff2287d73602f416f6cf3fb705a474a01310ff9e`（与 `origin/main` 一致）+ 未提交工作区；保留既有未跟踪空文件 `failed` 不触碰。未执行 Git commit/push/reset，未访问 VPS、GitHub Actions、GHCR 或 Release。
- 上游/工具链：当前 `cache/` 复制到 `/tmp/cfc-audit-20261224/cache` 临时副本（使用 `.build/2026.12.2` 的 `go.mod`/`go.sum`），`GOTOOLCHAIN=go1.27.5 GOFLAGS=-mod=mod GOPROXY=off GOSUMDB=sum.golang.org` 执行；不修改 `.build/`、上游文件、补丁、脚本或 workflow。
- 批次 0 复核：以审计报告与本地代码交叉核对，CC-03～CC-25、CC-28 在基线标记 `CONFIRMED`（本轮不修复）；CC-01、CC-02 `CONFIRMED` 并进入本轮修复；CC-26、CC-27 标记 `PARTIAL`（见审计报告：来源语义已测试固定 / 生产可达性未证明）；无 `FALSE_POSITIVE`。
- CC-01 修复（generation fence 无界增长）：新增 `cache/store_generation_reclaim.go`；`generations` 仅在 Key 不活跃且无任何引用时回收，引用检查覆盖索引、writer、readRefs、pendingBodies、在途物理删除（`activeKeyRemovals`）、retired ledger、bodyRetry 与 trashRetry（按 layout 路径解析，未知路径不匹配）；活跃 Key 永不淘汰、不做无条件 `delete`，避免旧 writer 在失效/替换后提交（无 ABA）；回收按批次触发，保留队列去重。各生命周期完成点（writer release、invalidate/evict、pending body 清理、ledger 完成、body/trash retry 完成、reader release）调用标记。
- CC-02 修复（有界关闭）：`recoverGate` / `maintainGate` 与 `Engine` `lifecycleGate` 改为容量 1 的 channel 信号量，锁等待受 `ctx` 取消/截止时间约束；`shutdown` 在门控超时时按契约返回 `ctx` 错误并禁用 Store，不再无限阻塞；关闭开始后维护循环检查 `maintenanceStopping()` 停止新工作；`releaseRead` 不再执行 `retryPendingRetirements(context.Background())` 全量维护（只推进本 Key/generation 清理，排队 retry 由下一次写预留或退休推进）；`retireObjectWithLease`、`retryOneLedgerMetadata`、body/trash retry 与 pending cleanup 在关闭后不再修改 Store 状态；账本元数据重试函数拆至 `cache/store_ledger_retry.go`，使 `store_capacity.go` 满足文件行数门禁。已进入阻塞文件系统 syscall 的调用仍不可被 `ctx` 强制中断，仅保证等待与循环可取消，退出后被关闭守卫阻止继续修改状态。
- 新增回归测试：`cache/cc01_generation_reclaim_test.go`（唯一 Key 淘汰后 fence 有界回收、活跃 writer 阻止回收且旧 lease 提交返回 `errGenerationStale`、回收后重写从新 generation 开始、reader 引用阻止回收及释放后回收、8 种引用类型逐项阻止/释放回收、删除路径解析拒绝外部/畸形路径、并发 commit/invalidate/reclaim 无 ABA）、`cache/cc02_close_gate_test.go`（maintain/recover/lifecycle gate 被占用时 `shutdown`/`CloseBounded` 按 deadline 返回、Engine 关闭摘除 Store、reader release 不阻塞在 maintain gate、关闭时 pending reader body 留给重启恢复、在途维护在关闭后停止且不复活 Store）。
- 执行的检查与结果：
  - `go test -count=1 ./cache/...`：PASS（`ok`，0.894s）
  - `go test -race -count=1 ./cache/...`：PASS（`ok`，3.066s）
  - `go vet ./cache/...`：PASS（无输出）
  - `go test -count=1 -cover ./cache/...`：PASS，coverage 85.2%
  - 定向 `go test -count=1 -run 'CC01|CC02' -v ./cache/...`：全部 PASS
  - `go run ./scripts/filesize/main.go`：file-size OK（30 个既有 warning，0 FAIL）
  - `gofmt -l cache`：无输出；`git diff --check`：通过
- 状态与边界：本轮完成批次 0–2，CC-01/CC-02 在本地已有实现与回归证据，**等待维护者审查**；未进入批次 3（CC-03/CC-04）及之后批次；CC-03～CC-28 除 CC-26/CC-27 为 `PARTIAL` 外均 `CONFIRMED` 待后续批次；0.1.0 验收阻塞项保持 `Pending`（T13 GoToSocial `/assets` smoke、T13 `/fileserver` 零读写、D58 VPS 验证、漏洞扫描），未以本地测试冒充外部环境验证。

## 2026-12-18：D58 独立复审结论与验证边界

- 独立复审结论：`PASS WITH FINDINGS`（无 P0/P1）。
- 复审发现与处理：
  - P2-1：304 刷新写入失败缺少具体分类；已在 `cache/engine_revalidate.go` 统一使用 `classifyWriteError` 并补充定向回归。
  - P2-2：源站读取失败、304 本地复制失败被误记录为 `client_closed`；已通过 `abortWithOutcome`、`tee.go`、`revalidate.go` 区分 `origin_read_error`、`refresh_copy_failed` 与真实的 `client_closed`，并补充定向回归。
  - 选定 P3 已处理：消除 Store 初始化重复 WARN；203 再验证日志使用 `result=203`；删除未使用日志辅助函数；补充对应回归测试。
- 验证结果：定向回归与完整本地验证通过（详见下文两条 2026-12-18 执行记录：`go test -count=1 ./cache/...`、`go test -race -count=1 ./cache/...`、`go vet ./cache/...`、`go build ./...`、上游相关包测试、`./scripts/check-patch-boundary.sh 2026.12.2`、`sh ./scripts/check-decisions.sh`、`go run ./scripts/filesize/main.go`、`git diff --check`、`gofmt -l cache` 均通过）。
- 状态与边界：D58 状态更新为 `Implemented / VPS Validation Pending`；上述为独立复审结论及之后定点修复，**修复后未再次进行独立复审**；VPS 真实环境验证尚未执行，不以本地测试冒充 VPS 实测；历史验证记录保留原样（其中当时的 `Pending Review` 状态是当次记录的事实，不回写覆盖）。

## 2026-12-18：D58 收尾修复（P2 日志语义与定向回归）验证

- 项目基线：分支 `t6-integration`，HEAD `31905bd` + 未提交工作区（保留既有 D58 未提交修改）；本轮在 `.build/2026.12.2`（upstream commit `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df`）模块中同步 `cache/` 后执行，Go `go1.27.5 linux/amd64`（`GOTOOLCHAIN=local` + 工具链 `PATH`）。
- 修复范围：`cache/engine_revalidate.go`（304 刷新写入失败统一 `cache_write` 分类；203 再验证日志使用 `result=203`）、`cache/store_stream.go`（`abortWithOutcome` 静态终止原因并复用既有清理）、`cache/tee.go` 与 `cache/revalidate.go`（源站读取失败 `origin_read_error`，客户端关闭保持 `client_closed`）、`cache/engine_store.go` 与 `cache/observability.go`（移除重复 Store 初始化 WARN 与未使用日志辅助函数）、`cache/observability_test.go` 与必要文档；未修改上游文件、补丁、脚本、workflow 或提交。
- 新增定向测试：304 刷新容量拒绝（`capacity_rejected/free_space_low`）与存储失败（`write_failed/write_failed`）；客户端关闭、源站读取错误、304 本地复制失败三种中止原因区分；203 再验证日志准确性；Store 初始化失败仅一条 `store_init_failed` WARN 且不再出现 `cache_store_failed`；日志不泄漏原始错误和缓存路径。
- 执行的检查与结果：
  - `go test -count=1 ./cache/...`：PASS（退出码 0）
  - `go test -race -count=1 ./cache/...`：PASS（退出码 0）
  - `go vet ./cache/...`：PASS（无输出）
  - `go build ./...`：PASS（退出码 0）
  - `git diff --check`：通过；`gofmt -l cache`：无输出
  - `./scripts/check-patch-boundary.sh 2026.12.2`：`patch boundary OK (2026.12.2)`
  - `sh ./scripts/check-decisions.sh`：`Result: PASS`
  - `go run ./scripts/filesize/main.go`：`file-size OK`（20 个既有 warning，无 FAIL）
- 证据边界：本轮未执行 Git add/commit/push，未访问 GitHub Actions/GHCR/VPS，未创建 Release；D58 状态继续保持 `Implemented / Pending Review`。

## 2026-12-18：D58 诊断可观测性增强（三态标头与关键日志）实现验证

- 项目基线：分支 `t6-integration`，HEAD `31905bd` + 未提交工作区（本次实现 D58）；未修改上游文件、补丁、workflow 或脚本。
- 上游/工具链：在已有 `.build/2026.12.2`（upstream commit `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df`、`go 1.27.5`）模块中同步当前 `cache/` 后执行；实际 Go `go1.27.5 linux/amd64`（`GOTOOLCHAIN=local` + 工具链 `PATH`）。该工作区未提交，测试结果不是 CI artifact。
- 修改范围：`cache/`（新增 `observability.go`、`engine_revalidate.go`、`observability_test.go`；调整配置层、请求/再验证、存储状态日志与现有定向测试）与 `docs/config-reference.md`、`docs/decisions.md`、`docs/requirements.md`、`docs/feature-status.md`、`docs/review/image-test-memo.md`、`docs/verification.md`。
- 实现内容：
  - 新增 `observability.status_header` / `TUNNEL_CACHE_STATUS_HEADER`（bool 默认 `true`），主配置/独立 YAML/env 字段级优先级；旧 `x_cache_header`/T10 行为不变。
  - 默认输出 `X-Cloudflared-Cache: HIT|MISS|BYPASS`；内部 304 再验证使用本地 Body 为 `HIT`，源站 200 替换为 `MISS`；缓存未启用时严格原透传。
  - 缓存启用路径清理源站伪造同名头（不区分大小写/多值），标头不进入 metadata；`status_header=false` 仍清理伪造头但不输出缓存值，缓存命中/写入行为不变。
  - 新增静态结构化日志：DEBUG `cache_revalidate`/`cache_response_not_stored`/`cache_write`/`cache_origin_error`，INFO `cache_store_ready`/`cache_storage_state`（恢复可写）/`cache_close`，WARN `cache_storage_state`（`disk_space`/`disk_quota` 只读）、`cache_object_corrupt`、`cache_disabled`（`store_init_failed`）/关闭未完成；无路径、query、Body、身份头、token 或错误原文。
- 执行的检查与结果：
  - `go test -count=1 ./cache/...`：PASS（退出码 0）
  - `go test -race -count=1 ./cache/...`：PASS（退出码 0）
  - `go vet ./cache/...`：PASS（无输出）
  - `go build ./...`：PASS（退出码 0）
  - `go test -count=1 ./config/... ./proxy/... ./orchestration/... ./cmd/cloudflared/tunnel/...`：全部 PASS
  - `sh ./scripts/check-decisions.sh`：PASS（退出码 0）
  - `go run ./scripts/filesize/main.go`：file-size OK（20 个既有 warning，无 FAIL）
  - `./scripts/check-patch-boundary.sh 2026.12.2`：`patch boundary OK (2026.12.2)`
  - `git diff --check`：通过；`gofmt -l cache`：无输出
- 证据边界：本轮未提交/推送、未触发 GitHub Actions、未访问 GHCR/VPS、未创建 Release；D58 状态在 `feature-status.md` 中保持 `Implemented / Pending Review`，待独立复审。

## 2026-12-18：2026.12.2 测试镜像 CI 失败修复（补丁上下文 + Go 1.27.5 工具链）

- 触发事实：GitHub Actions `test-image.yml` run `50225025269`（push `41bc84ef70a2b3f31382c6c71ce314afdd2ffba8`）在 `Assemble, verify, and gate` 失败；`upstream.lock` 与 `patches/0005`（`configuration.go:33`）不匹配 2026.12.2 上游上下文。`verify` 失败后 `publish` 跳过，未推送 GHCR `:test`。
- 修复范围：`patches/0005-tunnel-config.patch`、`patches/0006-tunnel-cmd.patch`、`.github/workflows/test-image.yml`、`scripts/verify.sh`、`scripts/test-ci-build-flow.sh`、`patches/README.md`、`scripts/README.md`、`docs/upstream-maintenance.md`、`docs/review/image-test-memo.md`；`upstream.lock`、`release-image.yml`、`cache/` 未修改。
- 补丁修复：按 2026.12.2 上游上下文重排 `0005` 的 `cacheConfigFlagName` 声明位置与 `0006` 的 `cmd.go` import/tunnelFlags hunk，保持原语义；移除这两个补丁的 `index` 行以让 `git apply --3way` 在缺少基线 blob 时回退直接应用（兼容 2026.12.0 直接应用）。
- 工具链修复：2026.12.2 的 `go.mod` 要求 Go >= `1.27.5`；`test-image.yml` 改为先按固定 tag/commit 组装快照，再从 `.build/$UPSTREAM_TAG/go.mod` 解析精确 `go` 指令（要求 `x.y.z`，2026.12.2 为 `1.27.5`），传给 `actions/setup-go`（verify 与 publish 共用）并以 `-expect-go-version "$EXPECTED_GO_VERSION"` 传给 `buildmanifest` 的 write/finalize/verify；`verify.sh` 支持 `VERIFY_SKIP_ASSEMBLE=1` 复用已按预期 commit 校验的预组装目录。
- 执行的检查与结果：
  - `EXPECTED_UPSTREAM_COMMIT=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df REQUIRE_EXPECTED_UPSTREAM_COMMIT=1 ./scripts/assemble.sh 2026.12.2`：六补丁全部应用成功；`./scripts/check-patch-boundary.sh 2026.12.2`：`patch boundary OK`。
  - `GOTOOLCHAIN=go1.27.4 ... ./scripts/verify.sh 2026.12.2`：在 build 阶段失败并输出 `go.mod requires go >= 1.27.5 (running go 1.27.4)`（本次修复前发现）。
  - `GOTOOLCHAIN=go1.27.5 ... ./scripts/verify.sh 2026.12.2`：`verify OK (2026.12.2)`；`cache/proxy/ingress/orchestration/config/cmd tunnel` 测试、`cache -race`、`vet`、二进制构建均通过。
  - `EXPECTED_UPSTREAM_COMMIT=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df VERIFY_SKIP_ASSEMBLE=1 GOTOOLCHAIN=go1.27.5 ... ./scripts/verify.sh 2026.12.2`：`verify OK (2026.12.2)`。
  - `sh ./scripts/test-ci-build-flow.sh`（Go 1.27.5）：**PASS**；新增 Go 版本解析（正确读取、缺失 go.mod 失败、非法 go 指令失败）及 workflow 静态契约测试。`sh ./scripts/test-ci-scripts.sh`：**PASS**。
  - `go test -count=1 scripts/buildmanifest/main.go scripts/buildmanifest/main_test.go`（Go 1.27.5 + `GOTOOLCHAIN=local`）：**PASS**；`scripts/imageidentity` 测试：**PASS**。
  - `sh ./scripts/check-decisions.sh`：PASS；`go run ./scripts/filesize/main.go`：file-size OK（20 warnings，无 FAIL）；`git diff --check`、`sh -n`、`gofmt -l`（改动无关 Go 文件无输出）、`node`+`js-yaml` 解析 `test-image.yml`（`jobs=verify,publish`）均通过；2026.12.0 临时 worktree 直接应用六补丁成功。
- 边界：本轮未创建 Git 提交/推送，未重新触发 GitHub Actions，未访问 GHCR/VPS，未修改正式发布流程；`release-image.yml` 仍固定 Go `1.27.4`，其正式发布验证保持 `Pending`。

## 2026-12-18：测试镜像构建流程修订验证（最新 stable 快照 + 基础镜像解析）

- 修订范围：`.github/workflows/test-image.yml`、`Dockerfile`、`scripts/image-identity.sh`、`scripts/buildmanifest/main.go`、`scripts/test-ci-scripts.sh`、`scripts/README.md`、`docs/review/image-test-memo.md`、`docs/upstream-maintenance.md`；`release-image.yml` 与 `upstream.lock` 未修改；未 push、未访问 GHCR、未创建 Release。
- 目标：测试镜像继续跟随上游最新 stable，但每次运行固定 tag/commit；解析并校验官方基础镜像 `linux/amd64` RepoDigest；`Dockerfile` 强制显式 `CLOUDFLARED_IMAGE`。
- 执行的检查与结果：
  - `sh ./scripts/test-ci-scripts.sh`：**PASS（退出码 0）**；现有 CI helper 测试全部通过。
  - `sh ./scripts/test-ci-build-flow.sh`：**PASS（退出码 0）**；新增覆盖：test-image workflow 上游快照/预期 commit 门禁/基础镜像解析/发布门禁与串行；`resolve-base-image` 接受 linux/amd64 官方 `repo@sha256`，拒绝非 linux/amd64、`repo:tag@digest`、缺失 RepoDigest、tag 不匹配、多个不同官方 digest、digest 引用与 tag 镜像不一致；`detect-upstream.sh` 对较新 tag 报 `changed=true`；推送前 drift 检查（moved 跳过、匹配允许）；Dockerfile 无默认 `CLOUDFLARED_IMAGE` 契约。
  - `go test -count=1 scripts/buildmanifest/main.go scripts/buildmanifest/main_test.go`（Go 1.27.4 + `GOTOOLCHAIN=local`）：**PASS**；新增 `repo:tag@sha256:` 基础镜像引用拒绝用例。
  - `go test -count=1 scripts/imageidentity/main.go scripts/imageidentity/main_test.go`：**PASS**。
  - `./scripts/image-identity.sh resolve-base-image --tag 2026.12.0`：输出 `CLOUDFLARED_IMAGE=cloudflare/cloudflared@sha256:cfe98613e211b393c5dd7dfd7adc4d302a16d87d7601b5f193edf343cc1e0254`（实际拉取/检查本地官方镜像，linux/amd64）。
  - `go run ./scripts/buildmanifest/main.go write ... -base-image cloudflare/cloudflared:2026.12.0@sha256:...`：拒绝并输出 `base image reference must be <name>@sha256:<64 lowercase hex>`。
  - `docker buildx build`（更新后的 `Dockerfile`，不传 `CLOUDFLARED_IMAGE`）：在 `FROM ${CLOUDFLARED_IMAGE}` 明确失败（`base name (${CLOUDFLARED_IMAGE}) should not be blank`）。
  - `docker buildx build --platform linux/amd64 --load`（显式传入现有已提交候选 `2cddc88` 的 manifest/base-image/binary build args）：成功；随后 `./scripts/image-identity.sh verify-local --image ghcr.io/aaro-n/cloudflared-cache:test-candidate-2cddc88 --manifest dist/build-manifest.json --manifest-sha256 e0c72ece10125f23991af230f251c74bfd7a4355bea35a30acee4df4cc6ceb6c --source https://github.com/aaro-n/cloudflared-cache`：通过（输出 config digest `sha256:9fd55c50065f7a515baa9bd74af1392d2eac762312662ad7c17f645723b5afe7`）。
  - `sh ./scripts/check-decisions.sh`：PASS（退出码 0）；`./scripts/check-patch-boundary.sh 2026.12.0`：OK；`git diff --check`：通过；`node` + `js-yaml` 解析 `test-image.yml`：`jobs=verify,publish`。
- 说明：本轮本地 Docker 构建验证复用已提交候选的 `dist/build-manifest.json` 与二进制（仅验证新 Dockerfile 强制参数与镜像身份校验路径）；当前工作区有未提交的构建流程修订，未重新生成新的提交候选 manifest，也未推送任何标签。

## 2026-12-17：T7 / D55-F1 批次 A/B 最终独立只读复审结论

- 复审范围：批次 A（Store 生产维护闭环：普通 `bodyRetry`、`trashRetry`、ENOSPC/EDQUOT `writable` 恢复与生产触发路径）与批次 B（Sampler 停止等待、`Engine.Close` 生命周期）；只读复审，未修改文件。
- 结论：**T7 `Accepted`；D55/F1 `Accepted`**；未发现 P0/P1 运行时缺陷。已 Accepted 的 T5b、T6、F8、CFG-006 不在本轮复审范围。
- 保留的非阻断项（P3/证据边界）：
  - T7 阶段 7 TDD 红灯证据缺失保留为过程偏差，不改变验收结论；
  - D55/F1 Orchestrator `CloseBounded`/`WaitForShutdown` 集成测试受 CFG6 B-4（不新增上游测试文件）约束，保留为证据边界；
  - 缓存暂时无法写入属于 Cache Best-Effort 能力退化，仅当存在容量安全、资源泄漏、正常转发或关闭安全影响时才提高严重性。
- 验证基线：批次 A/B 的本地测试、`-race`、`vet`、构建、补丁边界、决策检查与文件规模门禁结果见下一节记录；本轮未执行真实 GitHub Actions、GHCR/Registry、Release、Docker 部署或真实采样。

## 2026-12-17：批次 A/B 定点修复验证（Store 生产维护 + Sampler 关闭）

- 项目基线：分支 `t6-integration`，HEAD `f7a0c0a` + 未提交工作区；本轮修改 `cache/store_capacity.go`、`cache/store_lifecycle.go`、`cache/sample_observe.go`、`cache/sample_lifecycle.go`、`cache/engine_store.go`、`cache/maintenance_production_test.go`、`cache/d55_sampler_test.go` 与必要文档；未修改上游文件/补丁/workflow/脚本。
- 上游/工具链：`.build/2026.12.0` 模块 + Go `1.27.4`；把当前 `cache/` 复制到 `/tmp/cfc-batch-review` 临时副本执行，不修改仓库 `.build/`。
- 执行命令与结果：
  - `GOTOOLCHAIN=go1.27.4 go test -count=1 ./cache/...`：PASS
  - `GOTOOLCHAIN=go1.27.4 go test -race -count=1 ./cache/...`：PASS
  - `GOTOOLCHAIN=go1.27.4 go vet ./cache/...`：PASS（无输出）
  - `GOTOOLCHAIN=go1.27.4 go build ./...`：PASS
  - `GOTOOLCHAIN=go1.27.4 go test -count=1 ./config/... ./proxy/... ./orchestration/... ./cmd/cloudflared/tunnel/...`：PASS
  - 定向 `go test -count=1 -v -run '^(TestT4EBodyRetryFromProductionWrite|TestT4ETrashRetryFromProductionWrite|TestT4EENOSPCRecoveryFromProductionWrite|TestT4EEDQUOTRecoveryFromProductionWrite|TestD55SamplerTickAfterStopDoesNotWrite|TestD55EngineCloseWaitsForBlockedTickAndSkipsWrite|TestD55EngineCloseSamplerWaitHonorsContextTimeout|TestD55EngineCloseStopsSampler|TestD55SamplerInvalidConfigLogsNoRawValues)$' ./cache/`：全部 PASS
  - `./scripts/check-patch-boundary.sh 2026.12.0`：patch boundary OK
  - `sh ./scripts/check-decisions.sh`：PASS
  - `GOTOOLCHAIN=go1.27.4 go run ./scripts/filesize/main.go`：file-size OK（20 个 warning，无 FAIL；`sample_observe.go` 拆分生命周期到 `sample_lifecycle.go` 后低于 800 行硬上限）
  - `git diff --check`：通过；`gofmt -l cache`：无输出
- 修复内容：
  - 批次 A：`tryProductionMaintenance` 在退休完成、reader 释放、下一次写容量预留时检查待处理工作，复用 `maintainMu`（`TryLock`，避免 shutdown 等待环）、`drainPendingMaintenance`、`recoverWritable` 与现有 ledger claim；覆盖普通 `bodyRetry`、`trashRetry` 与 ENOSPC/EDQUOT 后 `writable` 恢复；不新增后台 goroutine，无待处理工作时不执行全量扫描。`shutdown` 先设置 `closing` 再等待 `maintainMu`，避免生命周期清理与 drain 的等待环。
  - 批次 B：sampler `stop()` 幂等并在停止后阻止 tick 写快照；tick 在快照写入前/重命名前检查停止状态；`Engine.Close` 先摘除 store，再等待 sampler `doneCh`（遵循 ctx deadline；无 deadline 时 5s 上限），返回组合错误；测试证明 Close 返回时 sampler 已退出及阻塞 tick 的超时语义。
- 证据边界：未执行真实 GitHub Actions、Registry/镜像构建推送/Release、GoToSocial、Docker/daemon 或真实采样；Orchestrator 关闭集成测试仍受 CFG6 B-4 约束保留为证据限制。T7 与 D55/F1 的最终独立只读复审结论为 `Accepted`（见本文顶部记录）；本节仅记录批次 A/B 本地验证结果。

## 2026-12-17：T5b–CFG-006 定点修复验证（复审后）

- 项目基线：分支 `t6-integration`，HEAD `f7a0c0a` + 未提交工作区；本轮修改 `cache/`（T7 退休生产回收、T6 panic/短读日志、F8 缺失 Body/metadata 损坏处理、D55/F1 sampler 日志与关闭、CFG-006 补测）与必要文档；未修改上游文件/补丁/workflow/脚本。
- 上游/工具链：`.build/2026.12.0` 模块 + Go `1.27.4`；当前 `cache/` 复制到 `/tmp/cfc-review/cache` 临时副本执行。
- 执行命令与结果：
  - `GOTOOLCHAIN=go1.27.4 go test -count=1 ./cache/...`：PASS（643 个顶层测试 PASS，0 FAIL）
  - `GOTOOLCHAIN=go1.27.4 go test -race -count=1 ./cache/...`：PASS
  - `GOTOOLCHAIN=go1.27.4 go vet ./cache/...`：PASS（无输出）
  - `GOTOOLCHAIN=go1.27.4 go test -count=1 -cover ./cache/...`：PASS，coverage 85.8%
  - `GOTOOLCHAIN=go1.27.4 go build ./...`：PASS
  - `GOTOOLCHAIN=go1.27.4 go test -count=1 ./config/... ./proxy/... ./orchestration/... ./cmd/cloudflared/tunnel/...`：PASS
  - `./scripts/check-patch-boundary.sh 2026.12.0`：patch boundary OK
  - `./scripts/check-decisions.sh`：PASS
  - `GOTOOLCHAIN=go1.27.4 go run ./scripts/filesize/main.go`：file-size OK（20 warnings，无 FAIL）
  - `git diff --check`：通过（无输出）
  - `gofmt -l cache`：无输出
- 真实二进制启动前校验（在 `/tmp/cfc-review` 构建 `dist/cloudflared`，不改仓库）：
  - 非法主配置 YAML（`cache: [`）：输出 `error parsing YAML in config file at ...: yaml: line 2: did not find expected node content`，未进入 Tunnel 启动；
  - 主配置顶层重复 `cache:`：输出 `error parsing YAML in config file at ...: yaml: unmarshal errors: line 4: mapping key "cache" already defined at line 2`，未进入 Tunnel 启动（C6-MC-10 真实配置解码证据）。
- 证据边界：CFG6 B-4 仍禁止新增/修改上游测试文件，因此 `ReadConfigFile → Configuration.Cache → SetupWithSources → prepareTunnelConfig` 的 in-process Go 端到端测试与 Orchestrator `WaitForShutdown` 阻塞集成测试未加入仓库；已在 `cache/cfg6_wiring_test.go` 补 C6-MC-10 解码镜像与 `SetupWithSources → Engine.Config/StoreReady` 优先级接线测试，并以二进制校验 fail-fast/重复键；D55/F1 的 Cloudflared 自身配置 fail-fast 以二进制证据补充。是否新增上游测试接缝由维护者决定。
- 未执行：真实 GitHub Actions、Registry/镜像构建推送/Release、GoToSocial 真实环境、Docker/daemon、外部采样；不得声称外部环境已验证。

## 2026-12-17：功能盘点本地验证（范围收敛基线）

- 项目基线：分支 `t6-integration`，HEAD `f7a0c0a` + 未提交工作区；仅只读盘点与文档修改，无产品代码修改。
- 上游/工具链：`.build/2026.12.0` 模块 + Go `1.27.4`（`GOTOOLCHAIN=go1.27.4`）；当前 `cache/` 复制到 `/tmp/cfc-inventory` 临时副本执行，不修改 `.build/`。
- 执行命令与结果：
  - `GOTOOLCHAIN=go1.27.4 go test -count=1 ./cache/...`：PASS
  - `GOTOOLCHAIN=go1.27.4 go test -count=1 scripts/buildmanifest/main.go scripts/buildmanifest/main_test.go`：PASS
  - `GOTOOLCHAIN=go1.27.4 go test -count=1 scripts/imageidentity/main.go scripts/imageidentity/main_test.go`：PASS
  - `GOTOOLCHAIN=go1.27.4 sh ./scripts/test-ci-scripts.sh`：PASS（CI helper script tests OK）
  - `./scripts/check-decisions.sh`：PASS
  - `GOTOOLCHAIN=go1.27.4 go run ./scripts/filesize/main.go`：OK（20 个 warning，无 FAIL）
- 未执行：真实 GitHub Actions、Registry、镜像构建/推送/Release、GoToSocial 真实环境、Docker/daemon 访问、真实采样；不得据此宣称外部环境已验证。上述发布验证工作状态为 `Pending`，不是产品功能，不得标 Abandoned；E-002/E-003 采样执行不在 0.1.0 范围且非交付阻断。
- 结果说明：此记录仅证明当前代码的本地测试/脚本检查状态；功能状态、`Pending` 发布验证与 `Abandoned` 清单见 `docs/feature-status.md`。T7 专项复核：`GOTOOLCHAIN=go1.27.4 go test -count=1 -run '^TestT7' -v ./cache/` 于 2026-12-17 全部 PASS（5 个测试文件、58 个顶层测试函数；2026-12-24 复核更正，原记录为 59）；阶段 7 TDD 红灯证据缺失保留为过程偏差（P3），T7 最终独立复审结论为 `Accepted`（见本文顶部记录）。

## 2026-12-12：T6 HIT + MISS singleflight（已实现，待验收）

- 项目工作区：`HEAD cf55a72` + T6 代码/文档改动；**未提交**，不是 CI artifact。
- 上游：`2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638`；Go `1.27.4`（`GOTOOLCHAIN=go1.27.4`）。
- 依据：D54、`docs/review/t6-implementation-plan.md`、`docs/review/t6-test-matrix.md`。
- 新增：`cache/hit.go`（`lookupIdentity`/`serveHit`/`cacheCurrentAge`/`ceAcceptable`/`hasClientConditional`）、`cache/flight.go`（`flightGroup`：`enter`/`leaderDone`/`waiterDone`，等待者上限与 `flightWaitCap`）、`cache/t6_test.go`、`cache/t6_unit_test.go`、`cache/t6_edge_test.go`。修改：`cache/engine.go`（`roundTrip` 接入 HIT + `flightMiss`/`forwardMiss`；`maybeTee` 返回 bool 并携带 leader `onDone`；`Engine.flight`）、`cache/tee.go`（`onDone` 在 commit/abort/读错/关闭时恰好触发一次）、`cache/store_reader.go`（`openObjectEntry` 返回 `indexEntry`；`readMetadata`；`peekEntry`）、`cache/policy.go`（`reasonHit`/`reasonMiss`）、`cache/store_scope_test.go`（改为禁止未来阶段符号）、`cache/engine_test.go`（eligible 无 store 记为 miss）。
- 语义（D54）：只服务新鲜对象（过期/no-cache/stale → MISS）；HEAD 不读缓存；singleflight 按完整 `objectIdentity` 合并，等待者自行 lookup/回源、不复用 leader Body、超限 bypass 不返回 503；HIT 重算 `Age`、回放 allowlist 头、`Content-Length`；HIT 复用 T2 请求准入；正常/提前关闭/读错均释放 T4 读引用。
- 独立只读审查：无 High；已修正 Medium：`waiterDone` 改为按 flight 实例计数（避免旧 follower 扣减新 flight 的等待者）；补充 T6-032/033/035/012 等集成测试；Low：HIT 先用 `peekEntry` 过滤不可服务对象再 open；follower 计时器改用 `time.NewTimer`。已知限制：T3c 拒绝任何 `Content-Encoding`（PD-02 未决），v1 仅存 identity 表示，`ceAcceptable` 为防御性纯函数；HIT/MISS 结构化日志的 `status/duration/bytes/generation` 字段留给 T10（OBS）。
- 执行命令与结果（先 `./scripts/assemble.sh 2026.12.0`）：`go build ./...`、`go test -count=1 ./cache/`、`go test -race -count=1 ./cache/`（T6 另 `-race -count=10`）、`go vet ./cache/...`、`-cover`（84.7%）、`verify.sh`（`verify OK`）、`check-decisions.sh`（PASS）、`file-size`（2 个既有 warning）、`git diff --check`、`gofmt -l cache/`（空）均通过。

## 2026-12-12：D51 基线（cloudflared 2026.12.0 / Go 1.27.4）

- 项目工作区：`HEAD cf55a72`，包含本冻结包（D51/D52）文档改动；**未提交**，因此没有可关联的项目 commit hash，也不是 CI artifact。
- 上游身份：tag `2026.12.0`；annotated tag 对象 `cf9568565b199c1b9ad1d37422778837fed28886`；解引用 commit `735442ba3f83806cb7e9c350d94b1b3904de1638`。`upstream.lock` 的 commit 与解引用结果一致。
- 工具链：本机默认 `go1.24.4 linux/amd64`；以下命令使用 `GOTOOLCHAIN=go1.27.4`，实际运行版本为 `go1.27.4 linux/amd64`。
- 执行命令与结果：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/verify.sh 2026.12.0
  ```

  - 结果：`verify OK (2026.12.0)`。
  - 文件规模门禁：通过，2 个既有 warning（`cache/sample_observe.go` 695 行、`scripts/decisioncheck/validate.go` 404 行）。
  - 组装：commit `735442ba3f83806cb7e9c350d94b1b3904de1638`；应用 0001、0003、0004、0005。
  - 补丁边界：`patch boundary OK (2026.12.0)`。
  - `go build ./...`：通过。
  - 相关上游包测试：`cache`、`proxy`、`ingress`、`ingress/middleware`、`ingress/origins`、`orchestration`、`config`、`cmd/cloudflared/tunnel` 均通过；按仓库规则跳过 `TestConcurrentRequestsToSameDst`。
  - `go test -race ./cache/...`、`go vet ./cache/...`：通过。
  - 二进制构建与 `version`：`DEV (built unknown)`。

- 为排除 Go 测试缓存，另在 `.build/2026.12.0/` 执行：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
  ```

  - 结果：`cache` 测试通过（0.072s）；race 通过（1.224s）；vet 通过。

- 未覆盖：GoToSocial E2E、真实 Edge 请求、崩溃/掉电/磁盘满/inode 注入、benchmark/pprof、Release workflow。
- 基线提醒：D42a 的 AE/Transport 事实采集于 `2026.3.0` + Go `1.24.4`；T5/T6 任何依赖该语义的实现前，必须在本基线上复验。

## 2026-12-12：T4a 对象身份/schema/metadata/layout（已实现）

- 项目工作区：`HEAD cf55a72` + T4a 代码/文档改动；**未提交**，没有可关联的项目 commit hash，也不是 CI artifact。
- 上游：`2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638`；Go `1.27.4`（`GOTOOLCHAIN=go1.27.4`）。
- 新增/修改：`cache/store_schema.go`、`cache/store_layout.go`、AE-only `Vary` 收敛（`parseVaryNamesAEOnly`、`variantHashVersion=v2`）及对应测试。
- 执行命令与结果（`.build/2026.12.0/`）：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 -cover ./cache/...
  ```

  - `go test -count=1 ./cache/...`：通过。
  - `go test -race -count=1 ./cache/...`：通过。
  - `go vet ./cache/...`：通过。
  - `-cover`：86.9%。

- 完整组装验证：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/verify.sh 2026.12.0
  ```

  - 结果：`verify OK (2026.12.0)`；文件规模门禁 2 个既有 warning；补丁边界 OK；`go build ./...`、相关上游包测试、`go test -race ./cache/...`、`go vet ./cache/...`、二进制构建通过。
  - `./scripts/check-decisions.sh`：PASS。
  - `git diff --check`：通过。

- 未覆盖：T4c–T4f（恢复、租约、容量/淘汰、崩溃注入）、HIT/MISS、T5+、真实 Edge/GTS E2E、性能基准。

## 2026-12-12：T4b 临时文件/原子发布/durability（已实现）

- 项目工作区：`HEAD cf55a72` + T4b 代码/文档改动；**未提交**，没有可关联的项目 commit hash，也不是 CI artifact。
- 上游：`2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638`；Go `1.27.4`（`GOTOOLCHAIN=go1.27.4`）。
- 新增：`cache/store_fs.go`（`storeFile`/`storeFS` seam、`publishObject`、`copyBody`、`durabilityNone`/`durabilitySync`）与 `cache/store_fs_test.go`；`cache/store_layout.go` 增加 `tmpDir`/`trashDir`/`metadataDir`/`bodyDir`。
- 写入顺序遵循 D52：Body 临时文件 → 可选 fsync → Body rename → Metadata 临时文件 → 可选 fsync → Metadata rename；`none` 仅承诺同文件系统 rename 可见性，`sync` 额外对文件与父目录 fsync；运行期错误回滚本次创建的文件，崩溃遗留孤儿 Body 交由 T4c 恢复。
- 执行命令与结果（先 `./scripts/assemble.sh 2026.12.0`，再在 `.build/2026.12.0/`）：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 -cover ./cache/...
  ```

  - `go test -count=1 ./cache/...`：通过。
  - `go test -race -count=1 ./cache/...`：通过。
  - `go vet ./cache/...`：通过。
  - `-cover`：86.4%。

- 完整组装验证：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/verify.sh 2026.12.0
  ```

  - 结果：`verify OK (2026.12.0)`；文件规模门禁 2 个既有 warning；补丁边界 OK；`go build ./...`、相关上游包测试、`go test -race ./cache/...`、`go vet ./cache/...`、二进制构建通过。
  - `./scripts/check-decisions.sh`：PASS。
  - `git diff --check`：通过。

- 未覆盖：T4c–T4f（恢复/索引/租约/容量/崩溃注入）、HIT/MISS、T5+、真实 Edge/GTS E2E、性能基准。

## 2026-12-12：T4c 启动扫描/配对校验/索引重建（已实现）

- 项目工作区：`HEAD cf55a72` + T4c 代码/文档改动；**未提交**，没有可关联的项目 commit hash，也不是 CI artifact。
- 上游：`2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638`；Go `1.27.4`（`GOTOOLCHAIN=go1.27.4`）。
- 新增：`cache/store_index.go`、`cache/store_recover.go`、`cache/store_scan.go` 及对应测试；`cache/store_fs.go` 扩展 `removeAll`/`readDir`/`stat`/`lstat`/`open` seam；`cache/store_layout.go` 增加 `metadataRoot`/`bodyRoot`。
- 恢复契约：扫描 `<root>/v1`；校验 metadata JSON（严格字段/尾随数据/大小上限）、schema/identity、metadata 路径与 identity 一致性；按 generation 配对 Body；校验普通文件、长度和 SHA-256；清理临时文件、trash、孤儿 Body、缺 Body 的 metadata、旧 generation、损坏/不匹配对象；扫描根拒绝符号链接，新建目录 0700。`store.recover` 完成前不 Ready；任一扫描/清理错误清空索引并保持未 Ready（LIFE-002：调用方禁用缓存、Tunnel 继续 passthrough）。
- T4-052 说明：扫描覆盖分片大规模目录，并仅对通过结构检查的候选对象计算 SHA-256；维护者已批准（2026-12-12）启动期校验策略，惰性“首次读取时按需校验”不作为 v1 要求；仅在有性能证据时调整。
- 执行命令与结果（先 `./scripts/assemble.sh 2026.12.0`，再在 `.build/2026.12.0/`）：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 -cover ./cache/...
  ```

  - `go test -count=1 ./cache/...`：通过。
  - `go test -race -count=1 ./cache/...`：通过。
  - `go vet ./cache/...`：通过。
  - `-cover`：86.1%。

- 完整组装验证：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/verify.sh 2026.12.0
  ```

  - 结果：`verify OK (2026.12.0)`；文件规模门禁 2 个既有 warning；补丁边界 OK；`go build ./...`、相关上游包测试、`go test -race ./cache/...`、`go vet ./cache/...`、二进制构建通过。
  - `./scripts/check-decisions.sh`：PASS。
  - `git diff --check`：通过。

- 未覆盖：T4d–T4f（租约/generation/容量/淘汰/崩溃注入）、HIT/MISS、T5+、真实 Edge/GTS E2E、性能基准。

## 2026-12-12：T4d 写入租约/generation fencing/读引用（已实现）

- 项目工作区：`HEAD cf55a72` + T4d 代码/文档改动；**未提交**，没有可关联的项目 commit hash，也不是 CI artifact。
- 上游：`2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638`；Go `1.27.4`（`GOTOOLCHAIN=go1.27.4`）。
- 新增：`cache/store_lease.go`（写租约、`commitObject`、generation 计数、`invalidate`/`evict`、pending Body 删除）与 `cache/store_reader.go`（`openObject`、按 generation 的读引用、`objectReader`、Double Close 安全）及对应测试；`cache/store_index.go` 增加 `remove`/`snapshot`；`cache/store_recover.go` 串行化扫描、活跃租约时返回 busy，并从恢复的 metadata generation 初始化 fence。
- 语义：同一 `baseKey||variantHash` 仅一个提交者；提交前后都校验 fence，失效/淘汰推进 fence，旧提交回滚文件；读引用在查找同一临界区先增后打开文件，替换/失效时引用归零后才删除 Body；`recover` 存在活跃租约时不清空状态。
- 独立只读 review：无 High；已修正并发 `recover` 覆盖租约状态、提交与 `release` 竞争、删除前路径解析、删除失败重新挂起等 Medium。
- 执行命令与结果（先 `./scripts/assemble.sh 2026.12.0`，再在 `.build/2026.12.0/`）：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 -cover ./cache/...
  ```

  - `go test -count=1 ./cache/...`：通过。
  - `go test -race -count=1 ./cache/...`：通过。
  - `go vet ./cache/...`：通过。
  - `-cover`：86.0%。

- 完整组装验证：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/verify.sh 2026.12.0
  ```

  - 结果：`verify OK (2026.12.0)`；文件规模门禁 2 个既有 warning；补丁边界 OK；`go build ./...`、相关上游包测试、`go test -race ./cache/...`、`go vet ./cache/...`、二进制构建通过。
  - `./scripts/check-decisions.sh`：PASS。
  - `git diff --check`：通过。

- 未覆盖：T4e–T4f（容量/淘汰/trash/崩溃注入）、HIT/MISS、T5+、真实 Edge/GTS E2E、性能基准。

## 2026-12-12：T4e 容量/淘汰/Trash/MinFreeBytes（已实现）

- 项目工作区：`HEAD cf55a72` + T4e 代码/文档改动；**未提交**，没有可关联的项目 commit hash，也不是 CI artifact。
- 上游：`2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638`；Go `1.27.4`（`GOTOOLCHAIN=go1.27.4`）。
- 新增：`cache/store_capacity.go`（limits/usage/reserved、MinFreeBytes、writable、maintain、`estimateMetadataLength`）、`cache/store_evict.go`（Keep/LRU、trash、删除重试）、`cache/store_disk_linux.go`/`store_disk_other.go`（Statfs、ENOSPC/EDQUOT/EMFILE）；`store_lease.go` 提交预检/记账与 trash 删除；`store_reader.go` touch；`store_recover.go` 账本初始化与恢复隔离；`store_fs.go` freeBytes/MetadataLength；`config.go`/`layer.go`/`yaml.go`/`env.go` 的 `MinFreeBytes`；对应测试。
- 语义：usage 覆盖索引 Body+metadata+trash；提交前预留并检查 `max_size`/`MinFreeBytes`；淘汰先 Keep 到期再 LRU；evict 经 trash，删除失败重试且不重新注册；ENOSPC 按空间/阈值恢复，EDQUOT 必须临时写探测且清理成功，EMFILE 只失败当前操作。
- metadata 预留：提交预留在 `commitObject` 用 `needed = effective 上限 + estimateMetadataLength(meta, effective)`；`estimateMetadataLength` 以 `BodyLength=effective`、64 个 0 的 `BodySHA256` 序列化取上界（实际 body ≤ effective、SHA-256 恒为 64 字符，故为真实上界）。已移除固定 8 KiB 预留常量，极小 `MaxSize` 下也不会让实际 metadata 计入后突破 `MaxSize`，无法满足预算时在写文件前拒绝并回滚。
- 独立 review：首轮发现一个 High（非 trash 删除/rename 失败导致 usage 虚增、错误淘汰/写死）及若干 Medium；已修正（body 删除重试队列、metadata 删除先于索引变更、maintain 串行化、探测移出锁、限额锁内读取）；复查无剩余 High。维护者边界复核后又修正一处：固定 8 KiB metadata 预留改为按实际 metadata 上界估算（`TestT4ESmallBudgetAccountsMetadata`、`TestT4ESmallBudgetRejectsMetadataOverflow`、`TestT4ECommitNeverExceedsMaxSize`、`TestT4EConcurrentCommitsRespectMetadataBudget`）。
- 执行命令与结果（先 `./scripts/assemble.sh 2026.12.0`，再在 `.build/2026.12.0/`）：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 -cover ./cache/...
  ```

  - `go test -count=1 ./cache/...`：通过。
  - `go test -race -count=1 ./cache/...`：通过。
  - `go vet ./cache/...`：通过。
  - `-cover`：85.4%。

- 完整组装验证：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/verify.sh 2026.12.0
  ```

  - 结果：`verify OK (2026.12.0)`；文件规模门禁 2 个既有 warning；补丁边界 OK；`go build ./...`、相关上游包测试、`go test -race ./cache/...`、`go vet ./cache/...`、二进制构建通过。
  - `./scripts/check-decisions.sh`：PASS。
  - `git diff --check`：通过。

- 未覆盖：HIT/MISS、T5+、真实 Edge/GTS E2E、性能基准。

## 2026-12-12：T4f 崩溃注入与综合验证（已实现）

- 项目工作区：`HEAD cf55a72` + T4f 代码/文档改动；**未提交**，没有可关联的项目 commit hash，也不是 CI artifact。
- 上游：`2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638`；Go `1.27.4`（`GOTOOLCHAIN=go1.27.4`）。
- 新增：`cache/store_lifecycle.go`（`shutdown`：拒绝新写入/打开、按 ctx 有界排空在途写入与删除、排空后清理 `tmp/` 并置未就绪；不重写 metadata）、`cache/store_crash_test.go`、`cache/store_lifecycle_test.go`、`cache/store_t4f_scope_test.go`。修改：`store_recover.go`（`closing`/`closed` 字段与 recover 重置）、`store_lease.go`/`store_reader.go`（关闭期间 `errStoreClosed`）。
- 覆盖：崩溃点→磁盘残留→重启恢复矩阵（临时 Body/metadata、孤儿 Body、缺 Body metadata、坏 metadata JSON、长度/SHA-256 不符、旧 generation、trash）；恢复幂等；旧 generation 在新对象确认后再清理；恢复失败时 Store 不 Ready 且重启可恢复；并发 commit/open/invalidate 后重启 race；`shutdown` 排空/有界超时/临时文件清理/关闭后可重启；metadata 与回放不含 hop-by-hop；`nil`/空 Trailer 与 HTTP/2 pending 交由 T5。
- 执行命令与结果（先 `./scripts/assemble.sh 2026.12.0`，再在 `.build/2026.12.0/`）：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 -cover ./cache/...
  ```

  - `go test -count=1 ./cache/...`：通过。
  - `go test -race -count=1 ./cache/...`：通过。
  - `go vet ./cache/...`：通过。
  - `-cover`：85.5%。

- 完整组装验证：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/verify.sh 2026.12.0
  ```

  - 结果：`verify OK (2026.12.0)`；文件规模门禁 2 个既有 warning；补丁边界 OK；`go build ./...`、相关上游包测试、`go test -race ./cache/...`、`go vet ./cache/...`、二进制构建通过。
  - `./scripts/check-decisions.sh`：PASS。
  - `git diff --check`：通过。

- 未覆盖：HIT/MISS、T5+、真实 Edge/GTS E2E、性能基准。T4f 的 `shutdown` 是存储层原语，尚未接入 Engine 生命周期；关闭期 metadata 快照写入留给 T5。

## 2026-12-12：T5 单请求 MISS 写入（已实现并验收）

- 项目工作区：`HEAD cf55a72` + T5 代码/文档改动；**未提交**，没有可关联的项目 commit hash，也不是 CI artifact。
- 上游：`2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638`；Go `1.27.4`（`GOTOOLCHAIN=go1.27.4`）。
- 新增：`cache/store_stream.go`（推送式流写入 `beginStream`/`Write`/`finish`/`abort`）、`cache/store_staged.go`（`publishStagedBody`）、`cache/tee.go`（`teeBody`）、`cache/t5_test.go`、`cache/t5_edge_test.go`。修改：`cache/engine.go`（`store` seam、`maybeTee`、durability 映射、绝对 freshness）、`cache/store_scope_test.go`（允许写路径，仍禁读/服务符号）。
- 语义：GET 200/203 在准入通过且可存储时边转发边写；EOF + 长度相符 + Trailer 复查通过才提交；客户端关闭/读错/长度不符/Trailer/超限/容量不足/Store 关闭均不提交；缓存侧失败不改变客户端响应；`none→none`、`meta/full→sync`；HEAD/204 不写；HIT/lookup/singleflight/304/stale 未接入。
- 独立 review：无 High；已修正三项：流式 ENOSPC/EDQUOT 调用 `recordPublishErrorLocked`、panic 时 abort 已开始的流、`FreshUntil` 基于 `Now`。
- 执行命令与结果（先 `./scripts/assemble.sh 2026.12.0`，再在 `.build/2026.12.0/`）：

  ```sh
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
  GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 -cover ./cache/...
  ```

  - `go test -count=1 ./cache/...`：通过（含 T5-001..026 对应用例）。
  - `go test -race -count=1 ./cache/...`：通过。
  - `go vet ./cache/...`：通过。
  - `-cover`：84.4%。

- 完整组装验证：`./scripts/verify.sh 2026.12.0` → `verify OK`；`check-decisions.sh` PASS；文件规模门禁 2 个既有 warning；`git diff --check` 通过。
- 未覆盖 / 已知限制：**Store 生产生命周期集成（`New` 创建、recover、Ready、shutdown、passthrough）为独立待办任务，真实部署尚未自动写入；需单独授权后实施。** HIT/MISS、singleflight、304/stale、Admin、指标、真实 Edge/GTS E2E 未开始。

## 2026-12-12：Store 生产生命周期集成（已实现，待验收）

- 项目工作区：`HEAD cf55a72` + 生命周期代码/补丁/文档改动；**未提交**，不是 CI artifact。
- 上游：`2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638`；Go `1.27.4`。
- 新增：`cache/engine_store.go`（`Open`/`Close`/`StoreReady`/`openStore`）、`cache/engine_store_test.go`。修改：`cache/engine.go`（`storeMu`/`lifecycleMu`，`maybeTee` 通过 `currentStore` 读取）、`cache/store_lifecycle.go`（shutdown 临时文件清理使用调用方 ctx）。补丁：`0005` 在 `prepareTunnelConfig` 调用 `engine.Open(ctx)`；`0004` 在 `waitToCloseLastProxy` 用 10s 超时调用 `cacheEngine.Close(ctx)`，并暴露 `shutdownDone`/`WaitForShutdown()`；`0006` 在 orchestrator 创建后 `wg.Add(1)` 并 `go orchestrator.WaitForShutdown()`，把关闭排空纳入进程级 `wg`。新增 `.gitattributes` 排除 `patches/*.patch` 的 whitespace 检查。
- 语义：启动时按 config 构建 layout/limits 并 Recover，成功才 attach store；失败只 warning 并保持 passthrough（LIFE-002）。关闭时先把 store 置 nil（新请求 passthrough），再有序排空/清理，超时记录（LIFE-003）。
- 独立 review：无 High；已修正：temp 清理改为受 ctx 约束；测试补充“失败不 attach 半就绪 store”“关闭超时有界”“关闭清理 tmp”“double Open/Close 幂等”。关闭 goroutine 现已由补丁 `0006` 纳入进程级 `wg`，正常退出保证 `waitToShutdown` 的 `wg.Wait()` 等到 `cacheEngine.Close(ctx)` 完成后才返回；强制 `SIGKILL` 仍属尽力而为，由下次 Recover 兜底。
- 执行命令与结果（先 `./scripts/assemble.sh 2026.12.0`）：`go build ./...`、`go test -count=1 ./cache/... ./orchestration/ ./cmd/cloudflared/tunnel/`、`go test -race ./cache/...`、`go vet ./cache/...`、`-cover`（84.5%）、`verify.sh`（`verify OK`）、`check-decisions.sh`（PASS）、`file-size`（2 个既有 warning）、`patch boundary OK`、`git diff --check` 均通过。关闭 join 验证：无缓存时 `cacheEngine==nil`，`Close` no-op，join goroutine 在 ctx 取消后立即返回；有缓存时 `waitToCloseLastProxy` 关闭 `proxyShutdownC`→`Close`→`close(shutdownDone)`，join goroutine 仅等待 `shutdownDone`，无死锁；`wg` 生命周期由 `wg.Add(1)`/`defer wg.Done()` 配对。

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
