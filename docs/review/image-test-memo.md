# cloudflared-cache 测试镜像部署与实机验证操作说明

本说明用于在**独立测试环境**验证测试候选镜像，**不影响生产隧道或现有数据**。当前目标是实机验证缓存核心链路（MISS/HIT、变体、再验证/失效、并发、恢复、生命周期），不是发布 0.1.0，也不创建正式 Release。

- 测试候选上游（每次运行动态固定）：`test-image.yml` 每次运行以 `./scripts/detect-upstream.sh` 发现的最新 stable 为候选，并在该次运行内固定 tag、commit 与官方基础镜像 digest；不固定跟随某一版本。`upstream.lock` 当前记录维护基线 `2026.12.0` / `735442ba3f83806cb7e9c350d94b1b3904de1638`（仅作基线与 manifest `lock_sha256` 摘要记录，不决定构建版本、不阻止测试镜像跟随最新 stable）；2026-12-18 本地检测 latest 为 `2026.12.2` / `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df`（`changed=true`）。
- 测试镜像（已确认）：`ghcr.io/aaro-n/cloudflared-cache:test`（仅测试标签；不覆盖 `:latest` 或 `:v<upstream>-cache.<n>` 正式标签）。
- 正式镜像：`ghcr.io/aaro-n/cloudflared-cache:latest` 与 `:v<upstream>-cache.<n>`（本说明不涉及，不创建 Release）。
- 完整测试矩阵与验收基线以 `docs/testing.md`、`docs/requirements.md`、`docs/feature-status.md` 为准；本说明只做部署与实机操作编排，不维护第二份测试规范。
- 当前实现（D58）：缓存启用时默认输出诊断响应头 `X-Cloudflared-Cache: HIT|MISS|BYPASS`，可用 `TUNNEL_CACHE_STATUS_HEADER=false` 仅关闭该头而不关闭缓存；旧 `X-Cache`/`x_cache_header`（T10）仍 `Abandoned`，不得作为判定依据。日志事件名与字段以当前实现实际输出为准（见 §7.6/§8）；默认 `info` 会过滤请求级 `DEBUG`，排查使用 `--loglevel debug`。

## 1. 配置分类：先区分“候选”与“待核实”

以下参数仅为**候选配置**，部署前必须在测试 VPS 实际核对；带「维护者」标记的项需维护者确认或填写。

| 参数 | 候选值 | 状态与要求 |
| --- | --- | --- |
| 测试镜像 | `ghcr.io/aaro-n/cloudflared-cache:test` | 已确认；部署时按 digest 拉取（见 §4） |
| 容器名 | `cloudflared_tunnel_test` | 候选；与现有生产容器名不冲突即可 |
| compose 项目名 | `-p gts-test` | 候选；仅用于隔离测试容器 |
| 测试 Tunnel | `cloudflared_tunnel_test` | **维护者确认**：在 Cloudflare Zero Trust 中确认实际名称并填写 token |
| 测试域名 | `test.8w.ee` | **维护者确认**：以实际已配置的 Public Hostname 为准 |
| Docker 网络 | 不预设名称 | **VPS 部署前核实**：用 `docker network ls` 及现有 compose 文件确认实际网络名；不得凭历史记忆假定网络仍存在 |
| 缓存目录 | `/var/cache/cloudflared/v1` | 候选；**VPS 部署前核实**目录存在、权限、挂载与磁盘余量，确保与生产缓存目录隔离 |
| 上游/后端地址 | 现有 GoToSocial 服务 | 以 VPS 实际 compose 服务名/端口为准 |

原则：**只新增一个测试 connector 容器**；不修改、不重启 GoToSocial 容器；不改动生产 tunnel、生产容器或生产缓存目录。

## 2. 部署前检查（在测试 VPS 上执行）

```sh
uname -m                                   # 应为 x86_64（镜像仅 linux/amd64）
docker network ls                          # 确认实际网络名，不使用猜测值
docker ps -a                               # 确认生产容器名与测试容器名不冲突
docker compose ls                          # 确认现有 compose 项目
ls -ld /var/cache/cloudflared /var/cache/cloudflared/v1 2>/dev/null || true
```

- 测试容器需要出网：TCP 443、UDP 7844、DNS；不需要入站端口。
- GHCR 包公开时可匿名 `docker pull`；如改为私有需先登录。
- 检查现有 compose 文件与网络定义，把 §5 示例中的网络名替换为**实际核实值**。
- 若 `/var/cache/cloudflared/v1` 不存在或权限不符，先由维护者确认路径与挂载方式再启动。

## 3. 本机构建与工具链要求（仅记录约束，不在步骤中自动执行）

- 先运行 `./scripts/detect-upstream.sh` 确定本次最新 stable 的 `tag`/`commit`，并在整次构建中固定这两个值；不要手工改成其他版本。
- 测试镜像必须来自干净、可追溯的 Git 候选提交；用 `EXPECTED_UPSTREAM_COMMIT=<检测到的 commit> REQUIRE_EXPECTED_UPSTREAM_COMMIT=1 ./scripts/assemble.sh <检测到的 tag>` 组装到 `.build/<tag>`，再执行 `verify.sh <tag>` 等校验。
- 工具链版本以组装后的 `.build/<tag>/go.mod` 的 `go` 指令为准，不在文档或 workflow 中写死。例如 `2026.12.2` 要求 Go `1.27.5`（`2026.12.0` 为 `1.27.4`）；`test-image.yml` 在组装后解析该版本，传给 `actions/setup-go`，并以 `-expect-go-version go<版本>` 传给 `buildmanifest`。
- `Dockerfile` 已移除 `CLOUDFLARED_IMAGE` 默认值，必须显式提供符合契约的 `repo@sha256:<64 位 hex>`。使用共享命令解析并校验官方基础镜像（仅接受 `linux/amd64`、官方仓库唯一 RepoDigest、digest 引用与 tag 拉取结果一致）：
  `./scripts/image-identity.sh resolve-base-image --tag <检测到的 tag>`
  将其输出的 `CLOUDFLARED_IMAGE=...` 作为 build-arg；manifest 的 `base_image`、Dockerfile build-arg 与镜像 labels 必须使用同一 digest。
- `scripts/buildmanifest` 要求实际 `GOVERSION` 与 `-expect-go-version` 一致（CI 传入由组装 `go.mod` 解析的版本）且 `GOTOOLCHAIN=local`。因此必须**实际安装并使用该精确 Go 版本（`2026.12.2` 为 Go 1.27.5）并通过 `PATH` 调用它**；不能用 `GOTOOLCHAIN=go1.27.5` 代替 `GOTOOLCHAIN=local`（两者语义不同）。
- 本地普通测试可使用 `GOTOOLCHAIN=go1.27.5`（按目标上游版本选择）等记录，但生成/校验 build manifest 与镜像身份时须满足上述 `GOTOOLCHAIN=local` 要求。
- 构建身份、镜像身份记录、bundle 与发布脚本的输入输出契约见 `scripts/README.md`、`docs/acceptance/ACC-2B-acceptance.md`、`docs/acceptance/ACC-2B-3-acceptance.md`；不得另造第二套身份校验流程。
- 推送与镜像身份记录需维护者单独授权；本说明不授权推送或创建 Release。

### 3.1 触发 `test-image.yml` 前的上游身份确认（必须）

`.github/workflows/test-image.yml` 会跟随上游最新 stable，但每次运行内部只固定一次版本快照并串行推送 `:test`。触发前先执行：

```sh
./scripts/detect-upstream.sh
```

记录实际输出的 `tag=`、`commit=` 与 `changed=`（`changed` 仅表示与 `upstream.lock` 基线不同，不阻止按最新 stable 构建）：

```text
tag=<最新 stable，例如 2026.12.2>
commit=<该 tag 解析出的 commit>
changed=<true 或 false; 仅信息>
```

- **版本固定**：workflow 在一次运行中只解析一次 `tag`/`commit`，以 `EXPECTED_UPSTREAM_COMMIT` + `REQUIRE_EXPECTED_UPSTREAM_COMMIT=1` 传给 assemble，并在组装后核对实际 HEAD 与检测 commit 一致；不得中途改换上游版本。
- **基础镜像固定**：workflow 调用 `scripts/image-identity.sh resolve-base-image --tag "$UPSTREAM_TAG"`，要求官方 `cloudflare/cloudflared` 镜像为 `linux/amd64`、存在唯一 `cloudflare/cloudflared@sha256:<64 hex>` RepoDigest，且该 digest 引用与拉取的 tag 镜像一致；缺失/格式错误/平台不符/摘要不一致均使构建失败。
- **工具链固定**：workflow 先按本次 tag/commit 组装快照，再从 `.build/<tag>/go.mod` 解析精确 `go` 指令（`2026.12.2` 为 `1.27.5`），传给 `actions/setup-go` 与 `buildmanifest -expect-go-version`；解析失败、缺失或版本不符均使构建失败。
- **失败不覆盖 `:test`**：补丁无法应用、测试失败、基础镜像身份不匹配、manifest/镜像校验失败都在 publish 前失败，不会覆盖上一次成功的 `:test`。
- **并发与旧版本保护**：publish job 使用 `ghcr-test-push` 并发组串行执行；推送前再次运行 `detect-upstream.sh` 核对最新 stable 的 tag/commit 是否仍等于本次构建值，并核对 `origin/main` 是否仍等于项目 commit；任一不符即跳过推送，因此旧版本/旧 commit 不会在新版本之后覆盖 `:test`。
- **部署前再次核对**：无论 `:test` 由哪条路径产生，部署前都必须从镜像身份记录/digest 中核对 upstream tag/commit 与本次预期候选一致；不要假定固定为 `2026.12.0`。

## 4. 拉取测试镜像并固定身份

```sh
docker pull ghcr.io/aaro-n/cloudflared-cache:test
```

复测与留证推荐固定到具体 digest（以实际推送后记录的 digest 为准，此处不预设）：

```sh
# 模板：不能原样执行；将 REPLACE_WITH_ACTUAL_DIGEST 替换为实际 64 位 hex digest 后再运行
IMAGE_DIGEST='sha256:REPLACE_WITH_ACTUAL_DIGEST'
docker pull "ghcr.io/aaro-n/cloudflared-cache@${IMAGE_DIGEST}"
```

占位符本身不是有效 digest，原样执行 `docker pull` 会失败；不要把它当作可直接执行的命令。

把 compose 中的 `image` 改为该 digest 引用，并在证据中记录：镜像 digest、来源 Git revision、`build-manifest` 摘要/二进制摘要（如测试候选身份记录已生成）、部署时间。

## 5. 测试 compose 示例（网络名与路径须先核实）

放在与主 compose 同目录，复用**实际核实后的**网络，不启动或修改 GoToSocial：

```yaml
services:
  tunnel-test:
    image: ghcr.io/aaro-n/cloudflared-cache@sha256:REPLACE_WITH_ACTUAL_DIGEST   # 模板：替换为实际 digest；:test 不推荐用于留证
    platform: linux/amd64
    container_name: cloudflared_tunnel_test
    restart: "no"                     # 测试期不要无限重启，避免掩盖启动失败
    command: tunnel --no-autoupdate --loglevel debug run --token ${TEST_TUNNEL_TOKEN}
    volumes:
      - /var/cache/cloudflared/v1:/var/cache/cloudflared/v1
    networks:
      - gts-net
    environment:
      - TUNNEL_CACHE_ENABLED=true
      - TUNNEL_CACHE_DISK_PATH=/var/cache/cloudflared/v1
      - TUNNEL_CACHE_HOSTS=test.8w.ee
      - TUNNEL_CACHE_PATH_PREFIXES=/assets/,/fileserver/

networks:
  gts-net:
    external: true
    name: REPLACE_WITH_ACTUAL_NETWORK_NAME   # 模板：替换为 VPS 上实际核实的外部网络名
```

说明：

- `gts-net` 只是 Compose 内部网络键；真正的外部网络名称由 compose 中的 `name:` 指定，必须先在 VPS 上核实，不能凭历史记忆填写。
- token 通过环境变量 `TEST_TUNNEL_TOKEN` 传入，不写入仓库；`IMAGE_DIGEST` 中的 `REPLACE_WITH_ACTUAL_DIGEST`、`name:` 中的 `REPLACE_WITH_ACTUAL_NETWORK_NAME` 由维护者部署前替换/确认。
- `--loglevel debug` 仅用于排查；稳定复测时按需调整，避免日志过大。
- 缓存目录必须与生产缓存目录隔离（候选 `/var/cache/cloudflared/v1`）；未确认挂载与权限前不要启动。
- 如使用规则文件或独立 YAML，按 `docs/config-reference.md` 配置 `TUNNEL_CACHE_RULES_FILE` / `CLOUDFLARED_CACHE_CONFIG`，避免与简单模式变量混用（CFG-004 会按 D55 禁用 Cache 并 Warn）。

## 6. 启动与查看

> 本节命令包含 Bash 的 `read -rsp`，须在 Bash 中执行，不要用 `sh` / POSIX shell 直接运行。

```bash
docker network ls
NETWORK_NAME="REPLACE_WITH_ACTUAL_NETWORK_NAME"   # 模板：替换为实际外部网络名；占位值不能原样用于 inspect
docker network inspect "$NETWORK_NAME"

read -rsp "Test Tunnel token: " TEST_TUNNEL_TOKEN
echo
export TEST_TUNNEL_TOKEN

docker compose -p gts-test -f docker-compose.test.yml up -d
docker compose -p gts-test -f docker-compose.test.yml logs -f tunnel-test
```

- 不要用 `grep` 过滤候选名称（如 `gts-net`）来判定网络是否存在：真实外部网络名不一定是内部键名；先 `docker network ls` 查看，再用实际名称 `docker network inspect`。
- `read -rsp` 不在终端回显 token；占位字符串未替换前不要执行 `docker network inspect`。
- 必须用 `-p gts-test` 保持独立项目名；**绝对不要加 `--remove-orphans`**，避免误删生产容器。

## 7. 实机验证项

判定以**实际结构化日志输出**与**源站请求计数/响应差异**为准；不要依赖未核实字段或未实现响应头。每项记录：时间、命令、观察结果、相关日志片段（脱敏）。

### 7.1 基本运行与关闭缓存

- 先用 `TUNNEL_CACHE_ENABLED=false` 启动，确认连接建立、请求透传行为与原有 cloudflared 一致（不添加缓存诊断头，不改变源站头）。
- 启用缓存时确认启动日志含 `event=cache_store_ready`（无路径），关闭时含 `event=cache_close` 及结果摘要。
- 确认版本/架构上报与测试候选一致（以实际输出为准）。

### 7.2 MISS / HIT

- 首次请求同一 URL：响应头应为 `X-Cloudflared-Cache: MISS` 并回源；确认缓存写入日志与缓存目录出现对象文件。请求需带单一、非空、可解析的 `Accept-Encoding`（例如 `identity`），且源站响应不得带 `Content-Encoding`（PD-02 方案 A）；不满足时旁路/不写入属于预期。
- 再次请求：响应头应为 `X-Cloudflared-Cache: HIT` 且不产生源站请求（用源站访问日志或计数器确认）；响应内容与源站一致。
- 关闭诊断头验证：设置 `TUNNEL_CACHE_STATUS_HEADER=false` 重启后，响应不再输出 `X-Cloudflared-Cache`（源站同名伪造头也应被清理），但同一资源仍 HIT 且源站不增加；旧 `TUNNEL_CACHE_X_CACHE_HEADER=false` 不影响新头。
- 清理方式：用测试容器重启/删除缓存目录前先确认不影响生产；不要手改生产缓存目录。

### 7.3 缓存变体（`Accept-Encoding`）

- 对同一 URL 发送不同 `Accept-Encoding`（如 `gzip`、`br`、缺省），确认变体身份区分、互不串用；以日志与响应编码为准（缺省/空/非法 AE 应为 `BYPASS`；响应含 `Content-Encoding` 不存储）。

### 7.4 再验证与失效

- 等待或配置较短 TTL 使对象过期，观察条件再验证（304/200）与结果更新：内部 304 使用本地旧 Body 返回应为 `HIT`，源站 200 替换响应为 `MISS`。
- 验证源站返回 404/410 与 5xx 时的行为符合 `docs/requirements.md` 与 T7 契约（以实际日志和响应为准）。
- 源站内容变化后，确认旧对象被替换或失效，不再返回陈旧内容。

### 7.5 并发

- 对同一资源并发发起多个 MISS 请求：确认只回源一次（singleflight），其余请求等待并得到有效响应。
- 对同一资源并发混合 HIT/再验证请求：确认无错误响应、无资源泄漏迹象。

### 7.6 异常与恢复

- 缓存目录损坏（测试目录内制造非法/截断对象）：确认识别损坏、安全失效并回源（日志 `event=cache_object_corrupt`，WARN）。
- 磁盘空间受限（在测试环境可控范围内制造 ENOSPC/EDQUOT 类条件，若不宜在 VPS 执行则记录未执行）：确认缓存停止新写入并记录 `event=cache_storage_state` WARN（`state=read_only`，静态 `reason`），Tunnel 转发不受影响；空间恢复后按生产路径自动恢复写入（INFO `state=writable`）。
- 删除失败/清理失败场景：确认后续生产路径会重试，不永久占用容量。
- 日志排查（`--loglevel debug`）：未命中/旁路看 `event=cache_request` 的 `result` 与静态 `reason`；未写入看 `event=cache_response_not_stored`（如 `no_store`、`content_encoding_present`）或 `event=cache_write`（`committed`/`aborted`/`capacity_rejected`/`write_failed` 及静态 reason）；再验证看 `event=cache_revalidate`（`result`/`reason`）。默认 `info` 会过滤这些 DEBUG 事件，属于预期。
- 配置错误：
  - **Cache 专属配置非法**（如 `TUNNEL_CACHE_RULES={"x":1}` 非数组、未知字段、来源冲突）：按 D55 应为禁用 Cache + Warn，**Tunnel 继续运行**；以实际日志为准，不要求退出。
  - **Cloudflared 自身配置错误**（主配置非法 YAML、顶层重复 `cache:` 等）：保持 cloudflared 原有 fail-fast 契约，进程非零退出、不进入启动流程；连同退出码与错误输出一起记录。

### 7.7 生命周期

- 重启测试容器：确认重新打开缓存目录、恢复可用，不破坏已有生产数据。
- 优雅关闭：确认关闭路径完成（含 sampler 停止与关闭超时语义），以实际日志与退出码为准。
- 读者尚未释放时的清理/关闭：在受控测试中观察不提前删除仍在读取的 Body。

## 8. 证据收集与失败处理

每次实机验证保存：

- 候选身份：Git revision、`build-manifest` 摘要、二进制 SHA256（如有）、镜像 digest、镜像身份记录/bundle（如已生成）。
- 部署环境：VPS 上实际核实的网络名、容器名、compose 项目名、缓存目录路径、Docker 版本。
- 命令与结果：命令原文、时间、退出码、关键响应/响应头、源站请求计数。
- 日志：相关结构化日志片段（含响应头实际值、关键事件名/静态 reason，如有 `cache_store_ready`/`cache_close`/`cache_storage_state`/`cache_revalidate`/`cache_write`）；**禁止收集 Body、Cookie、Authorization、Signature、完整 query、token 或源站内部路径**。
- 失败处理：`restart: "no"` 下保留失败容器现场（`docker inspect`、`logs`），归类为代码缺陷 / 环境配置 / 证据不足，再决定是否修复或重试；不得把未执行项写成通过。

## 9. 清理与回滚

只清理测试容器，不影响生产：

```sh
docker compose -p gts-test -f docker-compose.test.yml down
```

需要重测时，维护者确认配置后重新拉起：

```sh
docker compose -p gts-test -f docker-compose.test.yml up -d
```

生产 `cloudflare_tunnel` / `gotosocial` 全程不受影响；本说明未改动生产文件。

## 10. 边界说明

- 本说明只覆盖测试镜像在隔离测试环境的部署与验证编排；完整测试矩阵以 `docs/testing.md` 为准，功能状态以 `docs/feature-status.md` 为准。
- 不修改任何决策登记状态；PD-02/PD-04 的 `evidence_status=needed` 历史事实保留，E-002/E-003 采样不在 0.1.0 范围且非交付阻断。
- 不创建 0.1.0 Release，不移动正式 tag，不覆盖生产部署。
