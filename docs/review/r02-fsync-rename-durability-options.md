# R-02：fsync / rename durability 决策材料

- 状态：**决策材料 / 选项分析**，不是决策，也不构成编码授权。
- **2026-12-12 状态：** D52 已冻结默认 `none`、可选 `sync`、Linux-only 平台范围。本文件保留分析历史，不再作为未决项。
- 基线：`cf55a72d1a414d03c46c296703402f161406e163`。
- 关联：`docs/architecture.md` §8.2；`docs/requirements.md` STORE-002/004、LIFE-002/003；T4 计划 R-02。
- 本轮边界：只新增本文件；不修改 `architecture.md`、决策登记册、PD 状态、三份 T4 文档；不写代码、不提交、不推送。

> 方法：先查本地 `references/`（Nginx/Varnish/Caddy/Souin 浅克隆）。**本地 `references/nginx` 等目录在本工作区为空（未填充）**，故按优先级改为查阅官方公开资料，并在下文标注来源。不照搬 NGINX，只回答 R-02 的四个问题。

## 1. 四个问题

### Q1. NGINX 如何用临时文件、`rename`、同步提交缓存对象？

来源：`references/README.md` 记录的 NGINX 提交 `e76b674`，`src/http/ngx_http_file_cache.c`（官方源码，已核对）。

- **单文件对象**：一个缓存对象的所有内容都在**同一个文件**里——固定头（`version/valid_sec/date/last_modified/etag/vary/variant/...`）+ key + body（`ngx_http_file_cache_set_header` 写头，`ngx_http_cache_send` 从 `body_start` 发 body）。**没有独立的 Body 与 metadata 文件。**
- **临时文件 + rename**：写入阶段写临时文件；完成后 `ngx_http_file_cache_update` 调 `ngx_ext_rename_file(&tf->file.name, &c->file.name, &ext)` 把临时文件改名为最终缓存文件。
- **失败清理**：传输未完成时 `ngx_http_file_cache_free` 删除临时文件；启动 loader 跳过带 `.<10 digits>` 后缀的临时文件（`ngx_http_file_cache_add_file`），并跳过 `/temp` 目录。
- **Vary 两段键**：主键查找后，`ngx_http_file_cache_read` 比较请求计算的 `variant` 与头中 `h->variant`，不一致则 `ngx_http_file_cache_reopen` 以 `c->variant` 作为二次键重新打开；`ngx_http_file_cache_update_variant` 处理从二次键回落到主键。
- **关键**：该提交路径**没有对文件或目录做 `fsync`**。NGINX 只依赖 `rename` 的“可见性原子”，不提供掉电持久性保证。

**结论**：成熟做法 = 临时文件 + 原子 `rename` + 失败删临时文件；**不 fsync**。这提供了“不会看到半成品名字”，但不保证崩溃后对象仍在。

### Q2. Body 与 metadata 分别提交时，如何处理崩溃窗口？

本项目与 NGINX 不同：`architecture.md` §8 采用 **Body 独立文件 + metadata 独立 JSON**。因此有**两个 rename**、两段崩溃窗口。安全不变量应是：

> **metadata 存在 ⇒ 对应 generation 的 Body 已完整提交。**

为维持该不变量，**必须先提交 Body，再提交 metadata**（与 §8.2 顺序一致）。崩溃窗口：

| 崩溃点 | 结果 | 恢复处理 |
| --- | --- | --- |
| Body 临时写入中断 | 无最终 Body，无 metadata | 删临时文件 |
| Body 已 rename，metadata 未 rename | 孤儿 Body | 启动删除孤儿 Body |
| metadata 临时写入中断 | 旧 metadata 完好；新 Body 成孤儿 | 保留旧对象，删孤儿 Body |
| 两个 rename 都已执行但未 fsync | 掉电后可能：二者都在 / Body 在 metadata 丢 / 反之 | 启动按长度/SHA-256/配对校验：metadata 缺 Body → 删 metadata；Body 缺 metadata → 删 Body |
| metadata 先于 Body（禁止） | metadata 指向缺失 Body | 不允许该顺序；出现即删 metadata |

要点：
- **`rename` 保证可见性原子，不保证持久性**。未 `fsync` 时，掉电可能让“最终名字”保留而数据只写了一半（若数据未落盘），或让 rename 顺序被重排。因此**必须依赖启动校验（长度 + SHA-256 + Body/metadata 配对）**防止把半成品当有效对象（STORE-004）。
- **无法重排顺序之外的额外保护**：即使不加 fsync，只要“Body 先 rename、metadata 后 rename，且索引只在两者校验通过后注册”，就仍满足“绝不服务半成品”；掉电只会丢缓存条目，不会产生坏对象。
- **两文件 vs 单文件的取舍**：NGINX 单文件只有一个 rename/一个崩溃窗口；本项目两文件多一个窗口，但换来 metadata 单独更新（如 T7 304 更新 Date/Age）而**无需重写 Body**。该取舍应作为显式决策保留。

### Q3. Linux/WSL 下文件 `fsync`、目录 `fsync`、`rename` 各保证什么？

来源：`rename(2)`、`fsync(2)`（man-pages 6.19，Linux）、Go 标准库文档。

- **`rename(2)`**：若目标存在则**原子替换**，“不存在另一个访问者看到目标缺失的时刻”；跨挂载点/文件系统返回 `EXDEV`；失败时“保证目标处仍留有实例”。→ **同文件系统**是原子 rename 的前提。
- **`fsync(fd)`**：把该文件的数据与 inode 元数据刷到存储；阻塞到设备确认。→ 让 **Body/Metadata 内容**落盘。
- **`fsync(dirfd)`**：`fsync(2)` 明确写道：`fsync()` 不保证目录项已落盘，**需要再对目录 fd 显式 fsync**。→ 让 **rename 产生的目录项**落盘。
- **完整持久提交顺序（Linux）**：写临时文件（同文件系统）→ `fsync` 临时文件 → `rename` 到最终名 → `fsync` 父目录。两步对象（Body、metadata）各自执行，并各自 `fsync` 其父目录。
- **WSL**：在 Linux 文件系统（ext4）上语义同 Linux。**若缓存根在 `/mnt/c`（DrvFs）**，rename/fsync 语义不等同原生 Linux，**不承诺**上述保证。应要求缓存根位于 Linux 文件系统。

### Q4. cloudflared 是否需要 Windows 原生支持？

- cloudflared 发布 Windows 构建；但本仓库审计材料（`docs/audits/*`）把“v1 是否只支持 Linux/类 Unix 文件语义，还是必须承诺 Windows”列为**仍待维护者选择**的问题。
- **Go 官方文档（`os.Rename`）**明确：“Even within the same directory, on non-Unix platforms Rename is not an atomic operation.” → 我们的“临时文件 + 原子 rename”模型在 Windows 上**不成立**。
- Go 的 `File.Sync` 在 Unix 走 `fsync(2)`，Windows 走 `FlushFileBuffers`；但目录 fsync 在 Windows 无对应常规语义。

**结论**：在未承诺 Windows 前，不应为 Windows 增加原子性抽象。建议 v1 的持久/原子存储**只承诺 Linux（含 WSL2 Linux 文件系统）**；Windows 上要么禁用缓存（回源透传），要么显式接受“非原子、best-effort”并记录风险。这是**剩余决策**，不在本材料内定案。

## 2. 推荐做法（条件性）

1. **默认持久模式（Linux）：`fsync` + 目录 `fsync`**
   - Body：临时文件（同文件系统）→ `fsync` → `rename` 到 `<...>/<variantHash>/<generation>.body` → `fsync` 其父目录。
   - Metadata：临时文件 → `fsync` → `rename` → `fsync` 其父目录。
   - 顺序：**Body 先、metadata 后**；索引在两者校验（长度 + SHA-256 + 配对）通过后注册。
2. **提供 `durability` 模式**（配置）：
   - `sync`（默认）：上述完整持久提交，抗掉电。
   - `none`（类 NGINX）：只保证 rename 可见性原子，不做 fsync；崩溃后依赖启动校验丢弃不完整对象，接受对象丢失。
3. **启动校验是最终安全网**（无论哪种模式）：校验 schema、长度、SHA-256、Body/metadata generation 配对；任何不一致 → 隔离/删除，不注册索引。
4. **同文件系统强制**：临时文件必须与目标同一文件系统；rename 返回 `EXDEV` 视为内部错误，绝不退化为非原子 copy。
5. **平台策略**：Linux/WSL(ext4) 承诺上述保证；Windows 默认**禁用缓存**（回源），除非维护者另行决定 best-effort。

## 3. 剩余决策（待维护者）

| ID | 决策 | 影响 |
| --- | --- | --- |
| D-R02-1 | 默认 `durability` 模式：`sync` 还是 `none` | 掉电后对象是否保留；性能与写放大 |
| D-R02-2 | Windows：禁用缓存 vs best-effort 非原子 | 是否承诺跨平台；Go `os.Rename` 非原子 |
| D-R02-3 | 是否对 Body 与 metadata 的**两个父目录**都做 `fsync`，以及在哪一步 | 目录项持久性完整性 |
| D-R02-4 | 两文件（Body+JSON）与单文件（NGINX 式 header+body）的取舍 | 崩溃窗口数 vs metadata 单独更新能力（T7） |
| D-R02-5 | `/mnt/c`（DrvFs）是否允许作为缓存根 | WSL 上 rename/fsync 语义不等同 Linux |

## 4. 与现有文档的冲突点（供后续审查）

- `architecture.md` §8.1 的**两文件**模型比 NGINX **多一个 rename 崩溃窗口**；不冲突，但需要在 T4 计划中把“Body 先提交、metadata 后提交、启动配对校验”固化为不变量。
- `architecture.md` §8.2 已给出“fsync 按 durability 配置”但**未定义目录 fsync 与平台假设**；本材料补上这两点，但**未修改** architecture.md。
- R-01（variant-aware 路径）与本材料正交：R-01 决定“路径是否有 variant 维度”，本材料决定“如何持久提交”。

## 5. 明确不做（本轮）

- 不修改 `architecture.md` / 决策登记册 / PD 状态 / 三份 T4 文档。
- 不写 Go 源码/测试/补丁，不提交、不推送，不启动 T4 编码。

## 6. 来源

- NGINX `src/http/ngx_http_file_cache.c`，提交 `e76b6746c92d8b1167f361977032d123f8f92393`（`references/README.md` 记录；本地目录为空，读取自官方 GitHub raw）：`ngx_http_file_cache_update`→`ngx_ext_rename_file`；`ngx_http_file_cache_free` 删临时文件；`ngx_http_file_cache_reopen`/`update_variant`；`set_header` 单文件头+body；无 fsync。
- `rename(2)`、`fsync(2)`：man-pages 6.19（man7.org）。
- Go `os.Rename` 文档注释（`src/os/file.go`，go1.27.0）：“on non-Unix platforms Rename is not an atomic operation”。

## 7. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-11 | 初版：按四个问题核对 NGINX 提交方式、两文件崩溃窗口、Linux/WSL fsync/rename 语义、Windows 原子性；给出条件性推荐与 D-R02-1..5 剩余决策（未裁决，未编码） |
