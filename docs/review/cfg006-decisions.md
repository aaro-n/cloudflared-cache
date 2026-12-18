# CFG-006 设计决策记录（Accepted）

- 状态：**Accepted（2026-12-15，维护者批准）**；仅冻结设计与文档契约，不代表实施或测试授权。
- 日期：2026-12-14（提出）；2026-12-15（批准）
- 范围：CFG-006 配置来源接线（CLI / env / 独立缓存文件 / 主配置 `cache:` / 默认值）。
- 依据：`docs/requirements.md` CFG-003/004/005/006/007/008；`docs/decisions.md` D43/D55/D56；`docs/review/cfg006-design.md`；两轮只读配置链路审查。
- 不改变：PD-01、PD-02、PD-04、PD-05、PD-14、PD-17、PD-19 等现有决策状态；不进入 T7。
- 性质：ADR D56 的决策明细记录；实施授权另行列文。

## 1. 决策表

| 编号 | 决策 | 状态 | 理由 / 证据 | 影响 |
| --- | --- | --- | --- | --- |
| CFG6-01 | 使用 `Configuration.Cache yaml.Node` 捕获主配置 `cache:` 子树 | Accepted（2026-12-15） | `yaml.v3` 对 `yaml.Node` 目标直接保留节点；`Configuration` 无 Cache 字段时严格模式会误报 unknown field（`config/configuration.go:259-265,420-430`） | 主配置 `cache:` 成为正式来源；需要 0002 补丁 |
| CFG6-02 | 节点解析采用 `validateCacheNode` → 受控 `yaml.Marshal` → `KnownFields(true)` | Accepted（2026-12-15） | `yaml.Node.Decode` 不启用 `KnownFields`（yaml.v3 `yaml.go:142-154`）；现有 `ParseYAMLLayer` 已用该顺序（`cache/layer.go:233-279`） | 保留未知字段拒绝；alias 在 Marshal 前被拒绝 |
| CFG6-03 | Cloudflared 集成层对 Cache 配置来源脱敏 | Accepted（2026-12-15） | `logClientOptions` 原样输出 `TUNNEL_CACHE_*` 和所有 flag（`cmd/cloudflared/tunnel/configuration.go:64-116`） | M0 必做；避免配置值/路径进入 Info 日志 |
| CFG6-04 | 分离“是否请求加载”与“合并后的 Enabled”；`hasCachePayloadSource` 只由主配置 `cache:` 节点、已选中的独立文件、§3.1.1 列出的非 `ENABLED` env 字段构成 | Accepted（2026-12-15） | 现有 `Requested` 在 env false 时提前短路（`cache/env.go:15-33`），无法表达“请求但关闭” | 显式 false 可跨来源覆盖；sampler 三态成立；新增 env 变量不自动改变 `Requested` |
| CFG6-05 | 所有来源统一转换为 `ConfigLayer`，最后统一 Validate | Accepted（2026-12-15） | `ConfigLayer`/`applyLayer` 已存在（`cache/layer.go:70-164`）；D43 要求字段级覆盖 + rules 整体替换 | 不引入第二套优先级体系 |
| CFG6-06 | Rules 整体替换；显式空列表清空 | Accepted（2026-12-15） | `ConfigLayer.Rules` 为 `Optional[[]Rule]`，`applyLayer` 整体替换（`cache/layer.go:124,149-164`） | 与 D43 一致 |
| CFG6-07 | CLI 文件选择器优先于环境变量文件选择器；CLI 仅选择文件，不是字段配置层（包括 `enabled` 在内的所有字段均不因 CLI 而获得更高优先级） | Accepted（2026-12-15） | 阶段 A/B 分离；D43（Accepted）的 CLI 字段层保留，但当前无逐字段 cache flag，该层为空 | `--cache-config` > `CLOUDFLARED_CACHE_CONFIG`；选中文件读取失败不得回退 env 路径；`Enabled` 按 EnvLayer > StandaloneFileLayer 解析 |
| CFG6-08 | 主配置整体错误 fail-fast；`cache:` 子树错误 D55 降级 | Accepted（2026-12-15） | 主配置 YAML 错误由 `ReadConfigFile` 返回（`config/configuration.go:411-416`）；Cache 错误由 `Setup` 降级（`cache/setup.go:52-105`） | 保持 Cloudflared 原有行为与 D55 边界 |
| CFG6-09 | `cache: {}` 算配置来源 | Accepted（2026-12-15） | 用户明确提供 Cache 配置对象；与“没有 `cache:` 字段”不同 | 请求但关闭，保留 Engine；`cache: null/false/[]` 为 Cache 错误 |
| CFG6-10 | 低优先级来源解析失败不能被高优先级覆盖隐藏 | Accepted（2026-12-15） | 先确定并解析所有应加载来源；任一失败即 D55 | 错误可见性不随优先级变化 |
| CFG6-11 | `--cache-config ""` 视为未设置 | Accepted（2026-12-15） | 空路径不构成有效文件选择；与 env 空值语义一致 | 继续检查 `CLOUDFLARED_CACHE_CONFIG` |
| CFG6-12 | 保留规则来源互斥，且按**来源存在**判定：独立文件来源（无论是否含 `rules`）与 env 规则来源（simple / `TUNNEL_CACHE_RULES` / `TUNNEL_CACHE_RULES_FILE`）互斥；独立文件与非规则 env 标量字段按层合并；`TTL`/`GRACE`/`KEEP` 维持 `simpleSet` 身份；主配置 rules 可被更高层整体替换且不报 CFG-004；文件选择器不参与字段合并 | Accepted（2026-12-15） | 现行实现按 `hasYAML` + `simpleSet` 判定，不读文件内容（`cache/env.go:56,58-66,232-256`）；需求文本 CFG-004 比实现窄，应对齐文本而不是取消约束 | 不改变 `TestFromEnvMultipleSources`/`TestFromEnvYAMLConflictSimple` 预期；补“文件不含 rules 仍冲突”、允许合并与跨层替换测试；不得借分层重构取消或缩窄既有互斥 |
| CFG6-13 | 独立缓存文件必须是有效 YAML 文档（**不要求包含 `cache:` 节点**）：空内容（仅由 `0x20`/`0x0A`/`0x0D` 组成，含 0 字节）按 D43 第 4 条等价于 `{}`；仅空白且含 TAB → 交 YAML 解析（实测 `CFG-007`，不新增全局 TAB 规则）；仅注释 → `CFG-007`（入口显式判定，不得把 EOF 当空层）；`---` 接受且短路返回空层（不经 `ParseYAMLLayer`；`--- # comment`、`---` + `...` 同属空文档）；`...`（单独或后接内容）为语法错误 → `CFG-007`；`{}`、`cache: {}` 接受；未知顶层键、扁平写法、语法错误 → `CFG-007`；新旧入口语义必须一致 | Accepted（2026-12-15） | D43（Accepted）第 4 条：空缓存配置文件视为 `{}`；实测：空/空格/LF/CRLF/单独 CR → EOF，空白含 TAB → 语法错误，仅注释 → EOF；`ParseYAMLConfig` 现对空内容返回 `CFG-007` | 方案 2：空内容判定唯一 helper（§4.6），`FromEnv`/`FromEnvLayer`/standalone 入口共享同一契约；入口顺序：空白→空层、空文档（含注释+`---`）→空层、仅注释/无文档→`CFG-007`、其余正常解析；不得用 `strings.TrimSpace`；不放宽未知字段/顶层键/语法错误；这是修复实现与 D43 的偏差，不修改 D43 |

## 2. 不变量

1. 只有通过 `validateCacheNode` 的节点才允许 `yaml.Marshal`；不得绕过该顺序。
2. 不新增逐字段 CLI cache 参数；CLI 只选择独立缓存文件。
3. `TUNNEL_CACHE_ENABLED` 本身不是配置 payload 来源；是否请求加载由 payload 来源或显式 true 决定。
4. 所有来源解析成功后才执行 `applyLayer` 合并；合并后只执行一次完整 `Validate`，随后才初始化 Store。
5. 主配置整体 YAML 解析错误与 `cache:` 子树错误必须分别归属，不得互相吞并。
6. Cache 日志只输出静态来源标识（如 `sources=main,env`），不输出配置值、文件名或路径。
7. 来源解析顺序固定为 main → standalone → env；首个失败来源决定 D55 `reason`，结果必须确定且可测试。
8. 主配置入口接收 `cache:` 值节点；独立文件入口接收带 `cache:` 包装的完整文档，不改变现有文件格式。
9. 文件选择器（`--cache-config`、`CLOUDFLARED_CACHE_CONFIG`）不提供字段值；但独立文件**来源**属于规则来源，与 env 规则来源互斥，与文件是否含 `rules` 无关；非规则字段可跨层合并。
10. 独立缓存文件必须是有效 YAML 文档（不要求含 `cache:`）：空内容（仅 `0x20`/`0x0A`/`0x0D`，含 0 字节）按 D43 等价于 `{}`；`---` 短路返回空层；`cache: {}`、`{}` 合法；仅空白含 TAB、仅注释、顶层未知键、扁平写法、语法错误均拒绝；不新增全局 TAB 规则；新旧入口结果一致；空内容仅由唯一 helper 判定（§4.6）。

## 3. 批准记录

- approver：维护者（本对话授权人）
- approval_date：2026-12-15
- links：ADR → `docs/decisions.md` D56；设计 → `docs/review/cfg006-design.md`；测试计划 → 待编写（需单独授权）
- 备注：批准范围仅 CFG6-01～CFG6-13 的设计与文档契约。编码、测试计划拆分、`--cache-config` flag 与补丁修改均需另行授权。

## 4. 变更控制

- 任何决策状态变化必须更新本记录，并说明批准人、日期和关联 ADR。
- 不得凭本记录把未来新增决策直接写成 Accepted；新增项仍走 Proposed → 维护者裁决。
- 不得借 CFG-006 实现修改 PD-01/02/04/05/14/17/19 的决策状态。
- T7 的 304 事务语义属于独立设计，不在本记录范围内。
- CFG6-12 是兼容性约束：不得把“独立文件与 env 标量字段可合并”扩大为“取消规则来源互斥”，也不得把互斥条件缩窄成“文件内含 `rules`”；对 CFG-004 只做需求文本对齐，不删除既有冲突测试。
- CFG6-13 不得与 CFG6-12 合并：文件有效性与规则来源互斥是两个独立问题；空文件与 `cache: {}` 必须始终区分。
- `Enabled` 与其他字段一律按层序覆盖（Default < Main < Standalone < Env）；不得以“CLI 选中了文件”为由改变字段优先级。
- CFG6-13 对齐 D43 第 4 条：空内容（仅 `0x20`/`0x0A`/`0x0D`）视为 `{}`；采用方案 2 由 `ParseYAMLConfig` 统一语义，不得让调用路径决定配置含义，不得用 `strings.TrimSpace` 判定空文件，也不得据此修改 D43。
