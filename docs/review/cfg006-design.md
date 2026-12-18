# CFG-006 配置来源接线设计（Accepted）

- 状态：**Accepted（2026-12-15，维护者批准）**；对应 ADR `docs/decisions.md` D56；不代表实施或测试授权。
- 日期：2026-12-14
- 关联决策：CFG6-01 至 CFG6-13（`docs/review/cfg006-decisions.md`）。
- 关联需求：CFG-003、CFG-004、CFG-005、CFG-006、CFG-007、CFG-008。
- 关联决策：D43（ConfigLayer / 字段级覆盖 / rules 整体替换 / 严格解析）、D55（Cache Best-Effort）。
- 非目标：T7 条件再验证、T8、T10、T14、PROBE、发布流程改造。

---

## 1. 目标

在不改变 Cloudflared 原有配置行为的前提下，把以下来源接入同一个 `cache.Config`：

```text
阶段 A：选择独立缓存文件
  CLI --cache-config（非空）
    > CLOUDFLARED_CACHE_CONFIG（非空）
    > 不加载独立缓存文件

阶段 B：合并配置层
  DefaultConfig
    → MainConfigLayer（主配置 config.yml 的顶层 cache: 子树）
    → StandaloneFileLayer（阶段 A 选择的独立缓存文件）
    → EnvLayer（TUNNEL_CACHE_*）
    → Validate
```

本节与 §2 一致：**§2 是唯一权威顺序**。CLI 只是文件选择器，不是独立的字段配置层，因此不参与阶段 B 的字段级覆盖。

约束：

1. 复用 `cache.ConfigLayer` 和 `applyLayer`，不在 tunnel 层另建优先级。
2. CLI 只选择独立缓存文件，不增加逐字段 CLI cache 参数。
3. 主配置 `cache:` 保留原始 YAML 节点，交 Cache 层严格解析。
4. 主配置整体 YAML 错误保持 Cloudflared fail-fast；`cache:` 子树错误按 D55 降级。
5. Cache 配置来源在 Cloudflared 集成层日志中脱敏。
6. 所有来源先解析为 `ConfigLayer`，全部成功后再合并，最终只做一次 `Validate`。

---

## 2. 来源与优先级

### 2.1 阶段 A：选择独立缓存文件

```text
CLI --cache-config（非空）
    > CLOUDFLARED_CACHE_CONFIG（非空）
    > 不加载独立缓存文件
```

规则：

- `--cache-config` 未设置或值为空字符串 → 视为未设置，继续检查环境变量。
- CLI 与环境变量都非空且不同 → CLI 优先；不报 CFG-004。
- 文件选择冲突本身不报 CFG-004；但独立文件**来源**与 env 规则来源的互斥仍然适用，与文件是否含 `rules` 无关（§5.3.2）。
- 独立文件由 Cache 层解析，不由 `config` 包解析。
- `TUNNEL_CACHE_RULES_FILE` 仍是 env 规则来源，不等同于“独立缓存配置文件”。
- **与 D43 的关系**：D43（Accepted，`docs/decisions.md:350-368`）规定的字段层顺序为 CLI → env → 独立文件 → 主配置 → 默认（原文 L356）；且「CLI 只有显式传入 flag 才置 Set=true」（L363）。本设计**不取消 CLI 层**：当前无逐字段 cache CLI flag，该层为空；`--cache-config` 是文件选择器，不属于字段层。将来若新增逐字段 CLI flag，仍按 D43 位于最高优先级。

文件选择器矩阵：

| CLI | Env | 结果 |
| --- | --- | --- |
| 未设置 | 未设置 | 不加载独立文件 |
| 空字符串 | 有效路径 | 使用 env 路径 |
| 有效路径 | 未设置 | 使用 CLI 路径 |
| 有效路径 A | 有效路径 B | 使用 CLI 路径 A |
| 有效路径 | 空字符串 | 使用 CLI 路径 |
| 有效路径但不可读 | 有效路径 B | CLI 优先；读取失败按 D55 降级，**不回退 env 路径** |

最后一行是硬性规则：文件选择一旦确定，读取或解析失败不得自动切换到另一来源，否则优先级语义不确定。

### 2.2 阶段 B：合并配置层

```text
DefaultConfig
  → MainConfigLayer（主配置 cache:）
  → StandaloneFileLayer（阶段 A 选择的文件）
  → EnvLayer（TUNNEL_CACHE_*）
  → Validate
```

- 每个来源解析为 `ConfigLayer`。
- `applyLayer` 逐字段覆盖；`Optional.Set` 为 true 才覆盖。
- `Rules` 整体替换；显式空列表清空低优先级 rules。
- 只有全部来源解析成功后才合并；任一解析失败立即按 D55 降级。
- 按 main → standalone → env 顺序解析；**首个来源解析失败时立即停止**，不再解析后续来源；只有全部成功才执行 `applyLayer`。
- 首个失败来源决定 D55 `reason`（见 §7.6），不得因高优先级合法配置而改变。
- 合并后只执行一次 `Config.Validate`。

### 2.3 来源标识

- 日志使用静态枚举列表，例如 `sources=main,env`，按固定顺序输出。
- 不输出文件名、路径、配置值或 rules 内容。
- `reason` 继续使用 D55 静态枚举。

---

## 3. 请求加载与 Enabled 三态

### 3.1 定义

| 概念 | 定义 |
| --- | --- |
| `hasCachePayloadSource` | 见下面的精确定义；表示“用户提供了 Cache 配置内容” |
| `enabledOpt` | 合并后的 `Optional[bool]`；最高优先级显式设置胜出 |
| `enabledExplicit` | `enabledOpt.Set` |

```text
hasCachePayloadSource =
    mainConfigCacheNodePresent
    || standaloneCacheFileSelected
    || hasNonEnabledCacheEnvSetting
```

- `mainConfigCacheNodePresent`：主配置存在 `cache:` 字段（含 `cache: {}`）。
- `standaloneCacheFileSelected`：阶段 A 已选中独立缓存文件；选中来源本身即构成 payload source，文件是否有效由解析阶段单独判定（无效则走 D55，不改变“已选中”这一事实）。
- `hasNonEnabledCacheEnvSetting`：下表列出的 `TUNNEL_CACHE_*` 变量中至少一个去空白后非空。
- **`TUNNEL_CACHE_ENABLED` 永远不是 payload source**；它只影响 `enabledOpt`。
- **`CLOUDFLARED_CACHE_CONFIG` 不单独计为 env payload source**；它已通过 `standaloneCacheFileSelected` 表达。
- 未在下表列出的 `TUNNEL_CACHE_*` 变量不构成来源，也不得改变 `Requested`。
- “去空白后非空”沿用现有判定（`cache/env.go:49-52`）：**空字符串与纯空白字符串都视为未设置**，既不构成 payload source，也不会覆盖低优先级值，解析器直接跳过。
- 值存在但无法解析（非空白，如 `TUNNEL_CACHE_MAX_SIZE=abc`）仍算来源，按 D55 降级；不得当作 unset 回退到低优先级值。

#### 3.1.1 计入 payload source 的 env 字段清单

存储与规模：`TUNNEL_CACHE_DISK_PATH`、`TUNNEL_CACHE_DIRECTORY`、`TUNNEL_CACHE_MAX_SIZE`、`TUNNEL_CACHE_MAX_OBJECT_SIZE`、`TUNNEL_CACHE_MIN_FREE_BYTES`、`TUNNEL_CACHE_MEMORY_INDEX_BUDGET`、`TUNNEL_CACHE_DURABILITY`。

默认生命周期：`TUNNEL_CACHE_DEFAULT_TTL`、`TUNNEL_CACHE_DEFAULT_GRACE`、`TUNNEL_CACHE_DEFAULT_KEEP`。

Probe：`TUNNEL_CACHE_PROBE_ENABLED`、`TUNNEL_CACHE_PROBE_SCHEDULER`、`TUNNEL_CACHE_PROBE_SCAN_INTERVAL`、`TUNNEL_CACHE_PROBE_MIN_INTERVAL`、`TUNNEL_CACHE_PROBE_MAX_INTERVAL`、`TUNNEL_CACHE_PROBE_TIMEOUT`、`TUNNEL_CACHE_PROBE_BACKOFF_MIN`、`TUNNEL_CACHE_PROBE_BACKOFF_MAX`、`TUNNEL_CACHE_PROBE_CONCURRENCY`、`TUNNEL_CACHE_PROBE_RATE`、`TUNNEL_CACHE_PROBE_MAX_DOWNLOAD`、`TUNNEL_CACHE_NOT_FOUND_RECHECK`、`TUNNEL_CACHE_NOT_FOUND_CONFIRMATIONS`。

Stale：`TUNNEL_CACHE_SERVE_STALE_ON_ERROR`、`TUNNEL_CACHE_ALLOW_STALE_ON_500`、`TUNNEL_CACHE_MAX_STALE`。

Admin / 观测：`TUNNEL_CACHE_ADMIN_ENABLED`、`TUNNEL_CACHE_ADMIN_LISTEN`、`TUNNEL_CACHE_ADMIN_TOKEN_FILE`、`TUNNEL_CACHE_METRICS`、`TUNNEL_CACHE_X_CACHE_HEADER`、`TUNNEL_CACHE_REDACT_HOST`。

规则来源：`TUNNEL_CACHE_RULES`、`TUNNEL_CACHE_RULES_FILE`、`TUNNEL_CACHE_HOSTS`、`TUNNEL_CACHE_PATH_PREFIXES`、`TUNNEL_CACHE_PATHS`、`TUNNEL_CACHE_EXTENSIONS`、`TUNNEL_CACHE_METHODS`、`TUNNEL_CACHE_TTL`、`TUNNEL_CACHE_GRACE`、`TUNNEL_CACHE_KEEP`、`TUNNEL_CACHE_IGNORE_NO_CACHE`、`TUNNEL_CACHE_ANONYMOUS_ONLY`、`TUNNEL_CACHE_CLOUDFLARE_TTL`。

该清单与 `cache/env.go` 现有读取集合一致（`cache/env.go:54-265`）。新增变量必须先更新本清单，才能计入 payload source。

### 3.2 请求规则

```text
Requested =
    hasCachePayloadSource
    || (enabledOpt.Set && enabledOpt.Value == true)

MergedEnabled =
    enabledOpt.Value, if enabledOpt.Set
    false,           otherwise
```

### 3.3 三态

| 状态 | 条件 | Engine | 行为 |
| --- | --- | --- | --- |
| 未请求 | 无 payload source，且无显式 true | nil | 原版 passthrough |
| 有效但关闭 | 有 payload source，合并 `Enabled=false` | 非 nil | 不缓存；sampler 可运行 |
| 初始化失败 | 解析/校验/Store 失败 | nil | D55 WARN；passthrough |

### 3.4 显式 false 场景

| 场景 | 结果 |
| --- | --- |
| 仅 `TUNNEL_CACHE_ENABLED=false` | 未请求，Engine=nil |
| 主配置 `cache.enabled: false` | 请求但关闭，Engine 保留 |
| 主配置有规则，env 设置 false | 请求但关闭，Engine 保留 |
| 主配置 true，env false | env 覆盖，关闭 |
| 独立文件 `enabled: false`，env true | env 覆盖，开启 |
| 独立文件 `enabled: true`，env false | env 覆盖，关闭 |
| 显式 true，没有规则 | `config_invalid`，Engine=nil |
| 有 payload source，未设置 enabled | 默认关闭，Engine 保留 |

**优先级依据**：`Enabled` 是普通字段，按 §2.2 层序解析（Default < Main < Standalone < Env）。CLI 只选择文件，不参与字段覆盖；因此“CLI 文件”的 `enabled` 属于 Standalone 层，env 设置总是胜出。

---

## 4. 主配置 `cache:` 的捕获与解析

### 4.1 捕获

在 `config/configuration.go`（补丁 0002）增加：

```go
type Configuration struct {
    // ...
    Cache yaml.Node `yaml:"cache" json:"-"`
}
```

- `json:"-"` 避免影响 ingress JSON 解码（`ingress_subcommands.go:123,140`）。
- `yaml.Node` 是已知字段，严格模式第二遍不再误报 unknown field（`config/configuration.go:420-430`）。
- 未提供 `cache:` → `Kind == 0`。
- `cache: {}` → `Kind == MappingNode`、`len(Content) == 0`。
- `cache: null` → `Kind == ScalarNode`、`Tag == "!!null"`。
- `cache: false` / `cache: []` → 非 MappingNode。

### 4.2 解析顺序（不变量）

```text
Configuration.Cache
    → Kind == 0 ? 未提供，返回空层
    → validateCacheNode（拒绝 alias / merge key / 重复键 / null / 大写键）
    → yaml.Marshal(已验证节点)
    → yaml.Decoder.KnownFields(true)
    → ConfigLayer
```

**只有通过 `validateCacheNode` 的节点才允许 Marshal。** 该顺序消除跨子树 alias 的序列化问题。

`ParseYAMLLayer([]byte)` 保持现有契约；新增 `ParseYAMLNodeLayer(*yaml.Node)` 供主配置使用。

### 4.3 错误边界

| 错误 | 归属 | 行为 |
| --- | --- | --- |
| 主配置整体 YAML 非法 | Cloudflared | fail-fast，保持原行为 |
| 顶层重复 `cache:` | Cloudflared | 主配置解码错误，fail-fast |
| `cache:` 内部重复键 | Cache | D55 降级 |
| `cache:` 内部 alias / merge key | Cache | D55 降级 |
| `cache:` 内部 null / 非法类型 | Cache | D55 降级 |
| `cache:` 未知字段 | Cache | D55 降级 |
| 独立缓存文件不可读/非法 | Cache | D55 降级 |
| env 值非法 | Cache | D55 降级 |
| Store 初始化失败 | Cache | `store_init_failed`；不注入半初始化 Engine |

### 4.4 输入结构（主配置 vs 独立文件）

两种入口接收的输入**结构不同**，必须明确，不能含糊：

| 入口 | 输入 | 说明 |
| --- | --- | --- |
| `ParseYAMLNodeLayer(*yaml.Node)` | `Configuration.Cache`，即 `cache:` 的**值节点** | 不带 `cache:` 包装层 |
| `ParseYAMLLayer([]byte)` | 独立缓存文件的**完整文档** | 其契约：顶层取 `cache:` 键，其他顶层键忽略，空输入为空层（`cache/layer.go:230-265`；`cache/yaml.go:209-211`）。**调用前必须叠加 §4.5 的入口校验**，不得静默忽略未知顶层键或扁平写法；空输入的处理以 §4.5 为准（D43：视为 `{}`） |

因此两者等价的输入形如：

```yaml
# 主配置 config.yml
cache:
  enabled: false
  rules: []
```

```yaml
# 独立缓存文件（必须带 cache: 包装）
cache:
  enabled: false
  rules: []
```

CFG-006 **不改变**独立文件的 `cache:` 包装格式；扁平写法（顶层直接 `enabled: false`）在本设计中不构成有效 Cache 配置，也不得被新增解析入口悄悄接受。

独立文件入口必须额外做有效性校验，**不得直接把文件内容交给 `ParseYAMLLayer`**（它会静默忽略未知顶层键与扁平写法）。详见 §4.5。

### 4.5 独立文件的有效性边界（CFG6-13）

实测基线（修订前实现；Go 1.27.4，`.build/2026.12.0` 临时探针，现已删除）：

| 文件内容 | 现状 `ParseYAMLConfig` | `ParseYAMLLayer` |
| --- | --- | --- |
| 0 字节 | `CFG-007`（EOF） | `<nil>`（空层） |
| 仅空格 / 仅 LF / 仅 CRLF / 仅单独 CR | `CFG-007`（EOF） | `<nil>` |
| 仅空白且含 TAB | `CFG-007`（语法错误：`found character that cannot start any token`） | `<nil>` |
| 仅注释（`# ...`） | `CFG-007`（EOF） | `<nil>` |
| `---` | `<nil>`（被接受） | `CFG-007`（must be a mapping） |
| `{}` | `<nil>` | `<nil>` |
| `cache: {}` | `<nil>` | `<nil>` |
| 只有未知顶层键（`foo: bar`） | `CFG-007`（unknown field） | `<nil>`（静默忽略） |
| YAML 语法错误 | `CFG-007` | `CFG-007` |

目标行为（CFG6-13，按 D43 第 4 条对齐）。**有效 YAML 文档 ≠ 必须包含 `cache:` 节点**：`---` 与 `{}` 是合法文档但不带 `cache:`；空内容按 D43 视为 `{}`。

| 文件内容 | 目标 |
| --- | --- |
| 0 字节 | **接受**，等价于 `{}`，空 `ConfigLayer`（D43 第 4 条） |
| 仅 ASCII 空格 `0x20` / LF `0x0A` / CR `0x0D`（含 CRLF、单独 CR、及其组合） | **接受**，等价于 `{}`（D43 第 4 条） |
| 仅空白且含 TAB（空格/LF/CR/TAB 组成） | **不属空内容**，交给 YAML 解析；按实测结果为 `CFG-007` |
| 仅注释（`# ...`） | `CFG-007`（入口显式判定，不依赖 `ParseYAMLLayer` 的 EOF→空层） |
| `---` | 接受，空层（短路，不调用 `ParseYAMLLayer`） |
| `--- # comment` / `---` + `...` | 接受，空层（文档根为 null） |
| `...`（单独）或 `...` 后接内容 | `CFG-007`（YAML 语法错误，非空文档） |
| `{}` | 接受，空层 |
| `cache: {}` | 接受，空层且算配置来源 |
| 只有未知顶层键 | `CFG-007`（保持 `KnownFields` 严格性） |
| 扁平写法（顶层 `enabled: true`） | `CFG-007` |
| YAML 语法错误 | `CFG-007` |

空白定义（可执行规则，避免扩大 D43 适用范围）：

- **空内容**：文件字节全部属于 `{0x20, 0x0A, 0x0D}`（含长度为 0）。实测：仅空格、仅 LF、仅 CRLF、仅单独 CR、以及它们的混合均被 YAML 视为“无文档”（当前返回 EOF，目标映射为空层）。
- **仅空白且含 TAB 的输入不属于空内容**：交给 YAML 解析，按实测结果为 `CFG-007`。**不新增“任意位置出现 TAB 就拒绝”的全局规则**：非空 YAML 中的 TAB 仍按现有 YAML 解析器与 Cache 校验规则处理。
- **不得用 `strings.TrimSpace` 判定空文件**：它会剔除 TAB、VT、FF、NBSP 等字符，把非法输入误判为空。
- **仅注释文件必须在入口显式判定为 `CFG-007`**（例如“解析后无实际文档但输入含非空字节”）；不得将“解析器返回 EOF”一律转换为空层，否则注释文件会被误接受。

边界说明：

- 空文件只影响**独立文件层**：得到一个空 `ConfigLayer`，不提供任何字段；`standaloneCacheFileSelected` 仍为真（§3.1），因此它仍是一个 payload source（与“文件不存在/未选择”不同）。
- **新旧入口语义必须一致**（方案 2）：`ParseYAMLConfig`（供 `CLOUDFLARED_CACHE_CONFIG` 与 `FromEnv`）与新 standalone 严格入口必须对同一输入给出相同结果；不得出现“旧路径报 `CFG-007`、新路径得到空层”的双契约。

**不得把 `cache: {}` 与空文件混为一谈**：前者明确提供了空 Cache 节点，后者没有提供文档但按 D43 等价于 `{}`。`---`、`{}`、空文件都是合法输入且不包含 `cache:` 节点；它们作为已选中的 standalone 来源仍计入 `standaloneCacheFileSelected`（§3.1）。

实现约束：空内容由唯一 helper 判定（§4.6），两条解析路径各自使用；`---` 等空文档在入口处短路；顶层键严格性与顶层结构校验不变；主配置节点解析（§4.2）与独立文件解析不得因“想兼容”而混同。

严格入口的行为表（与 §5.2.1 一致）：

| 输入 | 严格入口结果 |
| --- | --- |
| 0 字节 / 仅 `0x20`/`0x0A`/`0x0D` | 接受（唯一 helper 判定，§4.6），等价于 `{}` |
| `---` | 接受，**直接返回空 `ConfigLayer`**，不再交给 `ParseYAMLLayer` |
| `--- # comment` / `---` + `...` | 接受，空层（文档根为 null） |
| `...`（单独）或 `...` 后接内容 | `CFG-007`（YAML 语法错误） |
| `{}` | 接受，空 `ConfigLayer` |
| `cache: {}` | 接受，正常解析 |
| 只有未知顶层键（`foo: bar`） | `CFG-007` |
| 扁平写法（顶层 `enabled: true`） | `CFG-007` |
| 仅空白且含 TAB | 交 YAML 解析；实测 `CFG-007`，不新增全局 TAB 规则 |
| 仅注释（`# ...`） | `CFG-007`（入口显式判定） |
| YAML 语法错误 | `CFG-007` |

`---` 必须**短路处理**：`ParseYAMLLayer` 对它返回 `CFG-007`（must be a mapping），所以仅靠前置校验不够，入口必须先识别空文档并返回空层。

#### 4.5.1 与 D43 第 4 条的偏差：修实现，不改决策

D43（Accepted）第 4 条：**空缓存配置文件视为 `{}`**。当前实现的 `ParseYAMLConfig` 对 0 字节返回 `CFG-007`，与 D43 不一致；仓库内也没有测试断言该条。

因此 CFG6-13 **选择 D43 的方向**：空文件（严格按上述字节定义）接受为空层。这是修复实现与已接受决策的偏差，**不是修改 D43**，也无需新增覆盖 D43 的 ADR。

实施采用**方案 2（统一新旧入口）**：

- `ParseYAMLConfig` 自身处理空内容（返回等价于 `{}` 的空配置），而不是只在新 standalone 入口短路；这样 `CLOUDFLARED_CACHE_CONFIG` 旧路径、`FromEnv`、`FromEnvLayer` 与新入口不会产生双契约。
- `FromEnv` / `FromEnvLayer` 不得对同一输入给出相反结果；保留 `FromEnv` API 只是兼容调用方，不意味着保留旧语义。
- 仅统一“空内容”一项；未知字段、未知顶层键、扁平写法与 YAML 语法错误的严格性保持不变（TAB 仅影响“是否属于空内容”的判定）。

### 4.6 空内容判定与返回类型（接口契约）

- **唯一权威实现**：单一 helper（例如 `isEmptyCacheYAML(data []byte) bool`），条件为字节全部属于 `{0x20, 0x0A, 0x0D}`（含长度为 0）。**生产实现只允许这一处字节判定**；不得在入口或其他位置复制，也不得用 `strings.TrimSpace`。测试可用输入样例验证 helper 行为，但不得复写判定算法。
- **旧路径 `ParseYAMLConfig([]byte) (Config, error)`**：先调用该 helper；为真时返回等价于 `{}` 的配置（`DefaultConfig()` 应用结果），不报错；非空内容沿用现有严格解码，仅注释仍按现有 `CFG-007` 返回。
- **新 standalone 入口（返回 `ConfigLayer`）**：同样先调用该 helper；为真时返回空 `ConfigLayer`，再按 §5.2.1 的空文档 / 无文档 / 正常解析顺序处理。
- **返回类型转换**：两条路径共享同一判定结果，各自构造自己的返回类型（`Config` / `ConfigLayer`）；不得由 `Config` 反推 `ConfigLayer`，也不为共享判定引入第三种返回类型。
- **`FromEnv` / `FromEnvLayer`**：env 空白语义一致（§3.1：trim 后空=未设置）；独立文件的空内容语义只由上述 helper 承担（`FromEnv` 直读旧文件路径时经由 `ParseYAMLConfig` 共享），不得各自实现。
- **新 `Setup` 链路**：只在阶段 A 读取一次独立文件；不得再经 `FromEnv` 读取同一文件（§5.2.2）。

---

## 5. Env 与独立文件的 layer 化

### 5.1 现状

- `cache.FromEnv` 直接构造 `Config`，未使用 `ConfigLayer`（`cache/env.go:42-265`）。
- `CLOUDFLARED_CACHE_CONFIG` 目前走 `ParseYAMLConfig`（`cache/env.go:67-86`）。
- `ConfigLayer`/`ParseYAMLLayer` 已存在，但未接入 env（`cache/layer.go:70-279`）。

### 5.2 设计

解析入口与职责严格分开：

```text
主配置 cache: 值节点
  → ParseYAMLNodeLayer(*yaml.Node)      # §4.2 顺序
  → MainConfigLayer

独立缓存文件完整文档
  → 严格入口校验（空内容由唯一 helper 判定（§4.6）；空文档短路；仅注释 → `CFG-007`；其余交给 `ParseYAMLLayer`）
  → ParseYAMLLayer([]byte)
  → StandaloneFileLayer

TUNNEL_CACHE_* 环境变量
  → FromEnvLayer（或等价函数）
  → EnvLayer

MainConfigLayer
  → StandaloneFileLayer（读取 + 严格入口解析）
  → 跨来源冲突检查（CFG-004）
  → EnvLayer
  → applyLayer → 一次 Validate
```

- `ParseYAMLNodeLayer` **只**用于主配置 `cache:` 值节点，不得用于文件。
- `ParseYAMLLayer` **不单独**承担独立文件契约：它接受空输入、忽略未知顶层键，必须前置严格入口校验。
- 统一用 `applyLayer` 合并；不保留第二套合并逻辑。

#### 5.2.1 独立文件严格入口的职责

该入口（名称为实现细节，例如 `ParseStandaloneFileLayer`）必须按以下顺序执行，**顺序不可交换**（分类依据为 `yaml.v3` 实测）：

| 顺序 | 判断 | 结果 |
| --- | --- | --- |
| 1 | 字节仅由 `0x20`/`0x0A`/`0x0D` 组成（含 0 字节） | 空 `ConfigLayer` |
| 2 | 文档根为 null（`---`、`# c` + `---`、`--- # c`、`---` + `...`） | 空 `ConfigLayer`（不调用 `ParseYAMLLayer`） |
| 3 | 无文档（`node.Kind == 0`，如仅 `# c`） | `CFG-007` |
| 4 | YAML 语法错误（如单独 `...`、以 `...` 开头） | `CFG-007` |
| 5 | 其他：文档根为映射 → 正常解析；根为非映射 → `CFG-007` | 见下 |

第 5 步必须包含：

1. **保留顶层严格性**：未知顶层键 → `CFG-007`（对齐现有 `KnownFields`），不得因分层解析而放宽。
2. **顶层结构校验**：顶层必须是映射，只允许 `cache:` 键；扁平写法（顶层直接 `enabled: true`）不接受；`{}`/`cache: {}` 得到空层。
3. **保留节点校验与错误归属**：走现有 `validateCacheNode`（重复键 / alias / merge key / null / 大写键）与 `KnownFields` 解码，错误仍归 Cache 层（D55），不得重新分类。

注意：

- 第 3 步只吸收“无文档”的情形；含注释但随后有有效 `cache:` 文档的输入属第 5 步，正常解析，**不得因为存在注释而拒绝**。
- **`...` 单独出现不是空文档**：实测 `yaml: did not find expected node content`，属第 4 步 → `CFG-007`；只有 `---`（可后接 `...`）才是第 2 步的空文档。

TAB 仅影响“是否属于空内容”的判定（含 TAB 的空白输入交 YAML 解析，实测为 `CFG-007`）；**不新增“任意位置含 TAB 即拒绝”的全局规则**，非空文档中的 TAB 按既有解析与校验规则处理。

具体输入/输出契约见 §4.5。

#### 5.2.2 `FromEnv` 兼容性（任务拆分时必须闭合）

- `FromEnvLayer` **不再处理** `CLOUDFLARED_CACHE_CONFIG`：该变量已前移到阶段 A 文件选择（§2.1）。
- 现有 `FromEnv` 保留为兼容包装（API 与 `CLOUDFLARED_CACHE_CONFIG` 直读不变），但**语义与新链路一致**：空内容一律按 D43 视为 `{}`，不得保留旧差异；新 `Setup` 链路不经由它加载独立文件，避免重复加载。
- 空文件语义统一落在 `ParseYAMLConfig`（方案 2），因此新旧路径共享同一契约；不得在入口层各自另写一套空文件判断。
- 任务拆分须列出 `FromEnv` / `Requested` 的全部调用方（含测试），并明确：哪些迁到新链路、哪些保留旧行为、旧包装是否会与阶段 A 重复读取同一文件。
- 同一文件不得被两个入口同时解析；若保留旧包装，需保证它不参与新链路。

#### 5.2.3 跨来源冲突检查的职责与顺序

CFG6-12 的来源级互斥需要跨阶段信息，必须显式归属：

- **责任方**：`Setup` 内的来源编排层（collector / assembler），**不是** `FromEnvLayer`。后者只接触 env，看不到阶段 A 的选择结果；若由它负责，会造成职责穿透或重复实现。
- **输入**：阶段 A 的 `standaloneFileSelected`（`--cache-config` 或 `CLOUDFLARED_CACHE_CONFIG` 非空）、env 原始键值中的三种规则来源（simple 变量集合 / `TUNNEL_CACHE_RULES` / `TUNNEL_CACHE_RULES_FILE`）。
- **env 内部互斥**仍由 EnvLayer 解析器负责（与现有 `FromEnv` 一致），既有行为与测试不变。
- **顺序**：
  1. 解析 MainConfigLayer；
  2. 读取并解析 StandaloneFileLayer（含 §5.2.1 严格入口）；
  3. standalone 成功后才做跨来源 CFG-004 检查；
  4. 解析 EnvLayer（含 env 内部互斥）；
  5. 全部成功后 `applyLayer`；
  6. 一次 `Validate`。
- **错误优先**：standalone 的读取/解析错误先于 CFG-004 返回（保持现有 `env.go` 中文件错误提前 return 的行为与 §2.2 首错原则）；不得为了“提前发现冲突”而改变该顺序。
- **互斥不依赖内容**：检查只看 `standaloneFileSelected` 与 env 规则来源是否存在，不解析文件内容（§5.3.2）。
- **被 CLI 覆盖的 env 选择器**不参与选择，也不单独触发冲突检查（§5.3.2 规则 5）。

### 5.3 CFG-004 边界

#### 5.3.1 现有契约（事实）

- 需求文本（`docs/requirements.md` CFG-004）只要求：“简单规则变量与 `TUNNEL_CACHE_RULES` 同时设置时返回 CFG-004 错误；全局存储/观测变量对两者都生效”。
- 现有实现比需求文本更宽（`cache/env.go:58-66,232-256`）：
  - `TUNNEL_CACHE_RULES` / `TUNNEL_CACHE_RULES_FILE` / `CLOUDFLARED_CACHE_CONFIG` 三者互斥；
  - simple 规则变量与上述任一来源互斥。
- 该宽边界已被测试固定：`TestFromEnvMultipleSources`、`TestFromEnvYAMLConflictSimple`（`cache/env_test.go`）。
- **判定粒度是“来源存在”，不是“解析后的内容”**：`hasYAML` 仅由 `CLOUDFLARED_CACHE_CONFIG` 非空决定（`cache/env.go:56`），58-66 行只看 `hasYAML` 与其它来源是否同时为真，232-256 行也只在 `case hasYAML` 下检查 `simpleSet`，不读取文件内容或其中的 `rules`。
- 因此，分层模型下 `CLOUDFLARED_CACHE_CONFIG` 只作文件选择器，不作为字段配置来源；其内容作为 StandaloneFileLayer 参与合并。但这**不取消规则来源互斥**：独立文件**来源**整体参与规则来源冲突判定，与文件是否包含 `rules` 无关（§5.3.2）。

#### 5.3.2 分层模型下的边界（CFG6-12，裁决：保留规则来源互斥）

概念拆分：

| 概念 | 成员 | 作用 |
| --- | --- | --- |
| 文件选择器 | `--cache-config`、`CLOUDFLARED_CACHE_CONFIG` | 只决定独立文件路径，不提供字段值 |
| 字段配置来源 | 主配置 `cache:`、独立文件内容、`TUNNEL_CACHE_*` 字段 | 参与 `ConfigLayer` 合并 |
| 规则配置来源 | 主配置 `rules`、独立文件 `rules`、`TUNNEL_CACHE_RULES`、`TUNNEL_CACHE_RULES_FILE`、simple 规则变量 | 提供 rules 内容；不拼接，按层整体替换 |
| 规则冲突判定来源 | env 规则变量（simple / `RULES` / `RULES_FILE`）、独立文件**来源**（不论内容） | 仅用于 CFG-004 判定；与“是否真的含 rules”无关 |

**关键区分**：文件选择器不是字段配置层；但独立文件**来源**整体是规则冲突判定来源，即使内容不含 `rules` 也参与判定。CLI 选择了独立文件，不意味着可以绕过它与环境变量规则来源之间的互斥。

规则：

1. env 层内部互斥（保持现有 CFG-004）：simple ↔ `TUNNEL_CACHE_RULES`；simple ↔ `TUNNEL_CACHE_RULES_FILE`；`TUNNEL_CACHE_RULES` ↔ `TUNNEL_CACHE_RULES_FILE`。
2. 独立文件**来源**与 env 规则来源互斥（拒绝，保持现有行为）：只要独立文件被选中（`CLOUDFLARED_CACHE_CONFIG` 非空或 `--cache-config` 非空），**无论文件内容是否包含 `rules`**，与 simple 规则变量、`TUNNEL_CACHE_RULES`、`TUNNEL_CACHE_RULES_FILE` 共存均报 CFG-004。互斥按来源存在判定，不按解析后的字段内容判定。
3. 独立文件与非规则 env 标量字段可合并：`MAX_SIZE`、`DISK_PATH`、`DEFAULT_TTL`、`PROBE_*` 等按层覆盖，env 优先。
4. 主配置 `rules` 与更高层规则可共存：独立文件层或 EnvLayer 整体替换主配置 rules（D43），不报 CFG-004。
5. CLI 选中文件时，被覆盖的 `CLOUDFLARED_CACHE_CONFIG` 不参与文件选择，也不因它自身存在而触发冲突检查（冲突只由生效的规则来源触发）。
6. 永不因非规则字段（标量）报 CFG-004。
7. rules 仍整体替换：高优先级 rules 覆盖低优先级，显式空列表清空，不改为追加。
8. `TUNNEL_CACHE_TTL` / `GRACE` / `KEEP` 继续按现有 `simpleSet` 身份处理（`cache/env.go:220-230`）：即使被当作全局默认使用，与独立文件来源或其它规则来源共存仍报 CFG-004；CFG-006 不重新定义其语义，如需改为可合并的全局标量必须另立决策。

组合裁决表：

| 组合 | 处理 |
| --- | --- |
| 独立文件（无论是否含 `rules`） + simple 规则环境变量 | 拒绝，CFG-004（来源级互斥） |
| 独立文件（无论是否含 `rules`） + `TUNNEL_CACHE_RULES` | 拒绝，CFG-004（来源级互斥） |
| 独立文件（无论是否含 `rules`） + `TUNNEL_CACHE_RULES_FILE` | 拒绝，CFG-004（来源级互斥） |
| 独立文件 + env 标量字段（如 `TUNNEL_CACHE_MAX_SIZE`） | 允许，按层合并，env 优先 |
| `TUNNEL_CACHE_RULES` + simple 规则环境变量 | 拒绝，CFG-004 |
| `TUNNEL_CACHE_RULES` + `TUNNEL_CACHE_RULES_FILE` | 拒绝，CFG-004（保持现有互斥） |
| 主配置规则 + 独立文件规则 | 允许，独立文件层整体替换主配置 rules |
| 主配置规则 + env 规则来源 | 允许，EnvLayer 整体替换主配置 rules |
| 独立文件 + `CLOUDFLARED_CACHE_CONFIG` | CLI 选择器优先；被覆盖的 env 选择器不参与选择 |

允许的配置（不得报 CFG-004）：

```yaml
# /etc/cloudflared/cache.yml，由 CLOUDFLARED_CACHE_CONFIG 选中
cache:
  enabled: true
  rules:
    - name: static
```

```text
CLOUDFLARED_CACHE_CONFIG=/etc/cloudflared/cache.yml
TUNNEL_CACHE_MAX_SIZE=2GiB
```

结果：`standalone` 提供 `enabled`/`rules`，`env` 覆盖 `max_size`。

拒绝的配置（必须报 CFG-004）：

```text
CLOUDFLARED_CACHE_CONFIG=/etc/cloudflared/cache.yml
TUNNEL_CACHE_PATH_PREFIXES=/assets/
```

同理，上例中的 `TUNNEL_CACHE_PATH_PREFIXES` 换成 `TUNNEL_CACHE_RULES` 或 `TUNNEL_CACHE_RULES_FILE` 也应拒绝；即使独立文件来自 `--cache-config`，结论相同。

**关键**：上述拒绝与文件内容无关。独立文件只含标量字段（例如 `cache: {enabled: true}`）而不含 `rules` 时，只要该来源被选中，仍与 env 规则来源互斥（对齐现有实现）。空文件/空白文件的合法性问题属 CFG6-13，见 §4.5。

#### 5.3.3 对既有契约的影响

本裁决是**兼容性约束**，不是取消跨来源互斥，因此不改变现有实现行为：

- 现有规则来源互斥（simple ↔ 各 rules 来源、`TUNNEL_CACHE_RULES` ↔ `TUNNEL_CACHE_RULES_FILE`）全部保留；
- 现有允许的组合（独立文件 + 标量 env，如 `MAX_SIZE`）也保持；
- 因此 `TestFromEnvMultipleSources`、`TestFromEnvYAMLConflictSimple` 的预期**不变**，不得删除或放宽这些测试。

需同步的只有文本与补充测试（不属于本阶段）：

- `docs/requirements.md` CFG-004 文本已按本裁决同步（来源级互斥 + `TTL`/`GRACE`/`KEEP` 身份）；这是**文本对齐，不是行为变更**。
- 新增允许组合的测试（独立文件 + `TUNNEL_CACHE_MAX_SIZE`，断言 env 覆盖文件值），以及拒绝组合的逐行测试（见 §7.1 第 9 项）。

独立文件的有效性（空文件/空白/`---`/未知顶层键）不属于 CFG6-12，已单列为 CFG6-13，见 §4.5。

尚未获得编码授权；实现阶段必须严格按本节的组合表执行。

---

## 6. 日志脱敏

### 6.1 问题

`logClientOptions`（`cmd/cloudflared/tunnel/configuration.go:64-116`）：

- 遍历 `c.FlagNames()` 输出所有 flag 值；
- 遍历 `os.Environ()` 中所有包含 `TUNNEL_` 的变量并原样输出；
- 仅对 credentials/token 类脱敏。

因此 `TUNNEL_CACHE_RULES`、`TUNNEL_CACHE_RULES_FILE`、`TUNNEL_CACHE_DISK_PATH` 以及新增的 `--cache-config` 路径会进入 Info 日志。

### 6.2 设计

- `TUNNEL_CACHE_` 前缀的环境变量值显示为 `*****`。
- `--cache-config` flag 值显示为 `*****`。
- 不为了脱敏而扩大 `CLOUDFLARED_CACHE_CONFIG` 的日志展示范围（当前不在 `TUNNEL_` 循环内）。
- 非 Cache 的 `TUNNEL_*` 保持原有行为。
- 改动位于 `cmd/cloudflared/tunnel/configuration.go`（补丁 0005 白名单内）。

### 6.3 测试

- `TUNNEL_CACHE_RULES` / `_FILE` / `DISK_PATH` 不出现在 Info 日志。
- `--cache-config` 路径不出现在 Info 日志。
- 非 Cache `TUNNEL_*` 仍按原行为输出。
- 现有 `TestLogClientOptionsRedactsAllowedMail` 保持通过。

---

## 7. 测试计划（设计）

### 7.1 来源与优先级

1. Default / main / standalone file / env 两两覆盖标量字段（标量字段不含 simple 规则变量，后者按第 7 项处理）；**CLI 不是字段层，不存在“CLI 覆盖字段”的测试**。
2. 文件选择器优先级：`--cache-config` > `CLOUDFLARED_CACHE_CONFIG`；`--cache-config ""` 视为未设置（§7.7）。
3. CLI 选中的文件内容作为 StandaloneFileLayer 参与合并，**仅与 env 标量字段按层覆盖（env 优先）**；独立文件**来源**与 env 规则来源互斥，与文件是否含 `rules` 无关（§5.3.2）。
4. CLI 选中文件读取/解析失败 → D55，不回退 env 文件路径。
5. 显式 `enabled` 优先级场景（§3.4 全部行）：尤其断言「独立文件 false + env true → 开启」与「独立文件 true + env false → 关闭」。
6. rules 整体替换；空列表清空；未设置继承；主配置规则可被独立文件规则整体替换。
7. 规则来源互斥：standalone **来源**（无论是否含 `rules`）vs simple / `TUNNEL_CACHE_RULES` / `TUNNEL_CACHE_RULES_FILE` 一律 CFG-004；`TUNNEL_CACHE_RULES` vs simple、`TUNNEL_CACHE_RULES` vs `TUNNEL_CACHE_RULES_FILE` 保持。**非规则字段（`MAX_SIZE` 等）允许跨层合并，永不因这些字段报 CFG-004**。
8. 空白 env 值：空字符串与纯空白均视为未设置，不覆盖低优先级值、不构成 payload source；非空但非法值仍按 D55 降级。
9. 规则来源冲突全矩阵（对齐 §5.3.2，逐行一个用例）：
   - simple + `TUNNEL_CACHE_RULES` → `CFG-004`
   - simple + `TUNNEL_CACHE_RULES_FILE` → `CFG-004`
   - `TUNNEL_CACHE_RULES` + `TUNNEL_CACHE_RULES_FILE` → `CFG-004`
   - standalone + simple → `CFG-004`
   - standalone + `TUNNEL_CACHE_RULES` → `CFG-004`
   - standalone + `TUNNEL_CACHE_RULES_FILE` → `CFG-004`
   - standalone（不含 `rules`）分别与 simple、`TUNNEL_CACHE_RULES`、`TUNNEL_CACHE_RULES_FILE` 共存 → 均仍 `CFG-004`
   - standalone 为空文件（0 字节/仅空白）时：与 env 标量共存 → 允许合并；与 simple / `RULES` / `RULES_FILE` 共存 → 仍 `CFG-004`（来源仍为已选中）
   - CLI 选中文件 + env 规则来源 → `CFG-004`
   - standalone + 标量 `TUNNEL_CACHE_MAX_SIZE` → 成功，env 覆盖文件值
   - CLI 覆盖 env 文件选择器 + env 标量 → 成功，env 覆盖文件值
   - `TUNNEL_CACHE_TTL`/`GRACE`/`KEEP` 仍计入 simpleSet 冲突
10. 跨层 rules 替换：主配置 rules + 独立文件 rules → 独立文件整体替换；主配置 rules + EnvLayer rules → EnvLayer 整体替换；两者均不报 CFG-004，并与显式空列表清空一并断言。
11. 独立文件有效性（§4.5）：0 字节、仅空格、仅 LF、仅 CRLF、仅单独 CR、空格/LF/CR 混合、仅空白且含 TAB、含 TAB 的非空文档（如 `\tcache: {}`）、仅注释、`---`、`--- # comment`、`---` + `...`、`...`（单独）、`...` 后接有效文档、注释 + `---`、注释 + 有效 `cache:` 文档、`{}`、`cache: {}`、未知顶层键、扁平写法、语法错误各一个用例。断言：
   - 空内容（仅 `0x20`/`0x0A`/`0x0D`）得到空层，且与 `{}` 的 `ConfigLayer` 逐字段相等；与 main/env 合并后结果不变（空层不提供字段）；
   - `ParseYAMLConfig` 与新 standalone 入口对同一输入结果一致（方案 2，不得双契约）；
   - `---`、`--- # comment`、`---` + `...` → 空层（短路，不调用 `ParseYAMLLayer`）；
   - 仅注释 → `CFG-007`（不因 `ParseYAMLLayer` 返回空层而被接受）；
   - `...`（单独）或 `...` 后接内容 → `CFG-007`（语法错误，非空文档）；
   - 注释 + `---` → 空层；注释 + 有效 `cache:` 文档 → 正常解析，不得因注释被拒绝；
   - 仅空白且含 TAB → `CFG-007`（交给解析器的实测结果）；
   - 未知顶层键、扁平写法、语法错误 → `CFG-007`。

### 7.2 主配置节点

1. 无 `cache:` → 不作为 payload source。
2. `cache: {}` → payload source，空层，请求但关闭。
3. `cache: null` / `false` / `[]` → D55 配置错误。
4. 嵌套重复键 → D55。
5. 大写键 → D55。
6. alias 指向 `cache:` 子树外 anchor → D55，且不得因单独 Marshal 改变错误分类。
7. merge key `<<: *anchor` → D55。
8. 未知字段（顶层） → D55。
9. `rules` 内部未知字段 → D55。
10. 顶层重复 `cache:` → Cloudflared 主配置 fail-fast。

### 7.3 主配置与独立文件等价性

同一份 Cache 配置内容按 §4.4 的对应结构分别通过主配置 `cache:` 与独立 Cache YAML 解析后，`ConfigLayer` 必须等价。比较对象是 **`ConfigLayer` 的每个 `Optional`（`Set` 与 `Value`）**，不是合并后的 `Config`——否则显式 `false` 与 unset 的差异会被掩盖：

- 每个 `Optional` 字段的 `Set` 与 `Value`；
- 空列表（`Set=true, Value=[]`）与未设置（`Set=false`）的区别；
- 显式 `false` 与未设置的区别；
- 嵌套结构（defaults / stale / probe / admin / observability）；
- 未知字段拒绝（顶层与 `rules` 内部）；
- 重复键、alias、merge key、null 的拒绝行为与错误归属；
- rules 的顺序与内容。

测试需成对构造同一语义的两份输入，并断言两层逐字段相等。

### 7.4 D55 与三态

1. 主配置整体 YAML 错误 → fail-fast。
2. `cache:` 子树错误 → Cache 禁用，Tunnel 继续。
3. 低优先级来源错误即使被高优先级覆盖，仍然失败。
4. Store 初始化失败 → 不注入 Engine。
5. 未请求 / 有效关闭 / 初始化失败的 Engine 与 Proxy 行为。

### 7.5 日志

见 §6.3。

### 7.6 多来源错误确定性

1. 来源解析顺序固定为 main → standalone → env；首个失败来源决定 D55 `reason` 与 `field`，结果必须可重复。
2. 多个来源同时非法时，仍然只是 Cache 降级，Tunnel 不 fail-fast（主配置整体 YAML 错误除外，见 §4.3）。
3. 高优先级来源合法、低优先级来源非法时，最终仍为 D55 降级，reason 指向低优先级来源的错误。
4. env 层内部多错误继续按现有第一段错误规则归因（见独立清理阶段对 `ClassifyConfigError` 的锚定化），不得因本阶段改动而变化。

### 7.7 文件选择器边界

覆盖 §2.1 矩阵全部六行，重点是最后一行：CLI 路径不可读时按 D55 降级，**不得回退**到 `CLOUDFLARED_CACHE_CONFIG` 指定的路径。

---

## 8. 补丁与实现边界

| 位置 | 用途 | 约束 |
| --- | --- | --- |
| `config/configuration.go`（0002） | `Cache yaml.Node` | 仅增加字段；不改通用 YAML 解码行为 |
| `cmd/cloudflared/tunnel/configuration.go`（0005） | 传递来源、日志脱敏 | 不改变 Cloudflared 原有日志级别/格式 |
| `cmd/cloudflared/tunnel/cmd.go`（0006） | `--cache-config` flag | 只加 flag；不改 Tunnel 生命周期 |
| `cache/*` | `ParseYAMLNodeLayer`、env layer、来源模型、`Setup` | 不 import 上游内部包；不新增依赖 |

禁止：

- 修改 `cmd/cloudflared/flags/flags.go`（白名单外）。
- 修改 `ingress`、`connection`、`cfio`、`stream`、`websocket`、Tunnel/QUIC/TLS 核心。
- 新增上游测试文件。
- 在 tunnel 层实现第二套字段合并。

---

## 9. 实施顺序（未来，未授权）

1. ✅ 维护者批准 CFG6-01 至 CFG6-13（2026-12-15，ADR D56）：CFG6-12 保留规则来源互斥，独立文件与标量 env 可合并；CFG6-13 `---` 接受、空文件按 D43 视为 `{}`、新旧入口统一。
2. 编写 CFG-006 测试计划与实施任务拆分（未授权）。
3. 实现 `ParseYAMLNodeLayer`、env layer、来源模型和 `Setup` 合并（未授权）。
4. 接入 `Configuration.Cache` 与 tunnel 接线。
5. 实现日志脱敏。
6. 增加 `--cache-config` flag。
7. 执行完整验证与独立审查。

**当前不授权第 3 步及以后。**（第 1 步已于 2026-12-15 完成，见 D56。）

---

## 10. 参考

- `cache/layer.go`：ConfigLayer、applyLayer、ParseYAMLLayer、validateCacheNode。
- `cache/env.go`：Requested、FromEnv。
- `cache/setup.go`：D55 降级与三态。
- `config/configuration.go`：Configuration、ReadConfigFile。
- `cmd/cloudflared/tunnel/configuration.go`：prepareTunnelConfig、logClientOptions。
- `cmd/cloudflared/cliutil/handler.go`：ConfiguredAction / altsrc。
- yaml.v3：`Node.Decode`（无 KnownFields）、`Decoder.KnownFields`。
