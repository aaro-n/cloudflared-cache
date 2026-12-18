# E-002 / E-003 采样运行手册（PD-01 路径一）

> **执行状态：不在 0.1.0 工作范围（非产品功能、非交付阻断）。** 本运行手册不再用于任何部署或采样；文档保留为历史记录。缺失证据未取得，不得声称已取得；见 [`docs/feature-status.md`](../feature-status.md)。

- 日期：2026-12-09
- 性质：运行手册。不是证据结论，不是 PD-01 裁决，不改变任何登记状态。
- 依据：`e002-e003-sampling-plan.md`、`e002-e003-sampler-design.md`、`decision-management.md`。
- 当前状态：E-002 `planned`、E-003 `planned`、PD-01 `proposed / needed / n/a`、Gate 0 未关闭、T2b `not-started`。

## 1. 状态模型（先区分三个概念）

采样窗口的运行不能与证据充分、决策批准混为一谈。项目中存在三个正交概念：

| 概念 | 字段 | 取值 |
| --- | --- | --- |
| 证据记录自身状态 | evidence 记录的 `status` | `planned` / `running` / `completed` / `invalid` |
| 决策的证据轴 | `evidence_status` | `not-required` / `needed` / `in-progress` / `sufficient` / `n/a` |
| 决策状态轴 | `decision_status` | `draft` / `proposed` / `pending-evidence` / `accepted` / `rejected` / `deferred` / `superseded` / `n/a`（冻结枚举，见 `decision-management.md` §4.1） |

关键约束：

- `completed` 只属于 evidence 记录的 `status`，**不是** `evidence_status` 的取值。
- 采样窗口结束只表示“执行完成/结束”，应记录 evidence 记录 `status`；它**不等于** `evidence_status: sufficient`。
- `sufficient` 只能在实际分析确认证据足以支撑判断、且关键缺口已排除后设置。
- 采样完成 ≠ 证据充分 ≠ PD-01 `accepted`；PD-01 批准由维护者单独完成。
- `pending-evidence` 是冻结枚举中的合法值（历史示例：PD-15 曾使用；当前无 PD 使用），属于 `decision_status` 轴，不是 `evidence_status` 轴。PD-01 当前为 `proposed`，本采样不改变其 `decision_status`。

## 2. 启动前提

必须满足“Engine 被创建”但“全局缓存关闭”：

| 项 | 要求 | 原因 |
| --- | --- | --- |
| `TUNNEL_CACHE_ENABLED` | 不设置（存在 payload source 时显式设为 `false` 也可） | 单独的 `ENABLED=false` 不构成 payload source，不请求加载也不创建 Engine；与 `TUNNEL_CACHE_RULES_FILE` 等 payload source 共存时仍请求加载，但最终配置保持 `disabled` |
| 规则来源 | 只设置 `TUNNEL_CACHE_RULES_FILE` 一个来源 | 存在 payload source，`Requested()` 为 true；`cfg.Enabled` 保持默认 `false`；Engine 创建但缓存未启用，采样器可挂载 |
| `TUNNEL_CACHE_RULES` / `CLOUDFLARED_CACHE_CONFIG` | 不设置 | 多个来源会 `CFG-004`，按 D55 禁用 Cache + Warn |
| 简单规则变量（`TUNNEL_CACHE_HOSTS` 等） | 不设置 | 与 `TUNNEL_CACHE_RULES` 冲突会按 D55 禁用 Cache + Warn |
| `TUNNEL_CACHE_SAMPLE` | `both` | 同时采 E-002 与 E-003 |
| `TUNNEL_CACHE_SAMPLE_OUT` | 可写目录下的文件路径 | 为空则只打日志、不落盘，不能作为证据 |
| `TUNNEL_CACHE_SAMPLE_INTERVAL` | `1m` 到 `1h`，建议 `5m` | 越界会禁用采样 |

说明：规则文件方式避免 systemd 对内联 JSON 双引号的解析风险，优于 `TUNNEL_CACHE_RULES` 内联。Engine 创建只表示配置已请求且透传 Engine 存在，不等于 Store 已打开或缓存已经服务请求；payload source 存在也不等于缓存已启用。

## 3. 规则文件

`/etc/cloudflared/cache-rules.json`（建议 `0640`，属主可读）：

```json
[
  {"name":"sample-assets","path_prefix":"/assets/"},
  {"name":"sample-files","path_prefix":"/fileserver/"}
]
```

字段说明：`path_prefix`（或 `path_prefixes` / `paths`）至少提供一个；`name` 非空。规则级 `enabled` 默认 true，但全局 `cfg.Enabled=false`，因此引擎仍为透传，采样器可挂载。

## 4. 启动前检查（以服务用户身份）

规则文件与快照目录都必须由服务用户可访问；快照采用“临时文件 + rename”的原子写入，因此目录必须允许创建和 rename，而不只是文件可写。

```sh
sudo -u cloudflared sh -c '
  test -r /etc/cloudflared/cache-rules.json &&
  test -d /var/lib/cloudflared &&
  test -w /var/lib/cloudflared &&
  f=$(mktemp /var/lib/cloudflared/.sample-probe.XXXXXX) &&
  chmod 600 "$f" &&
  mv "$f" /var/lib/cloudflared/.sample-probe.ok &&
  rm -f /var/lib/cloudflared/.sample-probe.ok &&
  echo PERMISSIONS_OK
'
```

若失败，先修正权限，不要启动。

## 5. 启动配置

systemd drop-in（值内无引号）：

```ini
[Service]
Environment=TUNNEL_CACHE_RULES_FILE=/etc/cloudflared/cache-rules.json
Environment=TUNNEL_CACHE_SAMPLE=both
Environment=TUNNEL_CACHE_SAMPLE_OUT=/var/lib/cloudflared/pd01-sample.json
Environment=TUNNEL_CACHE_SAMPLE_INTERVAL=5m
```

Docker：

```sh
-v /etc/cloudflared/cache-rules.json:/etc/cloudflared/cache-rules.json:ro \
-e TUNNEL_CACHE_RULES_FILE=/etc/cloudflared/cache-rules.json \
-e TUNNEL_CACHE_SAMPLE=both \
-e TUNNEL_CACHE_SAMPLE_OUT=/var/lib/cloudflared/pd01-sample.json \
-e TUNNEL_CACHE_SAMPLE_INTERVAL=5m
```

## 6. 配置生效

修改 drop-in 后必须重新加载并重启，不能只看文件内容就认为已生效：

```sh
systemctl daemon-reload
systemctl restart cloudflared
```

## 7. 生效后核对

### 7.1 只检查采样相关变量（避免输出完整服务环境）

```sh
systemctl show cloudflared -p Environment --value |
  tr ' ' '\n' |
  grep '^TUNNEL_CACHE_'
```

```sh
PID="$(systemctl show cloudflared -p MainPID --value)"
tr '\0' '\n' < "/proc/$PID/environ" |
  grep '^TUNNEL_CACHE_'
```

Docker：

```sh
docker exec <container> printenv | grep '^TUNNEL_CACHE_'
```

注意：systemd 展示 `Environment` 时可能对复杂值做转义或有损显示；`/proc/$PID/environ` 才是进程实际收到的环境。规则文件方式不含内联 JSON，避免了引号被吞的风险。

### 7.2 快照元数据

```sh
jq '{run_id, mode, engine_enabled, snapshot_seq, gaps, salt_ok: .e003.unique.salt_ok}' \
  /var/lib/cloudflared/pd01-sample.json
```

期望：`mode=both`、`engine_enabled=false`、`salt_ok=true`、`snapshot_seq` 递增、`gaps.missing_intervals=0`。日志中不应出现：

- `cache sample: disabled because cache is enabled`（全局缓存被意外开启）；
- `invalid TUNNEL_CACHE_SAMPLE` 或 `invalid TUNNEL_CACHE_SAMPLE_INTERVAL`。

### 7.3 计数与覆盖

```sh
jq '{total: .requests.total, presence_sum: ([.e002.presence[]] | add),
     responses_200: .e003.responses_200, paths: .e003.paths,
     per_path: .e003.unique.per_path, overflow: .e003.unique.overflow_per_path,
     other_status: .e003.other_status, budget: .e003.budget}' \
  /var/lib/cloudflared/pd01-sample.json
```

E-002 一致性等式：`sum(e002.presence) == requests.total`。成立条件：`mode` 含 E-002（`both`/`e002`），且无采样故障（`recordAE` 对所有非 nil 请求无条件执行）。不成立应视为观测异常，不能当作正常样本。

### 7.4 首批快照有效性审查（正式累计前）

首批快照只用于有效性门槛，不是证据结论；不要因其生成而改变 E-002/E-003 或 PD-01 的任何状态。

#### A. 进程与观测连续性（硬性）

| 检查 | 判据 | 失败处理 |
| --- | --- | --- |
| `run_id` | 非空；连续成功生成的快照之间不变 | 变化=进程重启，24h 连续窗口作废 |
| `snapshot_seq` | 对连续成功生成的快照严格 +1 | 非递增/跳号：调查丢快照或定时器异常 |
| `interval_seconds` | 等于配置值（5m→300） | 不符=环境变量未生效 |
| `updated_at` | 不应倒退 | 倒退=调查系统时钟 |
| `gaps.missing_intervals` | `0` | >0=观测缺口，不能当正常样本 |
| `counters_reset` | `false` | true=计数器被重置 |
| `engine_enabled` | `false` | true=全局缓存被误开，立即停止 |
| `mode` | `both` | 否则 E-002/E-003 不完整 |

时间差说明：`updated_at - started_at` 与 `snapshot_seq × interval` 仅作调度合理性参考，不设硬性等式；进程调度、写盘延迟、时钟调整都会影响墙钟。窗口是否有效以实际缺失区间与连续性证据判定，不以单一时间差公式判定。

#### B. 计数完整性（硬性，注明前提）

| 检查 | 判据与前提 |
| --- | --- |
| E-002 总和 | `sum(e002.presence) == requests.total`；前提：`mode` 含 E-002，且无采样故障 |
| presence 键 | 仅 `missing` / `empty` / `present` |
| 路径合计 | `sum(e003.paths) == e003.responses_200`；前提：当前实现保证每个有效 200 响应恰好归入一个路径分类。若存在未分类/分类失败分支，应单独核对该分支，不得直接把差异判为数据损坏 |
| 唯一性不超过响应 | 每路径 `unique.per_path[p] <= paths[p]` |
| 唯一性有效 | `salt_ok == true` |
| 唯一性溢出 | `unique.overflow_per_path` 全为 0（首批远低于 10000） |
| 预算可计算性 | `budget.unknown <= responses_200`；`budget.over_budget` 仅作为分析输入，不自动否决 |
| 非 200 情况 | `other_status` 中 `body_nil` 等异常偏高时调查 |

#### C. 路径覆盖（E-002 与 E-003 分开判断）

- E-002 统计所有非 nil 入站请求，不要求 `/assets` 与 `/fileserver` 同时有流量。
- E-003 要求两条目标路径分别达到唯一 host-path 门槛；某路径暂时无流量时，记录覆盖不足，**不得用另一路径补足**。
- `paths` 与 `unique.per_path` 用于判断各路径是否在积累；`request_shapes` 与路径分布只做合理性比较，不要求计数相等。

#### D. 分类合理性（软检查）

记录异常并调查，不直接判故障：

- `e002.tokens` 分布是否合理（如 `gzip`/`br` 为主，`mixed` 少量）；
- `e002.syntax` 中 `malformed` / `duplicate` / `multi-field` 是否异常偏高；
- `e003.vary.names` 是否出现预期外的非 AE 字段名，`star` / `invalid_name` 是否出现；
- `request_shapes` 的 `presence:*` 是否与 `paths` 一致。

#### E. 判定

| 结果 | 处理 |
| --- | --- |
| A、B 通过，采样器确实在观测预期入口流量 | 确认 E-002 连续窗口有效；窗口起点锚定当前 `run_id` 的 `started_at`，不是人工审查时刻 |
| A 失败（重启/缺口/engine_enabled=true） | 修正后重启并重新计时，不累计 |
| B 失败（计数不一致） | 视为观测故障，排查后重采 |
| 某目标路径无流量 | E-003 覆盖不足，继续观察或调整部署流量；不自动否定 E-002 的连续采样 |

时间边界：采样器从进程启动开始计数且不支持重置（`counters_reset=false`）。首批快照审查通过只表示“自 `started_at` 起的累计数据可信”，**不会把窗口起点重置为审查时刻**。因此 E-002 的 24 小时从该 `run_id` 的 `started_at` 计算。

- 若审查时能确认自 `started_at` 起连续、无缺失区间且 `run_id` 未变：审查通过后继续累计至 `started_at + 24h`。
- 若审查时已无法确认启动以来的连续性（例如首次查看时已跨过多个 interval、存在 `gaps` 或 `run_id` 变化）：重启采样器，以新的 `run_id` 与 `started_at` 建立干净窗口，24 小时从新的 `started_at` 起算。

E-003 独立累计；E-002 的窗口有效性不受某条路径暂时无流量影响。

## 8. 窗口期间规则

- 缓存全程保持关闭（`engine_enabled=false`），不得为采样开启缓存。
- 出现以下任一情况即记入缺口，不得当作正常样本：
  - `gaps.missing_intervals > 0`；
  - 进程重启导致 `run_id` 变化（24h 连续窗口作废）；
  - 流量异常或观测缺失；
  - `salt_ok=false`（唯一性统计失效）。
- 任一目标路径未达门槛，不能用其他路径样本补足。
- 唯一性单位是 `host + path`，**不含 query**；分析结果时不得改写为完整 URL。
- 允许记录分类/比例/字段名/长度分桶；禁止记录原始 AE 值、完整路径、query、Cookie、Authorization、token、IP。

## 9. 完成判定

### 9.1 E-002

| 条件 | 判据 |
| --- | --- |
| 时间窗 | 连续 ≥ 24 小时 |
| 样本量 | `requests.total ≥ 10000` |
| 完整性 | `run_id` 不变；`gaps.missing_intervals == 0` |
| 一致性 | `sum(e002.presence) == requests.total`（mode 含 E-002 时） |

`presence` 只区分 `missing` / `empty` / `present`；不可分类或被拒绝的形态仍归入 `present`，由 `length`（`>8192`）与 `syntax`（`too-large` / `multi-field` / `duplicate` / `malformed`）细分。

### 9.2 E-003

必要数字门槛：

| 条件 | 判据 |
| --- | --- |
| 有效响应 | `responses_200 ≥ 200`（GET、非 Upgrade、200、Body 非 nil） |
| 路径覆盖 | `unique.per_path["/assets"] ≥ 50` 且 `["/fileserver"] ≥ 50` |

还必须同时检查：

- `salt_ok == true`；否则唯一性无效，数字门槛不成立；
- `overflow_per_path` 为 0（50 远低于 10000 上限，出现溢出必须排查）；
- 结合 `paths` 与 `other_status` 判断路径覆盖与非 200 情况；
- `budget.over_budget > 0` 只作为**运营影响输入**记录，不单独否决完整 Vary 方案。当前快照不保存具体组合，若 `over_budget > 0`，需另行补采该组合的字段名与长度再登记；
- `budget.unknown` 反映无法计算预算的响应（AE 缺失/多字段/非法，或字段名溢出），作为覆盖局限记录。

## 10. 结果登记与状态更新

按 `evidence.md` 的 evidence 记录格式填写：

- 采样执行结束：把 E-002 / E-003 记录的 `status` 更新为 `completed`（或按实际情况 `invalid`），并填写 `result`、`conclusion`、环境与窗口。
- **不要**因为窗口结束就把 PD-01 的 `evidence_status` 改为 `sufficient`。
- 只有完成证据分析、排除关键缺口、且结论明确支持完整 Vary 后，才把 PD-01 `evidence_status` 更新为 `sufficient`；否则保持 `needed`（或 `in-progress`）。
- PD-01 `decision_status: accepted` 需维护者单独批准，填写 `approver` / `approval_date`。
- 在 `TC-GATE0-01` 记录证据引用、裁决结果与 Gate 0 退出依据。
- Base Key 仍为独立决策；T2b 仍保持 `not-started`。

## 11. 采样结束后的清理

1. 记录最终快照与结论后，取消 `TUNNEL_CACHE_SAMPLE*` 环境变量并重启，确认不再挂载采样器。
2. 删除 `cache/sample_observe.go`、`cache/sample_observe_test.go` 及 `cache/engine.go` 中的 `sampler` 字段与钩子。
3. 确认 `grep -rn "TUNNEL_CACHE_SAMPLE\|safeObserveRequest\|safeObserveResponse\|sampler" cache/` 无残留。
4. 重跑 build、`go test ./cache/...`、`-race`、`vet`、`gofmt`、`filesize`；确认 `patches/` 未变。

## 12. 非目标

- 不修改采样设计、决策登记、ADR、requirements、architecture、校验器或 `patches/`。
- 不在采样运行手册中改变 PD-01、E-002、E-003、F-101～F-104 的状态。
- 不关闭 PD-02 / PD-04；不启动 T2b。

## 13. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-09 | 初版：规则文件启动方式、启动前权限检查、过滤式环境核对、E-002/E-003 判定口径、区分 evidence 记录 `status` 与 `evidence_status` 轴 |
| 2026-12-09 | 追加 §7.4 首批快照有效性审查：E-002/E-003 路径覆盖分开判断、时间差作参考而非硬等式、注明计数等式的适用前提 |
| 2026-12-09 | §7.4 明确正式窗口锚定 `started_at`：审查通过不重置起点；无法确认自启动起连续时重启建立新 `run_id`/`started_at` |
