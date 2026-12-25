# 只读 upstream-check 定时检查设计（2026-12-23）

> **2026-12-25 D64 更新：** 活跃路径已统一为 `.github/workflows/pipeline.yml`。原 `upstream-check.yml` 与 `ai-gate-check.yml` 被取代；`schedule` 通过 `resolve-project-release.sh` 解析最新正式项目 Release，无 Release 时 `no_project_release` 跳过且不访问 GHCR；有 Release 时读取 `latest` 镜像 metadata，`latest` 不存在则 `no_latest_image` 跳过，上游 tag+revision 未变则 `skip_unchanged`，变化时固定最新上游 stable 与该正式 Release tag commit，经 verify（组装/基础测试/构建）→ AI gate 通过后由 `publish-upstream` 直接发布 `latest`、`v<CF>-<PROJECT>` 与时间戳标签（不创建正式项目 tag/Release、不经过 Environment，与 `release` 共享 `ghcr-latest-push` 互斥）；正式发布入口为 `release: published` → Candidate → 手动 Promote（经 `release-promotion` Environment）。已移除手动 `mode=candidate`。下列 2026-12-23 只读 watcher 内容作为历史设计保留；`scripts/upstream-watch.sh` 的离线测试仍保留。正式项目 tag/Release 仍必须经过 `release-promotion` 审批。

- 状态：本地实现与离线测试通过；2026-12-23 已完成首次远程验证（`ai-gate-check` 真实 PASS run `51378328818`，无正式 Release 时 `no_project_release` run `51363200331`，正式 Release 后 `skip_unchanged` run `51384616707`；同次发布链 `v0.1.0` 已完成 Candidate → Promote → Immutable Release → `latest`）；不改变已冻结的 D59/D60/D61 发布契约。
- 范围：只读检测正式 `latest` 镜像与 Cloudflare 最新已正式发布 stable 的差异；不构建、不推送、不创建 Candidate、不调用 Promote、不写正式 OCI tag / Git project tag / GitHub Release / `latest`。
- 相关：`docs/review/release-system-freeze.md`、`docs/review/phase-2c-design-freeze.md`、`docs/upstream-maintenance.md`、`docs/feature-status.md`。

## 1. 触发与权限

- `.github/workflows/upstream-check.yml` 仅支持 `schedule`（每日 cron `17 3 * * *`）与 `workflow_dispatch`。
- 手动触发只允许 `refs/heads/main`；非 main 在查询任何 API/GHCR 前 fail-closed。
- 顶层权限仅 `contents: read`、`packages: read`；无 `write` 权限、无 job 级权限放宽。
- 不因 push、PR、Release 或上游 Release 事件触发；不触碰 `test-image.yml` 的触发语义。
- `candidate-image.yml` 仍为 manual-only / main-only；`promote-release.yml` 仍为 manual-only 且正式写入受 `release-promotion` Environment 保护；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留），不启用、不复用。

## 2. 检查状态机

允许状态：

| 状态 | 含义 | 行为 |
| --- | --- | --- |
| `no_project_release` | 当前仓库尚无正式 GitHub Release（非 Draft、非 Prerelease、存在 `published_at`） | 正常跳过；不得访问 GHCR / `detect-upstream.sh` / AI |
| `skip_unchanged` | 已读取正式 `latest` OCI 元数据，且 upstream tag 与 revision 均与上游最新 stable 相同 | 不运行 AI、不构建 |
| `changed_blocked_ai` | tag 或 revision 任一不同，进入 AI gate 占位后被阻断 | 不构建、不创建 Candidate、不写任何正式通道 |
| `error` | API、Registry、身份解析、认证、格式校验或内部错误 | 非零退出，fail-closed |

不存在持久化 progress / recovery / completion 状态机，也不新增 Candidate Record 字段。

## 3. 步骤契约

1. 通过 `scripts/check-project-release.sh` 分页查询当前 `GITHUB_REPOSITORY` 的 GitHub Releases；API 失败、非法布尔、缺少正式 `published_at`、字段异常全部 fail-closed。无正式 Release 时输出 `status=no_project_release` 并结束流程。
2. 正式 Release 存在时，调用 `scripts/candidaterecord` 的 `inspect-upstream`（复用既有 `go-containerregistry` 依赖与 Registry 错误分类）读取 `ghcr.io/<owner>/<repo>:latest`：
   - 仅 GET top-level manifest/index、唯一 `linux/amd64` 子 manifest 与 config blob；
   - 校验 manifest/index digest、config digest 与 config blob 实际 SHA-256；
   - 从 `.config.Labels` 读取 `io.cloudflared-cache.upstream.tag` 与 `io.cloudflared-cache.upstream.revision`，严格校验 `x.y.z` 与 40/64 位小写 hex；
   - 不请求任何 layer blob，不调用 `docker pull`。
   - 凭据仅通过环境变量传入（`GHCR_READ_TOKEN` 来自 Actions `GITHUB_TOKEN`）；日志、输出、错误均不包含 token。
3. 调用 `scripts/detect-upstream.sh` 获取 Cloudflare 最新已正式发布 stable tag 与 peeled commit；不回退 `upstream.lock`。
4. 同时比较 tag 与 revision：完全相同为 `skip_unchanged`；任一不同为 changed。
5. changed 时先调用只读 `scripts/upstream-change-summary.sh` 通过 GitHub compare API 获取 `latest_tag...upstream_tag` 的有界变更摘要（commit 标题、文件路径、补丁目标文件 diff），再调用 `scripts/ai-compatibility-gate.sh`（Cloudflare Workers AI）与 `scripts/ai-gate-validate.sh`：
   - 通过 GitHub Secrets 注入 `CF_API_TOKEN`、`CF_ACCOUNT_ID`，GitHub Variables 注入 `CF_AI_GATEWAY_ID`、`CF_AI_MODEL`；token 只经环境变量传入临时 header 文件（`umask 077`），不进入命令行参数、日志、输出或错误。
   - `POST https://api.cloudflare.com/client/v4/accounts/<CF_ACCOUNT_ID>/ai/run`，body 含 `model`、`input.messages`、`input.max_tokens`（`max_tokens=512`）；Gateway 通过 `cf-aig-gateway-id` 请求头发送。
   - 校验 HTTP 状态码必须为 200、Cloudflare `success == true`、`result` 为对象；从 `result.response`（字符串或对象）或 `result.choices[0].message.content` 回退提取模型输出，严格解析 JSON `{result,reason}`，结果仅允许 `PASS`、`BLOCKER`、`UNCERTAIN`（历史 `FAIL` 被拒绝并按 `UNCERTAIN` fail-closed）。
   - 模型输入包含上游身份、项目补丁目标文件、项目补丁摘录与变更摘要（含补丁目标文件上游 diff）；摘要缺失/非法在调用 API 前即 fail-closed 为 `UNCERTAIN`。
   - 最终输出严格 Gate schema：`{result, reason, inputs_digest, evaluator}`；`inputs_digest` 覆盖比较输入与变更摘要，`evaluator` 为 `cloudflare-workers-ai/<CF_AI_MODEL>`（缺配置时为 `not-configured`）。
   - 配置缺失/非法、curl 超时或非零、HTTP 非 200、Cloudflare `success=false`、响应为空/非法 JSON、缺少模型输出、模型输出非法 JSON、Gate schema 非法、未知字段、非法 result 全部映射为 `UNCERTAIN`。
   - 只有合法 `PASS` 才允许继续后续构建/Candidate 步骤；`BLOCKER`/`UNCERTAIN` 均阻断。Watcher 本身仍不自动创建 Candidate 或触发 Promote：`PASS` 仅输出 `changed_ai_pass` 供人工启动 Candidate 使用。
6. 新增 `.github/workflows/ai-gate-check.yml`：仅 `workflow_dispatch`、只读 `contents: read`，输入基准 `latest_tag`/`latest_sha` 并调用 `detect-upstream.sh` 解析最新 stable 后执行 AI gate；不拥有 Candidate/Promote/Release/Tag/GHCR 写权限，结果非 PASS 时以失败退出供人工记录。
7. GitHub Actions Summary 明确记录状态、旧/新 tag 与 revision、latest manifest/config digest 与 AI gate 状态，不记录 token。

## 4. 测试与远程边界

- `scripts/candidaterecord/upstream_inspect_test.go`：fake OCI Registry 请求路径断言，覆盖 OCI/Docker manifest、OCI index/Docker manifest list、平台唯一性、缺失/错误 config、401/403/404/5xx/超时、非法 labels 与“不请求 layer blob”。
- `scripts/test-ci-upstream-watch.sh`：正式 Release 兼容性/分页/API 失败、watcher 状态机、tag+SHA 比较、AI parser（测试替身 PASS/BLOCKER/UNCERTAIN，legacy FAIL 拒绝）、缺失配置 UNCERTAIN、全流程副作用隔离、workflow 只读契约；已接入 `scripts/verify.sh`。
- `scripts/test-ci-ai-gate.sh`：fake Cloudflare API 成功 PASS/BLOCKER/UNCERTAIN（legacy FAIL 拒绝）、HTTP 非 200、`success=false`、超时、空响应、非法 API JSON、非法模型输出/Gate schema、配置缺失/非法、对象/choices 响应形态、变更摘要注入与非法摘要拒绝、token 不泄漏、request 格式（model/input.messages/input.max_tokens + `cf-aig-gateway-id` header）与 workflow 只读契约；已接入 `scripts/verify.sh`。
- 本地离线测试通过不等于真实 GitHub Actions / GHCR / Immutable Release 验收通过；2026-12-23 的首次 `v0.1.0` 远程发布验证已在本文件状态与 `docs/feature-status.md` §4.2 记录（含首次 Promote 因 attestation 延迟在 immutable verify 失败、按幂等 `mode=recover` 重验通过）。
