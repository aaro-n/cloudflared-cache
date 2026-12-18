# CFG-006 测试计划与实施任务拆分（B 阶段）

> **2026-12-17 状态更新：** T-CFG6-1..7-LG 的实现与 `cfg6_*_test.go` 已存在（`SetupWithSources`、主配置 `cache:`、独立文件/env 选择、日志脱敏）；本轮在 `cache/cfg6_wiring_test.go` 补 C6-MC-10 解码镜像测试与 `SetupWithSources → Engine.Config/StoreReady` 优先级接线测试，并用已组装二进制验证非法主配置 YAML 与顶层重复 `cache:` 在启动前报错（见 `docs/verification.md`）。B-4 仍禁止新增/修改上游测试文件，未上线 `ReadConfigFile → prepareTunnelConfig` 的 in-process Go 测试。全文保留为历史测试计划，不视为全部测试已执行或已验收；功能状态见 [`docs/feature-status.md`](../feature-status.md)。

- 状态：**Draft（2026-12-15，B 阶段产出；B-1～B-4 已于 2026-12-15 由维护者裁决）**；仅测试设计与任务拆分，**不授权编码或测试实现**。
- 依据：ADR `docs/decisions.md` D56、`docs/review/cfg006-decisions.md`（CFG6-01～13）、`docs/review/cfg006-design.md` §7。
- 不改变：D43 / D55 / CFG-004 的既有契约；PD-01/02/04/05/14/17/19 状态；T7、F8、0.1.0 范围。

## 1. 测试设施与约束

| 项 | 约定 |
| --- | --- |
| 测试位置 | 仓库 `cache/` 内新增 `cfg6_*_test.go`；`assemble.sh` 会复制进 `.build/2026.12.0/cache/` |
| 上游测试 | **不新增、不修改上游测试文件**（含 `.build/` 内 `cmd/cloudflared/tunnel/*_test.go`） |
| 可复用设施 | `envMap(...)`（`cache/env_test.go`）、`t.TempDir()`、`cache.Setup` 测试接缝、`fakeOrigin`、`-race` |
| 待建纯函数（B-1/B-2/B-3） | 日志脱敏 `cache/` 纯函数（由 patched `logClientOptions` 委托）、文件选择 `cache/` 纯函数、空内容 helper（优先 `cache/yaml.go`，两条解析路径共用）；均应可直接单测 |
| 证据纪律 | 未实际执行的用例不得写成“通过”；结构性证据与测试证据分开陈述 |
| 敏感值 | 日志断言只允许静态枚举；测试中不得使用真实 token/Cookie/路径 |

## 2. 测试矩阵

ID 前缀：`C6-<域>-<序号>`。每个用例独立可验收。

### A. 文件选择（`C6-FS`）

| ID | 输入 / 动作 | 期望 |
| --- | --- | --- |
| C6-FS-01 | 均未设置 | 不加载独立文件；无 payload source（除非其他来源） |
| C6-FS-02 | CLI `""` + env 有效路径 | 使用 env 路径 |
| C6-FS-03 | CLI 有效 + env 未设置 | 使用 CLI 路径 |
| C6-FS-04 | CLI 路径 A + env 路径 B | 使用 CLI A（不报 CFG-004） |
| C6-FS-05 | CLI 有效 + env `""` | 使用 CLI |
| C6-FS-06 | CLI 路径不可读 + env 有效 | CLI 优先；D55 降级；**不回退** env 路径 |

### B. 字段优先级（`C6-PR`）

| ID | 输入 / 动作 | 期望 |
| --- | --- | --- |
| C6-PR-01 | Default / main / standalone / env 两两设置同一标量 | 高优先级覆盖；未设置字段继承 |
| C6-PR-02 | `enabled`：standalone `false` + env `true` | 合并结果 `true`（Engine 保留） |
| C6-PR-03 | `enabled`：standalone `true` + env `false` | 合并结果 `false`（Engine 保留） |
| C6-PR-04 | main `true` + env `false` | `false`；Engine 保留 |
| C6-PR-05 | rules：低层有、高层显式 `[]` | 清空 |
| C6-PR-06 | rules：main 有三条 + standalone 两条 | standalone 整体替换（不拼接） |
| C6-PR-07 | rules：main 有三条 + env `TUNNEL_CACHE_RULES` 一条 | EnvLayer 整体替换；不报 CFG-004 |
| C6-PR-08 | 仅设置 `TUNNEL_CACHE_ENABLED=false` | 不请求加载；Engine 不创建 |
| C6-PR-09 | 有 payload source、`enabled` 未设置 | 默认关闭；Engine 保留 |

### C. YAML / 空内容边界（`C6-YB`，对应 design §4.5）

| ID | 输入 | 期望 |
| --- | --- | --- |
| C6-YB-01 | 0 字节 | 接受；空 `ConfigLayer`；与 `{}` 等值 |
| C6-YB-02 | 仅空格 / 仅 LF / 仅 CRLF / 仅单独 CR / 空格+LF+CRLF 混合 | 接受；空层 |
| C6-YB-03 | 仅空白且含 TAB | `CFG-007`（交解析器的实测结果） |
| C6-YB-04 | `\tcache: {}`（非空文档含 TAB） | 按既有解析规则处理；**不得**新增全局 TAB 拒绝 |
| C6-YB-05 | `---` | 空层（短路；不调用 `ParseYAMLLayer`） |
| C6-YB-06 | `--- # comment` | 空层 |
| C6-YB-07 | `---` + `...` | 空层 |
| C6-YB-08 | `# comment`（仅注释） | `CFG-007`（入口显式判定） |
| C6-YB-09 | `# comment` + `---` | 空层 |
| C6-YB-10 | `# comment` + 有效 `cache:` | 正常解析 |
| C6-YB-11 | `...`（单独）/ `...` 后接内容 | `CFG-007`（语法错误） |
| C6-YB-12 | `{}` | 空层 |
| C6-YB-13 | `cache: {}` | 空层，且算 payload source |
| C6-YB-14 | 顶层未知键（`foo: bar`） | `CFG-007` |
| C6-YB-15 | 扁平写法（顶层 `enabled: true`） | `CFG-007` |
| C6-YB-16 | 语法错误 | `CFG-007` |
| C6-YB-17 | 空文件的 `ConfigLayer` 与 `{}` 逐字段相等；与 main/env 合并后结果不变 | 相等且不变 |
| C6-YB-18 | 设计 §4.5 列出的边界输入，分别走 `ParseYAMLConfig` 与 `ParseStandaloneFileLayer` | 结果一致（无第二种空文件语义）；`cache: null`/`cache:`、`enabled: null`、`rules: null`、别名/锚点、merge key 等非空输入**不在本用例范围**（Q2 选项 A：旧入口宽松行为保留，作为已知过渡状态） |
| C6-YB-19 | 独立文件 > 4 MiB（`len(data) > maxRulesBytes`） | `CFG-008`（分类为 `config_too_large`）；Tunnel 继续运行；大小检查先于空内容判定（超限的纯空白文件同样报 `CFG-008`，不返回空层） |

### D. CFG-004 来源互斥（`C6-CF`）

| ID | 输入 | 期望 |
| --- | --- | --- |
| C6-CF-01 | simple + `TUNNEL_CACHE_RULES` | `CFG-004` |
| C6-CF-02 | simple + `TUNNEL_CACHE_RULES_FILE` | `CFG-004` |
| C6-CF-03 | `TUNNEL_CACHE_RULES` + `TUNNEL_CACHE_RULES_FILE` | `CFG-004` |
| C6-CF-04 | standalone + simple（文件含 rules） | `CFG-004` |
| C6-CF-05 | standalone + `TUNNEL_CACHE_RULES` | `CFG-004` |
| C6-CF-06 | standalone + `TUNNEL_CACHE_RULES_FILE` | `CFG-004` |
| C6-CF-07 | standalone（**不含** rules）+ simple / `RULES` / `RULES_FILE` | 三种均 `CFG-004`（来源级） |
| C6-CF-08 | 空 standalone 文件 + env 标量 | 允许合并；env 覆盖 |
| C6-CF-09 | 空 standalone 文件 + simple / `RULES` / `RULES_FILE` | 三种均 `CFG-004` |
| C6-CF-10 | CLI 选中文件 + env 规则来源 | `CFG-004` |
| C6-CF-11 | CLI 覆盖 env 文件选择器 + env 标量 | 成功；env 覆盖文件值 |
| C6-CF-12 | `TUNNEL_CACHE_TTL`/`GRACE`/`KEEP` 各自 + standalone | 均计入 simpleSet 冲突 |

### E. D55 降级与错误归属（`C6-D55`）

| ID | 输入 | 期望 |
| --- | --- | --- |
| C6-D55-01 | 主配置整体 YAML 非法 | Cloudflared fail-fast（不归 Cache） |
| C6-D55-02 | 主配置 `cache:` 子树非法 | Cache 禁用 + WARN；Tunnel 继续 |
| C6-D55-03 | 独立文件不可读 / 非法 | `config_unreadable` / `config_invalid`；Tunnel 继续 |
| C6-D55-04 | env 值非法 | `reason` 为静态枚举；Tunnel 继续 |
| C6-D55-05 | 低优先级来源非法、高优先级合法 | 仍降级；reason 指向首个失败来源（main → standalone → env） |
| C6-D55-06 | 多来源同时非法 | 首个失败决定 reason；结果可重复 |
| C6-D55-07 | Store 初始化失败 | 不注入 Engine；`store_init_failed` |
| C6-D55-08 | 未请求 / 有效关闭 / 初始化失败 | 三态 Engine 与 Proxy 行为分别正确 |

### F. 日志脱敏（`C6-LG`）

| ID | 输入 | 期望 |
| --- | --- | --- |
| C6-LG-01 | `TUNNEL_CACHE_RULES` / `_FILE` / `DISK_PATH` 有值 | Info 日志中值为 `*****` |
| C6-LG-02 | `--cache-config <path>` | 路径显示为 `*****` |
| C6-LG-03 | 非 Cache 的 `TUNNEL_*` | 维持原行为 |
| C6-LG-04 | 日志扫描 | 不含配置值、路径、rules 内容、token |
| C6-LG-05 | 关 Cache 后启动 | 不因脱敏逻辑改变 Tunnel 日志级别/格式 |

### G. Requested 与 payload source（`C6-ST`）

| ID | 输入 | 期望 |
| --- | --- | --- |
| C6-ST-01 | 空环境 | 不请求 |
| C6-ST-02 | 仅 `TUNNEL_CACHE_ENABLED=false` | 不请求（不构成 payload source） |
| C6-ST-03 | env 标量字段（如 `MAX_SIZE`） | 请求；默认关闭 |
| C6-ST-04 | 白名单外的 `TUNNEL_CACHE_*` | 不构成来源，不改变 `Requested` |
| C6-ST-05 | 白名单字段值为纯空白 | 视为未设置 |
| C6-ST-06 | 白名单字段值非空但非法（如 `MAX_SIZE=abc`） | 仍算来源；D55 降级 |
| C6-ST-07 | `CLOUDFLARED_CACHE_CONFIG` 指向空文件 | 已选中来源；空层；Engine 保留 |

### H. 主配置节点与独立文件等价性（`C6-EQ`）

| ID | 输入 | 期望 |
| --- | --- | --- |
| C6-EQ-01 | 同一语义分别经主配置 `cache:` 值与独立文件 | 每个 `Optional` 的 `Set`/`Value` 相等 |
| C6-EQ-02 | 显式 `false` vs 未设置 | 两层可区分 |
| C6-EQ-03 | `[]` vs 未设置 | 两层可区分 |
| C6-EQ-04 | 未知字段 / 重复键 / alias / merge key / null | 两层拒绝行为与错误归属一致 |
| C6-EQ-05 | `cache:` 子树外 anchor 的 alias | D55 降级；不因 Marshal 改变分类 |

### H2. 主配置节点边界（`C6-MC`，对应 design §7.2）

| ID | 输入 | 期望 |
| --- | --- | --- |
| C6-MC-01 | 主配置无 `cache:` | 不作为 payload source |
| C6-MC-02 | `cache: {}` | payload source；空层；请求但关闭 |
| C6-MC-03 | `cache: null` / `cache: false` / `cache: []` | D55（`config_invalid`）；Tunnel 继续 |
| C6-MC-04 | `cache:` 子树内嵌套重复键 | D55；错误归 Cache 层 |
| C6-MC-05 | `cache:` 子树内大写键 | D55 |
| C6-MC-06 | `cache:` 子树内 alias 指向子树外 anchor | D55；单独 Marshal 不改变分类 |
| C6-MC-07 | `cache:` 子树内 merge key `<<: *anchor` | D55 |
| C6-MC-08 | `cache:` 子树内未知字段 | D55 |
| C6-MC-09 | `rules` 内部未知字段 | D55 |
| C6-MC-10 | 主配置顶层重复 `cache:` | Cloudflared 主配置 fail-fast（**不归 Cache**） |

### I. FromEnv 兼容（`C6-CP`）

| ID | 输入 | 期望 |
| --- | --- | --- |
| C6-CP-01 | 现有 `FromEnv` 调用方 | API 不变；既有测试预期不变 |
| C6-CP-02 | 空文件经旧路径 | 与新入口一致（`{}`），无第二套语义 |
| C6-CP-03 | 新 `Setup` 链路 + 同一文件 | 只读取一次（无重复加载） |

## 3. 实施任务拆分（顺序即依赖）

| 任务 | 内容 | 主要文件（实现阶段） | 依赖 | 验收 |
| --- | --- | --- | --- | --- |
| T-CFG6-1 | 空内容 helper（优先 `cache/yaml.go`，B-3）+ `ParseYAMLConfig` 对齐 D43；standalone 入口的入口分类（设计 §4.6 / §5.2.1） | `cache/yaml.go` 或新 `cache/standalone.go` | D56 | C6-YB-01..19 |
| T-CFG6-2 | 文件选择（CLI > env；空值语义；不回退）与来源模型（纯函数，B-2） | `cache/` 新文件 + `cmd/cloudflared/tunnel/cmd.go` flag（0006） | T1 | C6-FS-01..06 |
| T-CFG6-3 | 主配置节点解析 `ParseYAMLNodeLayer`（validate → Marshal → KnownFields） | `cache/layer.go` + `config/configuration.go`（0002） | T1 | C6-EQ-01..05、C6-MC-01..10、C6-D55-01/02 |
| T-CFG6-4 | env → `ConfigLayer` | `cache/env.go` | T1 | C6-ST-01..07、C6-D55-04 |
| T-CFG6-5 | 跨来源冲突检查（standalone 来源 vs env 规则来源） | `cache/setup.go` 内编排层 | T2,T3,T4 | C6-CF-01..12 |
| T-CFG6-6 | `Setup` 合并、三态与 Engine 注入 | `cache/setup.go`、`cmd/.../configuration.go`（0005） | T4,T5 | C6-PR-01..09、C6-D55-05..08 |
| T-CFG6-7 | 日志脱敏（纯函数 + patched `logClientOptions` 委托） | 见 B-1 裁决 | T6 | C6-LG-01..05 |
| T-CFG6-8 | 组装后集成验证（build/test/race/vet、patch boundary、file-size） | `scripts/`、`.build/`（仅运行） | T1..T7 | 全矩阵 + 门禁 |

## 4. 与现有测试的重叠

| 现有用例 | 处理 |
| --- | --- |
| `TestParseYAMLLayerCases`、`TestParseYAMLLayerApplyEndToEnd` | 复用；补充空内容与 `---` 短路断言 |
| `TestApplyLayerSingleFieldOverride`、`TestApplyLayerExplicitFalse`、`TestApplyLayerRulesSemantics`、`TestApplyLayerChain` | 直接复用，不重复实现 |
| `TestFromEnv*`（含 `TestFromEnvMultipleSources`、`TestFromEnvYAMLConflictSimple`） | **预期不变**；冲突用例保留 |
| `TestRequested*`、`TestFromEnvDefaultDisabled` | 提供 ST 域基线；扩展白名单外变量与空文件场景 |
| D55 系列（`TestD55Setup*`、`TestD55ClassifyConfigError`、`TestD55ThreeStates`） | 复用；补 main/standalone/env 首错顺序 |
| `TestGroupTestLogClientOptionsRedactsAllowedMail`（上游 `cmd_test.go`） | **不修改**；见 §5 B-1 裁决（pure function 委托） |
| `TestClassifyConfigErrorAnchored`、`TestP32*` | 复用；补 CFG-006 分类不变断言 |

## 5. 开放决策（B-1～B-4 已于 2026-12-15 由维护者裁决，全部采纳建议方案，均已关闭）

裁决仅约束测试计划与未来实现；**不改变 D43 / D55 / D56，不新增 CFG6 决策项**，也不构成编码授权。

| 编号 | 裁决（2026-12-15） | 约束 | 状态 |
| --- | --- | --- | --- |
| B-1 日志脱敏可测性 | 采纳 | 在 `cache/` 提供纯函数（敏感键识别 + 脱敏行为，例如 `RedactLogValue(key string) (string, bool)`）；patched `logClientOptions` **委托**该函数。拒绝仅做结构性验证 | **已关闭** |
| B-2 CLI 选择器 | 采纳 | 在 `cache/` 提供纯函数处理 CLI 与 env 文件选择（例如 `SelectConfigFile(cliPath, envPath string) string`）；上游 cmd 层只传递值。CLI 非空值优先，空值视为未设置 | **已关闭** |
| B-3 空内容 helper | 采纳 | 优先放现有 `cache/yaml.go`；由 `ParseYAMLConfig` 与 standalone 严格入口**共同调用**，不得复制判定逻辑 | **已关闭** |
| B-4 集成测试形态 | 采纳 | 组装后执行 `go test ./cache/...` 与受影响的上游包测试；**不新增上游测试文件** | **已关闭** |

## 6. 验收与门禁

1. 矩阵 A–I（含 H2）全绿（`go test -count=1 ./cache/...`）。
2. `go test -race -count=1 ./cache/...`、`go vet ./cache/...`、`go build ./...`；按 B-4 额外执行受影响的上游包测试（`./config/...`、`./cmd/cloudflared/tunnel/...`、`./proxy/...`、`./orchestration/...`）；**不新增上游测试文件**。
3. `./scripts/check-patch-boundary.sh 2026.12.0` 通过；补丁哈希未变（除非实现阶段明确授权）。
4. `go run ./scripts/filesize/main.go` 不新增超标文件。
5. 日志扫描：无配置值/路径/token（沿用 `docs/testing.md` §8）。
6. 未执行的检查不得写成通过。

## 7. 需求映射

| 需求/决策 | 覆盖域 |
| --- | --- |
| CFG-003 / CFG-005 / CFG-007 / CFG-008 | C（边界）、E（降级） |
| CFG-004 | D |
| CFG-006 | A、B、G、H、H2 |
| LIFE-005 / D55 | E |
| D43 / D56 | B、H、H2、I |
| D56 §5 日志 | F |

## 8. 设计章节 → 矩阵域（可追溯性）

| 设计章节 | 矩阵域 |
| --- | --- |
| §2.1 文件选择矩阵（六行） | A（C6-FS-01..06，逐行对应） |
| §2.2 合并层序与首错停止 | B、E |
| §3.1/§3.1.1 payload source 与 env 白名单 | G |
| §3.2/§3.3 Requested 与三态 | G、E |
| §3.4 显式 false 全部行 | B |
| §4.5 / §4.6 独立文件有效性与空内容 helper | C（C6-YB-01..19） |
| §5.2.1 严格入口五步顺序 | C |
| §5.2.2 `FromEnv` 兼容 | I |
| §5.2.3 跨来源冲突职责与顺序 | D、E |
| §5.3.2 来源级 CFG-004 | D |
| §6.3 日志脱敏 | F |
| §7.2 主配置节点 | H2 |
| §7.3 主配置/独立文件等价性 | H |
| §7.4 / §7.6 D55 与错误确定性 | E |
| §7.7 文件选择器边界 | A |
