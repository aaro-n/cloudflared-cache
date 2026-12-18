# E-003 采样器候选扩展 · Test Tunnel 功能验证计划（草案）

> **执行状态：不在 0.1.0 工作范围（非产品功能、非交付阻断）。** 不再等待或申请 Test Tunnel 部署授权，也不执行本验证计划；文档保留为历史计划记录。E-002/E-003 采样与下游证据计划不纳入 0.1.0，也不得宣称证据已取得；见 [`docs/feature-status.md`](../feature-status.md)。

> **性质：验证计划。** 状态 `proposed`。本文只描述如何在 **独立 Test Tunnel** 上验证已实现的采样器候选扩展。
>
> **当前状态：** 构建已验证（2026-12-10，见附录 A）；**等待 Test Tunnel 部署授权**。
>
> **不是** 部署授权、**不是** E-002/E-003 正式证据、**不关闭 Gate 0**、**不改变 PD-01 状态**、**不授权 T2b/T3**。
> 本文落盘不代表任何容器、镜像、Compose 或生产配置将被改动。
> 对应批准记录 §6 第二阶段；批准记录与裁决记录均为 `accepted`，但阶段推进仍须逐项授权。

## 0. 目的与范围

在独立 Test Tunnel 上验证**已实现的采样器候选扩展**（方案 A）链路可用、统计自洽、转发透明。

- 覆盖：采样器启动/接线、观察总体与候选子集双统计、分类守恒、候选 Vary/unique 隔离、Body nil 仅诊断、8 KiB 预算独立诊断、快照兼容字段、连续快照、透明转发。
- 不覆盖：正式 24h 取证、候选数量/唯一 host-path 门槛认定、PD-01 裁决。
- 不在本轮执行：任何部署、容器重建、Token 变更、提交或推送。

## 1. 身份来源决策（已裁决）

测试镜像身份来源的两个层面均已裁决：

- **镜像来源**：选项 A —— 先提交实现，再从干净 commit 构建。实现已提交于 `532333913a8c29a6811634cb4b821599b1d39a4f`；构建与身份记录见 **附录 A**。
- **`build.revision` 处理**：选项 1 —— 照 CI 配方（`-buildvcs=false`）构建，接受快照 `build.revision="unknown"`；身份改由二进制版本串、二进制 SHA-256、镜像 ID、镜像 label 交叉核对（附录 A 第 5 节）。

> 快照 `build.version` / `build.revision` 来自 `debug.ReadBuildInfo()`。`build.revision="unknown"` 仅够用于**本次功能验证**；正式 E-003 证据前须另行评估构建身份方案（见 §10 与附录 A 第 5 节）。跨 `run_id`/跨 commit 的快照仍不得仅凭 `schema_version`/`classifier_version` 相同就合并。

## 2. 部署前基线核对（只读）

在**部署主机**上逐项记录（不重启、不改配置）：

| 项 | 记录内容 | 依据 |
| --- | --- | --- |
| 项目状态 | `git rev-parse HEAD`、`git status --short`、未提交文件清单 | 本仓库 |
| 上游基线 | `upstream.lock`：`upstream_tag`、`upstream_commit`、`go_version` | `upstream.lock` |
| 门禁基线 | 最近一次 `./scripts/verify.sh <tag>` 结果、tag、上游 commit、项目源码 commit | 已通过：`2026.12.0` / `735442b…` |
| 测试镜像 | `:test` 当前 `docker inspect` 的**不可变 digest**（不用标签代替） | 部署主机 |
| 测试容器 | 名称、Compose 项目、启动命令、挂载、网络、connector 数量、连接状态 | 部署主机 |
| 配置有效性 | `TUNNEL_CACHE_ENABLED`、`TUNNEL_CACHE_SAMPLE*`、`max_object_size` 的实际来源与值 | 部署主机 |
| 隔离确认 | 生产 Tunnel 与 GoToSocial 不在本轮操作范围 | 部署主机 |

> `max_object_size` 必须来自 Engine 实际校验通过的配置（`TUNNEL_CACHE_MAX_OBJECT_SIZE` 或规则/YAML 文件），不得猜测默认值。快照 `max_object_size` 与该来源必须一致。

## 3. 目标对象与安全边界

- 只操作**独立 Test Tunnel**（历史记录：Compose 项目 `gts-test`、容器 `cloudflared_tunnel_test`、Public Hostname `test.8w.ee` → `http://gotosocial:8080`）。
- **动手前**必须用 `docker inspect` 确认目标容器就是测试容器；生产 Tunnel（当前运行 `ghcr.io/aaro-n/cloudflared-cache:test`，状态待确认）**不得**重启或重建。
- 禁止 `docker compose up` 连带重建 GoToSocial；只针对测试 Tunnel 单个服务操作。
- 不输出 Tunnel token、数据库口令等秘密；如需临时 token，验证后轮换。

## 4. 被测配置（Test Tunnel 专用）

| 环境变量 | 取值 | 说明 |
| --- | --- | --- |
| `TUNNEL_CACHE_RULES_FILE` | `/etc/cloudflared/cache-rules.json`（或既有测试规则） | 提供 `/assets/`、`/fileserver/` 规则以创建 Engine |
| `TUNNEL_CACHE_ENABLED` | **未设置 / `false`** | 必须保持关闭，采样器才会挂载（`attachSampler` 在 `Enabled=true` 时拒绝挂载并告警） |
| `TUNNEL_CACHE_SAMPLE` | `both`（或 `e003`） | 需覆盖 E-003 候选统计 |
| `TUNNEL_CACHE_SAMPLE_OUT` | `/var/lib/cloudflared/pd01-sample.json` | 快照输出路径 |
| `TUNNEL_CACHE_SAMPLE_INTERVAL` | 功能验证可用 `1m`；正式窗口用 `5m` | 允许范围 `[1m, 1h]` |
| `TUNNEL_CACHE_MAX_OBJECT_SIZE` | 显式设置（例如 `64MiB`） | 确认快照 `max_object_size` 与之相等 |

> 采样与缓存不可同时启用：`TUNNEL_CACHE_ENABLED` 为真时采样器不挂载，验证无意义。

## 5. 验证项与通过判据

| # | 检查项 | 通过判据（可核对字段/日志） |
| --- | --- | --- |
| 1 | 采样器启动 | 有采样快照文件生成；日志出现 `cache sample snapshot`；`snapshot_seq` 递增 |
| 2 | 双统计分离 | 同一快照同时含 `e003.responses_200`（观察总体）与 `e003.candidate.*`（候选子集），二者独立累计 |
| 3 | 分类守恒 | `candidate.classified_total == candidate.responses + candidate.non_candidate + candidate.undecidable`，且等于该窗口内参与判定的源站 200 数 |
| 4 | 候选 Vary 隔离 | `candidate.vary` 只反映最终 `candidate`；非候选/不可判定的 Vary 不进入 `candidate.vary`（对比 `e003.vary`） |
| 5 | 候选 unique 独立 | `candidate.unique.per_path` 独立于 `e003.unique.per_path`；按 host-path（query 不计）去重；`salt_ok=true` |
| 6 | Body nil 仅诊断 | 出现零长度 200 时 `other_status["body_nil"]` 与 `candidate.reasons["body_nil"]` 计数，且该响应仍参与分类（不被提前排除） |
| 7 | 8 KiB 预算独立诊断 | `budget.over_budget` 与 `candidate.reasons["budget_over"]` 独立计数，不因最终三态而丢失；`candidate.budget` 只累计 final candidate |
| 8 | 快照兼容字段 | `schema_version="e003-sample-v2"`、`classifier_version="e003-candidate-v1"`、`max_object_size` 与配置一致、`build.version`/`build.revision` 非空 |
| 9 | 连续快照 | `snapshot_seq` 单调递增、计数累计不倒退、`gaps.missing_intervals=0`（窗口内无缺口）、`counters_reset=false` |
| 10 | 透明转发 | 采样失败/panic 不影响源站请求转发；响应头/体与未采样一致 |

> 判据基于 `docs/review/e002-e003-sampler-design.md` 与批准记录 §3、§4；具体三态优先级以批准记录原文为准。

## 6. 快照读取与核对方法

- 读取 `TUNNEL_CACHE_SAMPLE_OUT` 指向的 JSON，校验字段（见 §5）。
- 分类守恒用快照内字段计算，不依赖日志。
- 采样比例（IA-01）**分母 = 观察总体 `e003.responses_200`**，并单独报告 `candidate.undecidable`；不在快照外另立算法。
- 结合 `other_status` 与 `paths` 解读：源站 200 之外的响应（如 CF 边缘命中导致的 `304`）会落在 `other_status`，不进入候选分类。

## 7. 已知限制（设备上难以覆盖的分支）

以下分支主要由单元测试覆盖（`cache/*_test.go`），Test Tunnel 只做**尽力**触达，不得因设备上未触达而判失败，也不得据此宣称正式取证已达标：

- SSE（`Content-Type: text/event-stream`）、Trailer（present/unknown）、非 chunked + `Trailer` 头异常、`ContentLength < -1`、多值/非法 `Content-Type`、`Vary:*`/非法成员等**确定排除/不可判定**分支。
- 8 KiB 预算超限与空 Body 的**运行时**构造（真实 GTS 流量不易精确产生）。
- CF 边缘缓存导致的源站 `304`：需用 cache-busting query 强制回源 200（历史经验见 `sampler-fn-verification.md` §5），且 `pathClass` 用 `URL.Path`（不含 query）。

## 8. 回滚与清理（仅在授权部署后适用）

1. 关闭采样：设置 `TUNNEL_CACHE_SAMPLE` 为空/移除并重启**测试** Tunnel；保持 `TUNNEL_CACHE_ENABLED=false`。
2. 确认不再生成新快照、请求恢复原始透传。
3. **只重启测试 Tunnel 单服务**，不执行可能连带重建 GoToSocial 的整项目 Compose 操作；操作后确认 GoToSocial 容器未被意外重建。
4. 镜像回退使用预先记录的**完整 digest / image ID**，不用可变 `:test` 标签。
5. 回滚前后记录：镜像 digest、Compose 配置、connector 状态、GoToSocial 状态。
6. 清理临时 Token/脚本明文；如需按历史要求轮换测试 token。

## 9. 状态边界

本计划及其执行（若获授权）**不改变**：

- PD-01 的状态与裁决；E-002/E-003 证据充分性；Gate 0；T2b / T3–T7；缓存整体上线状态。
- 冻结文件（`architecture.md`、`requirements.md`、`decisions.md`、`decision-register.md`、`evidence.md`、runbook）与决策登记。

`check-decisions.sh PASS` 只表示登记校验通过，不代表实现或方案批准。

## 10. 后续（本计划通过之后）

1. 正式 E-003 取证准备：满足单次部署、单个 `run_id`、连续 24h、候选阈值（≥200 候选源站 200、≥50 唯一 host-path）。
2. 不同 `run_id` 独立评估，不合并/拼接以满足门槛；不同 commit/构建的快照须有明确兼容依据才可比较。
3. 取证结果另行审查，之后才讨论 PD-01 与 Gate 0。

## 11. 本轮不做

- 不构建镜像、不部署、不重启/重建任何容器、不改 Compose/Token。
- 不提交、不推送。
- 不修改冻结文件、决策登记或任何既有决策状态。

## 附录 A：Test Tunnel 构建与身份记录

> 本附录记录从已提交 commit 构建 Test Tunnel 镜像并核对镜像身份的精确步骤。
> 只是**执行依据**，不代表已获构建/部署授权；构建、部署须**分别授权**。

### A.1 构建前基线与工具链核对

```sh
cd /home/li/cloudflared-cache
git rev-parse HEAD                      # 期望 532333913a8c29a6811634cb4b821599b1d39a4f
git status --short                      # 期望仅无关文件与验证计划稿
cat upstream.lock                       # tag 2026.12.0 / commit 735442b… / go 1.27.4

# 用缓存工具链 + GOTOOLCHAIN=local，避免 verify.sh 的 GOSUMDB=off 触发工具链校验失败
PATH="/home/li/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/bin:$PATH" \
GOTOOLCHAIN=local GOSUMDB=off GOPROXY=https://proxy.golang.org,direct \
  ./scripts/verify.sh 2026.12.0        # 期望 verify OK (2026.12.0)
```

### A.2 构建二进制（输出到仓库根）

```sh
./scripts/assemble.sh 2026.12.0
git -C .build/2026.12.0 rev-parse HEAD        # 期望 735442ba3f83…

VERSION=2026.12.0
UP=$(git -C .build/2026.12.0 rev-parse --short=12 HEAD)
PJ=$(git rev-parse --short=12 HEAD)
BUILDTIME="$(date -u '+%Y-%m-%d-%H:%M UTC') cf.${UP} cache.test.${PJ}"

( cd .build/2026.12.0 && \
  PATH="/home/li/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/bin:$PATH" \
  GOTOOLCHAIN=local CGO_ENABLED=0 go build -trimpath -buildvcs=false \
    -ldflags "-s -w -X main.Version=${VERSION} -X \"main.BuildTime=${BUILDTIME}\" -X github.com/cloudflare/cloudflared/metrics.Runtime=virtual" \
    -o /home/li/cloudflared-cache/cloudflared-linux-amd64 ./cmd/cloudflared )
```

说明：`-buildvcs=false` 与 CI（`test-image.yml`）一致；Dockerfile 第 26 行 `COPY cloudflared-linux-amd64 /usr/local/bin/cloudflared` 要求二进制位于**仓库根**，故输出绝对路径。

### A.3 基础镜像 pull 与 digest 解析

```sh
docker pull cloudflare/cloudflared:2026.12.0
BASE=$(docker inspect --format '{{index .RepoDigests 0}}' cloudflare/cloudflared:2026.12.0)
echo "BASE=$BASE"
```

**停止条件：** `BASE` 必须非空**且**包含 `@sha256:`；否则停止，不构建镜像。

> Dockerfile 默认 pin `…2026.12.0@sha256:cfe98613…`，但以运行时解析的 `BASE` 为准（CI 实际行为）；记录实际使用的 digest。

### A.4 Docker 构建与镜像身份核对

```sh
# 在仓库根执行；.dockerignore 已将上下文限制为仅 cloudflared-linux-amd64
docker build --platform linux/amd64 \
  --build-arg CLOUDFLARED_IMAGE="$BASE" \
  --build-arg UPSTREAM_TAG=2026.12.0 \
  --build-arg UPSTREAM_SHA=735442ba3f83806cb7e9c350d94b1b3904de1638 \
  --build-arg PROJECT_SHA=532333913a8c29a6811634cb4b821599b1d39a4f \
  --build-arg PROJECT_SOURCE=https://github.com/aaro-n/cloudflared-cache \
  --build-arg VERSION=2026.12.0 \
  -t cloudflared-cache:local-532333913a8c .

# 身份核对必须以实际镜像内容为准（不能只记录传入参数）
docker image inspect --format '{{.Id}}' cloudflared-cache:local-532333913a8c
docker image inspect --format '{{index .Config.Labels "io.cloudflared-cache.project.revision"}}' cloudflared-cache:local-532333913a8c
docker image inspect --format '{{index .Config.Labels "io.cloudflared-cache.upstream.revision"}}' cloudflared-cache:local-532333913a8c
docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.version"}}' cloudflared-cache:local-532333913a8c
sha256sum /home/li/cloudflared-cache/cloudflared-linux-amd64
go version -m /home/li/cloudflared-cache/cloudflared-linux-amd64
docker run --rm --entrypoint /usr/local/bin/cloudflared cloudflared-cache:local-532333913a8c version
```

**通过条件（任一不符即停止，不部署）：**

- label `io.cloudflared-cache.project.revision` == `532333913a8c29a6811634cb4b821599b1d39a4f`；
- label `io.cloudflared-cache.upstream.revision` == `735442ba3f83806cb7e9c350d94b1b3904de1638`；
- label `org.opencontainers.image.version` == `2026.12.0`；
- 运行实例 `version` 输出含 `2026.12.0` 与 `cache.test.532333913a8c`。

### A.5 `build.revision="unknown"` 的原因与选项 1 身份追溯

原因：镜像二进制以 `-buildvcs=false`（`-trimpath`）构建，且构建目录 `.build/2026.12.0` 是 upstream 的 git worktree（其 VCS 提交为上游 `735442b`，非项目 commit）。因此 `debug.ReadBuildInfo()` 不含 `vcs.revision`，采样器快照得到：

```
build.version  = "(devel)"
build.revision = "unknown"
```

选项 1 不依赖 `build.revision`，改用**同一份身份记录**交叉锁定“commit → 二进制 → 镜像 → 运行实例 → 快照”。

**身份记录表（2026-12-10 构建后填写，四项缺一不可）**

| 项 | 值 |
| --- | --- |
| 项目 commit | `532333913a8c29a6811634cb4b821599b1d39a4f` |
| 二进制版本串 | `cloudflared version 2026.12.0 (built 2026-12-10-07:44 UTC cf.735442ba3f83 cache.test.532333913a8c)` |
| 二进制 SHA-256 | `6aee8a3ecb10e0e5d7982aa88679551facd6cf403f9c12c043c2f493c3fa4df9` |
| 基础镜像 digest | `cloudflare/cloudflared@sha256:cfe98613e211b393c5dd7dfd7adc4d302a16d87d7601b5f193edf343cc1e0254` |
| 镜像 ID（config digest） | `sha256:9ea9ab40d998ff566ce67832cb45d9445f4d3987ddaca8418287775e9252ab06` |
| 本地镜像 tag | `cloudflared-cache:local-532333913a8c`（仅本地，**无 registry digest**） |
| label `io.cloudflared-cache.project.revision` | `532333913a8c29a6811634cb4b821599b1d39a4f` |
| label `io.cloudflared-cache.upstream.revision` | `735442ba3f83806cb7e9c350d94b1b3904de1638` |
| label `org.opencontainers.image.version` | `2026.12.0` |
| 快照 `build.version` / `build.revision` | `(devel)` / `unknown`（`-buildvcs=false`，如实记录） |

**交叉核对结果（2026-12-10）：** 二进制 `version` 输出与运行实例 `version` 均为 `2026.12.0 (built 2026-12-10-07:44 UTC cf.735442ba3f83 cache.test.532333913a8c)`；三个 label 与项目 commit、上游 commit、版本逐一吻合；`go version -m` 确认为 `mod github.com/cloudflare/cloudflared (devel)` 且无 `vcs.revision`。

> 二进制 SHA-256、镜像 ID、基础镜像 digest、项目 commit 须记录在**同一份**验证记录中，方视为身份链闭合；缺一则不得据该镜像作正式证据。正式 E-003 前若需 `build.revision` 可信，须另行评估小改（ldflag 注入项目 SHA）并单独提交。

### A.6 临时二进制清理

```sh
rm -f /home/li/cloudflared-cache/cloudflared-linux-amd64
git status --short          # 确认仓库根无新增未跟踪的 cloudflared-linux-amd64
```

说明：该二进制未被 `.gitignore` 忽略，构建后会显示为 `??`，**不得提交**；构建完成后删除。其 SHA-256 已记入 A.5。

**执行结果（2026-12-10）：** 已删除；清理后 `git status --short` 无新增未跟踪的 `cloudflared-linux-amd64`。

### A.7 构建后暂停条件

**构建状态（2026-12-10）：通过。** A.1–A.6 已完成，A.4/A.5 身份核对一致；**等待 Test Tunnel 部署授权**（不自动部署）。

- 仅当 A.1–A.6 全部完成且 A.4/A.5 通过，方完成“构建”环节。
- **到此暂停**，不自动进入部署；部署 Test Tunnel 须**单独授权**。
- 部署引用与回滚使用 **image ID/digest**，不用可变 `:test`；只操作测试 Tunnel，不碰生产 Tunnel / GoToSocial。
- 本附录不改变 §9 的状态边界，也不构成 E-002/E-003 证据。

### A.8 遗留问题：快照 `build` 身份（未修复，记为待办）

**现状（2026-12-10 实测）：** 采样快照的 `build` 为
```
"build": { "version": "(devel)", "revision": "unknown" }
```

**原因：** 镜像二进制以 `-buildvcs=false` 构建，且构建目录 `.build/<tag>` 是 upstream 的 git worktree；`debug.ReadBuildInfo()` 因此没有 `vcs.revision`，`bi.Main.Version` 从源码构建为 `(devel)`。

**影响：**
- 功能验证可接受：身份仍可经「二进制版本串（含 `cache.test.<short_proj>`）+ 镜像 ID + `io.cloudflared-cache.project.revision` label」交叉核对（见 A.5）。
- **正式 E-003 证据不可接受**：`build.revision` 应可信；且「不同 commit 的快照不得仅凭 `schema_version`/`classifier_version` 相同就合并」需要明确的构建身份依据。

**拟议修复（选项 2：ldflag 注入构建身份；尚未实施）：**
1. `cache/sample_stats.go`：新增可被 `-X` 覆盖的 `buildVersion`/`buildRevision` 变量，`buildInfoNow()` 优先采用，否则回退 `ReadBuildInfo`，再否则 `unknown`。
2. `.github/workflows/test-image.yml`：构建二进制时追加
   `-X github.com/cloudflare/cloudflared/cache.buildVersion=$UPSTREAM_TAG`、
   `-X github.com/cloudflare/cloudflared/cache.buildRevision=$PROJECT_SHA`。
3. `cache/sample_stats_test.go`：TDD 覆盖「注入优先」与「空值回退」。

**预期结果：** 快照 `build = {"version":"2026.12.0","revision":"<项目完整 SHA>"}`，身份链「commit → 二进制 → 镜像 → 运行实例 → 快照」闭合。

**状态：未修复（deferred）。** 实施该修复需改代码 + 测试 + 提交 + push 重建镜像，再取快照验证；在此之前，Test Tunnel 功能验证以选项 1 的身份追溯方式为准，**正式取证前应先完成本项**。

> 本记录不改变任何决策/冻结文件；仅为待办登记。
