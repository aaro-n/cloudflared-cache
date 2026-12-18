# M0-DEC-1 配置与 T7 依赖决策冻结

> **2026-12-17 范围收敛：** 本文保留为历史决策冻结记录。后续状态：E-002/E-003 外部采样执行不再属于 0.1.0 范围，且不作为 0.1.0 交付阻断；PD-02/PD-04 仍 `Accepted + evidence_status=needed`（缺失证据未取得，不得声称已取得，保守行为不变）；T8/T9/T10/T14、ACC-2B-4、ACC-2C/ACC-2D、SBOM/cosign/SLSA、多架构等产品功能已 `Abandoned`；真实 CI/GHCR/Release 验证、漏洞扫描、T11/T13 等验收/质量门禁为 `Pending`（未执行，不标 Abandoned）。0.1.0 准入仍为 `Blocked`；当前功能状态见 [`docs/feature-status.md`](../feature-status.md)。

- 日期：2026-12-15
- 状态：维护者裁决已入库（文档冻结）；**不改生产代码、测试、补丁、`.build/`、脚本或 `requirements.md`**
- 范围：冻结 M0 配置契约与 T7 前置 HTTP 语义；不授权 T7 编码
- 相关 ADR：D57（`docs/decisions.md`）
- 相关登记：`docs/review/decision-register.md`、`docs/review/pending-decisions.md`、`docs/review/requirement-changes.md`

## 1. 决策表

| 决策编号 | 当前状态 | 已有实现行为 | M0 采用行为 | 是否修改生产代码 | T7 测试编号/说明 | 是否 M0 发布门槛 |
| --- | --- | --- | --- | --- | --- | --- |
| MAX_STALE / D55 / PD-07 | Accepted（方案 A，2026-12-15） | `FromEnvLayer` 将显式设置 `TUNNEL_CACHE_MAX_STALE` 标记为 `MaxStaleSet=true`；`ExplicitUnsupported` 只要看到该标记即返回 `config_unsupported`，即使值为 `0`；当前无 stale 运行时消费点 | 保留 D55/PD-07 与 `ExplicitUnsupported` 不动；M0 试点配置**不显式设置** `TUNNEL_CACHE_MAX_STALE`；文档明确默认 `30m` 不等于 stale serving 已启用或已实现 | 否 | 不涉及；M0 不交付 stale（T8） | 是（M0 配置不得显式设置该变量） |
| M0 / 0.1.0 范围 | 既有裁决沿用（不重新开放二选一） | 0.1.0 为受控试点；完整 v1 功能（stale、PROBE、Admin、完整 metrics、后台刷新等）未交付 | 0.1.0 = M0 受控试点，不是完整 v1；必须标明 Experimental/Pilot；M0 通过不等于公开发布许可；采用 M0 专用验收门禁 | 否 | T7 属 M0 范围；其余见本文件 §3 | 是 |
| PD-02 内容编码 | Accepted（方案 A，2026-12-15）；`evidence_status=needed`（已接受证据缺口） | `response_admission.go`、`response_snapshot.go` 对任何 `Content-Encoding`（含 `identity`、`gzip`、多值、空值）均判定 `undecidable`/旁路；`store_schema.go` 有 `content_encoding` 但无显式 `representation` 字段 | 仅存储无 `Content-Encoding` 的响应；任何 CE 继续 `undecidable`/旁路；gzip 支持延后，需先解决 D42b 的 `representation`/schema 缺口 | 否 | 与 T7 无关；不得把 AE variant 支持与 CE 响应存储支持混为一谈 | 是（M0 只验证无 CE 路径） |
| PD-04 304 `Set-Cookie` | Accepted（2026-12-15）；`evidence_status=needed`（已接受证据缺口） | 当前无 T7 再验证代码 | `Set-Cookie` 永不写入共享对象元数据；内部源站 304 不直接返回客户端，客户端最终收到缓存对象对应的正常响应；源站 304 的 `Set-Cookie` 仅允许附加到本次触发验证客户端的最终响应（经 hop-by-hop 过滤），不得在后续 HIT 重现；属项目行为契约，不宣称 RFC 9111 强制要求 | 是（T7 实现，另行授权） | T7 需覆盖 `TC-C4-304-06`、`TC-D4-REVAL-05` | 是 |
| PD-05 请求 `no-store` | Accepted（2026-12-15） | `cache/policy.go` 已实现请求 `no-store` 读写旁路；非法请求 Cache-Control 保守旁路 | 正式接受现有读写旁路；读旁路为项目策略，不表述为 RFC MUST | 否 | 不涉及 | 是（行为需在 M0 验证中确认不回退） |
| PD-12 qualified `private` | Accepted（2026-12-15） | 当前保守实现：任何 `private`（含 `private="f"` 等 qualified 形式）整条不存 | 正式接受现有保守行为；不做字段级剥离 | 否 | 不涉及 | 是（行为需在 M0 验证中确认不回退） |
| PD-14 客户端条件请求 | Accepted（2026-12-15） | `cache/hit.go` 已实现客户端条件请求整体旁路；缓存自发验证独立处理 | 正式接受客户端条件请求全旁路；缓存自发再验证独立处理 | 否 | T7 缓存自发验证不得依赖客户端条件头 | 是 |
| PD-17 非法 Date | Accepted（2026-12-15，项目保守选择） | 缺失 Date 用接收时间参与 freshness/Age 计算；空、非法、多个 Date 判定 `undecidable` 旁路；不自动生成 Date 响应头 | 保留现有 fail-closed；暂不自动补 Date 响应头；不把该行为写成“符合 RFC 9111”的结论；对外声称 RFC 合规前需核对 RFC 9111 文本 | 否 | T7 需分别覆盖缺失、空、非法、多个 Date | 是（保守行为不得回退） |
| PD-19 404/410 负缓存 | Accepted（方案 A，2026-12-15） | 当前无 T7 再验证失效代码；D9 的“连续 2 次确认”属可选探测子系统（后续） | 重新验证收到 404/410 时立即逻辑注销旧对象（退出可服务集合），不做负缓存，不采用 D9 两次确认；RCP-05 保持 `draft`，`requirements.md` 本轮不修改 | 是（T7 实现，另行授权） | T7 需覆盖 404/410 注销旧对象且不回放 | 是 |
| U-06 / U-12 Vary 变化 | Accepted（M0 采用项目支持范围限制，2026-12-15） | 当前无 T7 再验证代码 | 304 新增非 AE 的 `Vary` 时，旧对象退出可服务集合；不创建新 variant；不立即删除 Body | 是（T7 实现，另行授权） | T7 需覆盖 Vary 变化后的旧对象退出与服务集合行为 | 是 |
| 304 合并后重新准入 | Accepted（T7 强制不变量，2026-12-15） | 当前无 T7 实现 | 304 合并后的对象必须重新经过与新存储对象一致的响应准入、完整性和 freshness 检查；不能只合并少量头直接更新 metadata | 是（T7 实现，另行授权） | 见本文件 §2 检查项 | 是 |

## 2. 304 合并后的强制不变量

304 合并后的对象必须重新经过与新存储对象一致的响应准入与完整性检查，至少核对：

- `Cache-Control` 是否仍允许存储；
- `Vary` 是否仍在 AE-only 支持范围内（非 AE 变化按 U-06/U-12 处理）；
- `Set-Cookie` 是否按 PD-04 正确处理（不持久化；内部源站 304 不直接返回客户端；仅当前触发验证客户端的最终响应可见，后续 HIT 不得重现）；
- `Content-Encoding` 与原 Body 表示是否一致（按 PD-02 A 只允许无 CE）；
- `Content-Length` 是否与原 Body 语义一致；
- validator（ETag/Last-Modified）是否仍属于当前 variant；
- `Age`、`Date`、`Expires` 是否按统一的 freshness 计算规则更新。

T7 还需冻结并测试：条件请求构造、304 合并、200 重新准入替换、失败（5xx）保留旧对象、404/410 逻辑注销、Vary 变化、validator 隔离与 generation 并发保护。

## 3. M0 配置变量注意清单

M0 试点配置**不得显式设置**以下变量（按 D55 / PD-07，显式设置即触发 `config_unsupported`）：

- `TUNNEL_CACHE_MAX_STALE`
- `TUNNEL_CACHE_MEMORY_INDEX_BUDGET`
- `TUNNEL_CACHE_PROBE_ENABLED=true`
- `TUNNEL_CACHE_ADMIN_ENABLED=true`
- `TUNNEL_CACHE_METRICS=true`
- `TUNNEL_CACHE_X_CACHE_HEADER=true`
- `TUNNEL_CACHE_SERVE_STALE_ON_ERROR=true`
- `TUNNEL_CACHE_ALLOW_STALE_ON_500=true`
- 非空 `TUNNEL_CACHE_CLOUDFLARE_TTL`

规则级：不要设置 `allow_cookie_public=true`、`assume_public_media=true`、`anonymous_only=false`。

允许的 M0 显式配置：

- 显式 `false` 的布尔项当前不触发 unsupported（如 `SERVE_STALE_ON_ERROR=false`、`ALLOW_STALE_ON_500=false`、`PROBE_ENABLED=false`、`ADMIN_ENABLED=false`、`METRICS=false`、`X_CACHE_HEADER=false`、`IGNORE_NO_CACHE=false`）。
- `TUNNEL_CACHE_DEFAULT_GRACE=0`、`TUNNEL_CACHE_GRACE=0`。

说明：`MaxStale` 的默认值 `30m` 不表示 stale serving 已启用或已实现；当前没有 stale 运行时消费点。

## 4. 与既有决策和证据的关系

- 不修改已 Accepted 的 D1–D56 原文；新裁决集中记录在 D57。
- 不修改 D55 Best-Effort 降级与 `ExplicitUnsupported` 行为。
- D42b 的 `representation`/schema 缺口仍未解决；当前 metadata 有 `metadata_format`/`content_encoding`，但无显式 `representation` 字段；gzip 支持因此延后。
- E-002 / E-003 仍为 `planned`；不得宣称真实启动链路或采样证据已完成。PD-02（E-003 CE 采样）与 PD-04（GTS 304 采样）的 `evidence_status` 保持 `needed`，通过登记册 `evidence_gap_acceptance` 记录接受证据缺口；不把 Accepted 解释为证据充分。
- RCP-05 保持 `draft`；`requirements.md`、`CACHE-005`、`config-reference.md` 本轮未修改；需求文字修订留待独立 RCP 审查。历史记录中的“已选方向/选定 Deferred”仅表示行为方向选择，不表示需求文本已获批准。

## 5. 边界与未授权事项

- 本轮仅冻结决策与文档，**未修改** `requirements.md`、`cache/`、`patches/`、`.build/`、`scripts/` 或任何测试文件。
- **T7 实现与测试另行授权**，本轮不授权 T7 编码。
- 其他开放决策（PD-06B、PD-08、PD-09、PD-11、PD-13、PD-20）仍保持原状态，不在本轮裁决。
- 完整 v1 功能（T8 stale、T9 PROBE、T10 Admin/指标、T14、后台更新/use_stale 等）不属于 M0，不因 M0 试点通过而自动交付。
