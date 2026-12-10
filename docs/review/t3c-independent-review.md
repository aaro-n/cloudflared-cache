# T3c 独立只读复审

- 日期：2026-12-10
- 范围：`cache/response_headers.go`、`cache/response_snapshot.go`、`cache/response_headers_test.go`、`cache/response_snapshot_test.go`。
- 方式：独立代理只读审查；未修改工作区。审查前实现已通过 `go test`、`-race`、`vet` 与完整 `./scripts/verify.sh 2026.12.0`。
- 结论：**无 High**；两项 Medium（测试缺口）已修复；六项 Low 已修复、补注释或记录。

## 1. 审查确认

审查者逐项确认：

- 安全门在过滤前执行：`Set-Cookie`、`Content-Encoding`（含空值）、`resp.Uncompressed`、Trailer 无法通过 `Connection` 过滤“洗白”；测试覆盖 `Connection: Set-Cookie` / `Connection: Content-Encoding`。
- `canonicalHeaderCopy` 正确 canonicalize、合并重复键、深拷贝切片，nil 返回空 map。
- `collectConnectionTokens` 正确处理多行、逗号、OWS、大小写、尾逗号/空成员、非法 token。
- 受保护语义字段检查不能被非 canonical key 绕过；源字段存在且过滤后缺失时拒绝。
- Trailer 优先级正确：声明头 → `notAdmissible`；实际条目 → `notAdmissible`；空 non-nil + HTTP/2 → pending；HTTP/1.1 非 chunked → absent；HTTP/3/其他 → `undecidable`。
- 帧格式检查不依赖 Header map：`resp.TransferEncoding`、`Transfer-Encoding` 头、HTTP/2/3 连接专属头、未知协议、CL 头非法/冲突/不一致均被拒绝。
- 204/HEAD/200-203、CL 元数据、Age 删除、Body 不读不关、admission/freshness 不变均正确。
- 无 Engine 接线、无存储/HIT/MISS、无生产日志、无新依赖、未改决策状态。

## 2. 发现与处置

| 编号 | 级别 | 发现 | 处置 |
| --- | --- | --- | --- |
| M1 | Medium | 测试缺口：nil resp、filter 失败到 snapshot 的集成、空/溢出 CL、除 Cache-Control/Vary 外的受保护字段、`Proxy-Connection` 点名受保护字段 | **已补测**：`TestBuildResponseSnapshotInvalidInput`；framing/safety 表新增用例；dynamic 表覆盖全部受保护字段 |
| M2 | Medium | 未测试 stale 保持 stale、`revalidate=true` 原样携带 | **已补测**：`TestBuildResponseSnapshotCarriesFreshness` |
| L1 | Low | HTTP/1.1 trailer 分支在 `buildResponseSnapshot` 中不可达（帧格式门先拒绝 TE） | **已加注释**：保留防御性分支，说明仅用于直接复用 |
| L2 | Low | `buildResponseSnapshot` 与 `filterResponseHeaders` 重复 canonical copy | **接受**：保留 `build` 的 canonical 视图供所有检查使用；多一次拷贝无安全影响 |
| L3 | Low | `filterResponseHeaders` 自身不强制拒绝 Set-Cookie/CE，依赖调用方顺序 | **已加注释**：明确调用方必须先做安全门，过滤不得用于“洗白” |
| L4 | Low | 混合大小写重复键合并时值顺序不确定 | **接受**：真实 Transport 已 canonicalize；成员集合正确，无安全影响 |
| L5 | Low | `Content-Length` 键存在但值为空 slice 时被当作缺失 | **已修复**：先检查 `headerHasKey`，空 slice 判 `content_length_invalid` |
| L6 | Low | qualified `no-cache="field"` 的字段级剥离未实现 | **记录为遗留**：T3a 将 qualified no-cache 当作 unqualified（每次验证），字段只在验证成功后回放；RFC 9111 §3.1 的字段级剥离留待后续决策 |

## 3. 复审后验证

| 检查 | 结果 |
| --- | --- |
| `go test ./cache/...` | 通过 |
| `go test -race ./cache/...` | 通过 |
| `go vet ./cache/...` | 通过 |
| `go test -cover ./cache/...` | 86.9% |
| `./scripts/verify.sh 2026.12.0` | 通过（文件规模仅既有 warning；组装、补丁边界、build、上游相关包测试、race、vet、二进制） |
| 生产日志敏感字段 | 未新增日志 |

## 4. 遗留（非 T3c 范围）

- PD-01、PD-02、PD-12、PD-15、PD-17 状态未改；PD-02 未决期间任何 CE 仍 `undecidable`。
- `resp.Uncompressed=true` 仍拒绝；D42b/PD-02 决定后再放开。
- `trailerPending` 只是候选，T5 必须在 Body EOF 后复查。
- qualified `no-cache` 字段级剥离未实现（见 L6）。
- T3d（Engine 接线）、存储、HIT/MISS、T5/T6/T7 未实现；`X-Forwarded-Proto` 信任边界仍由 PD-15 阻塞，HIT 继续关闭。
