# Trailer observability probe（E-003 实现批准记录 §4.1）

用于确定：在锁定工具链下，源站响应的 Trailer 是否能在 `Transport.RoundTrip`
返回 `http.Response` 的时刻（**读取 Body 之前**）被观察到，覆盖 HTTP/1.1 与
HTTP/2（含“已声明”和“未声明”两种 trailer 形态）。

这是独立探针，不属于 cloudflared，也不是采样器实现。

## 文件与哈希

复制自 `.build/probe-trailer/`，源码未修改；复制后重新计算哈希与原始一致。

| 文件 | sha256 |
| --- | --- |
| `main.go` | `6d2a29d5f0f2fc9b16b28ff14d7de49991cb175d466b7f1abb247c1c64b010b0` |
| `go.mod` | `29e6eb8189819d86dc798a73dd06fc8f870dd0a3bf7952a930a6422eee7870e2` |

## 运行环境

| 项 | 值 |
| --- | --- |
| Go | `go1.27.4 linux/amd64` |
| GOROOT | `/home/li/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64` |
| GOOS / GOARCH | `linux` / `amd64` |
| GOTOOLCHAIN | `go1.27.4` |
| 宿主 | `Linux 6.18.58.1-microsoft-standard-WSL2 x86_64` |

## 运行方式

```sh
GOTOOLCHAIN=go1.27.4 go run .
```

## 测试结果

| 场景 | `RoundTrip` 返回时（未读 Body） | 读完 Body 后 |
| --- | --- | --- |
| HTTP/1.1 有 trailer（已声明） | 非 nil，键存在、值为空 | 键值填充 |
| HTTP/1.1 无 trailer | `nil` | `nil` |
| HTTP/1.1 未声明（`TrailerPrefix`，Content-Length） | `nil` | `nil`（该场景未发送 chunked trailer） |
| HTTP/2 有 trailer（已宣告） | 非 nil，键存在、值为空 | 键值填充 |
| HTTP/2 无 trailer | `nil` | `nil` |
| HTTP/2 未声明（`TrailerPrefix`） | `nil` | 非 nil，键值填充 |

补充：所有场景下 `resp.Header.Get("Trailer")` 均为空（Go 已剥离到 `resp.Trailer`）；
HTTP/1.1 判定还需结合 `resp.TransferEncoding`（见下），不能只看 `resp.Trailer`。

注：上表 “HTTP/1.1 未声明” 场景实际以 `Content-Length` 发送（`transferEncoding` 为空，非 chunked，且无 `Trailer` 头），
因此它覆盖的是"非 chunked 且无 `Trailer` 头 → 无 Trailer"路径。

后续运行时测试（`cache/candidate_test.go` 的 TR-01）补充：HTTP/1.1 强制 chunked 且未声明 Trailer 时，
`RoundTrip` 返回时 `Trailer` 可能为 `nil`，读完 Body 到 EOF 后 trailer 可见。本项目在返回时不消费 Body，
故该情形仍判 `undecidable`。

## 结论（分协议，已修订）

- 通用：`resp.Trailer != nil` → Go 已识别 Trailer 声明并建立元数据映射；不消费 Body 无法确认最终是否实际发送 Trailer 字段，按保守策略归为**非候选**。
- **HTTP/1.1**：
  - `resp.Trailer != nil` → 存在可观察 Trailer 声明/元数据（非候选）。
  - `resp.Trailer == nil` 且 `resp.TransferEncoding` 不含 `chunked` 且 `resp.Header` **不存在** `Trailer` 键 → 按消息格式不存在 Trailer Section → 无 Trailer（可判定）。
  - `resp.Trailer == nil` 且含 `chunked` → **不可判定**（不能证明 Trailer Section 不存在）。
  - `resp.Trailer == nil` 且不含 `chunked`，但 `resp.Header` **存在** `Trailer` 键 → **不可判定**（协议格式异常）。
- **HTTP/2**：`resp.Trailer != nil` → 存在可观察 Trailer 声明/元数据（非候选）；`nil` → **不可判定**（`TransferEncoding` 区分不适用）。
- 任何情况下**不得为判定 Trailer 而消费 Body**；无法可靠判定时归 `undecidable`。
- 检查 `resp.Header` 中的 `Trailer` 必须用**键存在性**（如 `_, ok := resp.Header["Trailer"]` 或 `len(resp.Header.Values("Trailer")) > 0`），不能只判断 `Header.Get("Trailer") != ""`（空值字段也可能存在）。

## 限制

- 仅测试 HTTP/2 over TLS；**h2c（明文 HTTP/2）未单独测试**。
- 对 HTTP/1.1，是否使用 chunked transfer coding 可通过 `Response.TransferEncoding` 观察。未使用 chunked 且 `Response.Header` 无 `Trailer` 字段时，可以依据消息格式判定不存在 Trailer Section；使用 chunked 但 `Response.Trailer == nil`，或非 chunked 但仍有 `Trailer` 头时，仍不可判定。**上述两类场景已由 `cache/candidate_test.go` 的 TR-01/TR-02 运行时测试覆盖；本项目不消费 Body，故返回时仍判 `undecidable`。**
- Go `net/http` 在非 chunked 响应中遇到 `Trailer` 头字段时，会保留该字段于 `Response.Header`，但不填充 `Response.Trailer`。该情况属于协议格式异常，不能仅凭非 chunked 判定为正常无 Trailer；应归入 `undecidable`。本探针未单独覆盖此场景。
- “HTTP/2 已宣告”依赖源站发送 `trailer` 头；真实源站不保证宣告。
- 结果反映 Go 1.27.4 `net/http` 在 `httptest` 服务端下的行为。
