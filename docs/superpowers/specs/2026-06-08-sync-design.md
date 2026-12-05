# sync 模块设计文档

**日期**：2026-06-08（初版）/ 2026-06-10（迁移到数据库后端后重写）/ 2026-09-16（同步入口收敛到 Web）
**状态**：实现稿

## 一、功能设计

### 1.1 功能概述

sync 模块负责本地 HOME 目录（`~/.groot/`）与数据库 `shared_resources` 表之间的"集群共享配置"双向镜像同步，通过 Web 工作空间面板的同步对话框暴露给用户（HTTP 端点 `/web/sync/diff`、`/web/sync/push`、`/web/sync/pull`，Web 侧设计详见 [web-sync 设计文档](2026-09-14-web-sync-design.md)）。

它的存在是为了在多实例集群部署下（MySQL / PostgreSQL 模式），让所有节点共享同一份 `agents/` 资源（各 Agent 的 `agent.md`、`skills/`、`mcp/`）——本地编辑后推送到数据库，新节点或落后节点从数据库拉取远端最新版镜像到本地。

仅在 MySQL / PostgreSQL 模式下可用；SQLite 模式下所有同步操作统一返回 `ErrSyncDisabled`。

### 1.2 同步资源白名单

只有以下根路径的资源参与 sync：

| 路径 | 类型 | 说明 |
|---|---|---|
| `agents/` | 目录 | 全部 Agent 的定义目录，含每个 Agent 的 `agent.md`、`skills/`、`mcp/` |

明确排除（黑名单语义）：

- `bootstrap.yaml` — 含数据库凭据，按节点本地维护
- `groot.db` — SQLite 数据库文件，不参与同步
- `logs/` — 日志，按节点隔离
- 任何根目录之外的路径

### 1.3 路径校验规则（`ValidateSyncPath`）

接受用户输入的相对路径（相对于 `homeDir`），按下列规则依次校验：

1. **空路径** → `sync: empty path`
2. **路径遍历防护**：路径中含 `..` → `sync: path traversal not allowed: %q`
3. **白名单根校验**：路径必须等于某个白名单根，或以 `<root>/` 为前缀，否则 `sync: path %q is not in sync whitelist`
4. **skill 目录原子性**：禁止直接操作 skill 目录内的单个文件；必须以整个 skill 目录为单位同步：
   - `agents/{name}/skills/{skill}/{file...}`（段数 ≥ 5，首段为 `agents`，第三段为 `skills`）→ 拒绝
   - 报错示例：`sync: path "agents/groot/skills/weather/SKILL.md" is inside a skill directory — operate the skill directory instead (e.g. "agents/groot/skills/weather")`

绝对路径不会通过白名单根前缀检查，自然被拒绝。

### 1.4 SyncManager 接口

```go
type SyncManager interface {
    Push(paths []string) error
    Pull(paths []string) error
    Diff(paths []string) (DiffResult, error)
    CleanTmpResidue(paths []string) error
}
```

#### 1.4.1 构造与可用性判定

```go
func NewSyncManager(homeDir string, r repo.ResourceRepo) SyncManager
```

仅以 `r == nil` 作为禁用判据：

- `r == nil` → 返回 `disabledSyncManager`，所有方法返回 `ErrSyncDisabled`
- `r != nil` → 返回可用的 `localSyncManager`

[`repofactory.NewRepos`](../../../internal/repo/repofactory) 在 SQLite dialect 下把 `Resource` 字段绑定到 [`resourcelocal.New(homeDir)`](../../../internal/repo/resourcelocal/resource.go)（落本地文件系统的实现），在 MySQL/PostgreSQL dialect 下绑定到 [`resourcedb.New(...)`](../../../internal/repo/resourcedb/resource.go)。同步入口使用 `Repos.SyncResource`：SQLite 模式下它为 nil，`NewSyncManager` 返回 `disabledSyncManager`，Web 端点统一回 409 `sync_disabled`。

#### 1.4.2 ErrSyncDisabled

```go
var ErrSyncDisabled = errors.New("sync: 仅在 MySQL/PostgreSQL 模式下可用 — 请在 bootstrap.yaml 中配置 database 节")
```

#### 1.4.3 paths 参数

`paths` 为相对路径列表（相对 `homeDir`），传 `nil` 或空切片表示"操作全部白名单根"。

`paths` 不做"类别目录展开"——目录整体交给 `ComputeDiff`，由它递归扫描双侧（local 与 remote）的并集，否则会漏掉只在远端存在的子项。

### 1.5 DiffResult 结构与语义

```go
type DiffResult struct {
    Added    []string // 本地有，远端没有
    Modified []string // 双侧都有但 size 或 content_hash 不同
    Removed  []string // 远端有，本地没有
    Same     []string // 一致
}
```

**语义恒定**：`Added` / `Removed` 始终以"本地 vs 远端"为锚，与操作方向无关。展示层（`BuildWebDiff`）据此把差异折成面向 Web 面板的扁平清单（见 §1.10）。

`IsEmpty()` 仅看 `Added + Modified + Removed`，`Same` 不参与判断。

### 1.6 Diff 算法（`ComputeDiff`）

输入：`r repo.ResourceRepo, localBase string, paths []string`
输出：`DiffResult`

对每个 path：

1. **本地侧 walk**（`walkLocalFiles`）
   - `os.Stat(absPath)`：不存在则返回空 map（不报错）
   - 文件：直接收录，但 `*.tmp` 文件**全链路过滤**（diff/push/pull 一律不视作可同步对象，因为它们是 sync 自身原子写中转的临时产物）
   - 目录：`filepath.WalkDir` 递归收录所有非目录、非 `*.tmp` 的文件
   - 对每个本地文件读取内容并计算 SHA-1（`crypto/sha1`），同时记录 size

2. **远端侧 list**
   - `repo.List(ctx, rel)` 拿到 `[]*ResourceEntry`，每条含 `Path` / `Size` / `ContentHash` / `UpdatedAt`
   - `ErrNotFound` 视为空切片

3. **集合比较**
   - 双侧文件按相对路径建 map，相对路径统一用 `/` 分隔（`filepath.ToSlash`）
   - 仅本地存在 → `Added`
   - 仅远端存在 → `Removed`
   - 双侧都存在：
     - `localInfo.size != remote.Size` → `Modified`
     - `localInfo.hash != remote.ContentHash` → `Modified`
     - 否则 → `Same`

**判等维度：size + content_hash（SHA-1 hex 40 字符）**。mtime 仅作为远端资源的"新旧"参考字段保留显示，不参与判等。

### 1.7 path 约定

- **远端 path**：相对 `~/.groot/` 的路径，如 `agents/groot/agent.md`、`agents/qa/skills/lint/run.sh`、`agents/groot/mcp/search.json`。直接作为 `shared_resources.path` 主键值，**大小写敏感**（MySQL 通过 `utf8mb4_bin` 保证；PG 默认敏感）
- **本地路径**：`filepath.Join(localBase, filepath.FromSlash(rel))`，按 OS 分隔符
- **相对路径键**：`filepath.Rel(localBase, path)` 后 `filepath.ToSlash`，永远用 `/` 分隔

### 1.8 push 流程

`Push(paths) error`：

1. `resolveSyncPaths(paths)` 校验白名单
2. `ComputeDiff` 计算差异
3. 推送 `Added`：`pushOne` 写远端
4. 推送 `Modified`：`pushOne` 写远端
5. 删除 `Removed`：`repo.Delete(ctx, path)`，`ErrNotFound` 视为成功（幂等）

#### 1.8.1 pushOne 流程

```go
func (m *localSyncManager) pushOne(ctx context.Context, rel string) error {
    localPath := filepath.Join(m.homeDir, filepath.FromSlash(rel))
    content, err := os.ReadFile(localPath)
    if err != nil { return ... }
    return m.repo.Put(ctx, &repo.Resource{
        Path:    rel,
        Content: content,
        Size:    int64(len(content)),
    })
}
```

`pushOne` 只填 `Path` / `Content` / `Size` 三个字段，`ContentHash` / `ContentType` / `UpdatedAt` 由调用 `repo.Put` 时透传零值（[sync.go:124](../../../internal/sync/sync.go) → [resourcedb/resource.go:31](../../../internal/repo/resourcedb/resource.go)）。`SHA1Hex` helper 在 `resourcedb` 包中以 `SHA1Hex(content)` 暴露，但当前 push 链路未调用。

### 1.9 pull 流程

`Pull(paths) error`：

1. `resolveSyncPaths(paths)` 校验
2. **`cleanTmpFiles`**（best-effort）：递归删除 `paths` 范围下所有 `*.tmp` 残留。失败时记录但不阻塞 pull
3. `ComputeDiff` 计算差异
4. **Phase A — 写入**（任何中断都保证本地至少有一份完整内容）：
   - `Removed`（远端有 / 本地没有）→ `pullOne` 写本地
   - `Modified`（双侧不同）→ `pullOne` 覆盖本地
5. **Phase B — 删除**（必须严格在 Phase A 全部成功后）：
   - `Added`（本地有 / 远端没有）→ `os.Remove(localPath)`，`os.IsNotExist` 视为成功

Phase A → B 顺序保证："先删后写"中途崩溃的空窗不会出现。

#### 1.9.1 pullOne 流程

```go
res, _ := m.repo.Get(ctx, rel)
localPath := filepath.Join(m.homeDir, filepath.FromSlash(rel))
writeAtomic(localPath, res.Content)   // tmp+rename
```

`writeAtomic` 实现：

```
os.MkdirAll(dir(localPath), 0755)
tmp := localPath + ".tmp"
os.Remove(tmp)                          // 清理孤儿 tmp
open(tmp, O_WRONLY|O_CREATE|O_TRUNC, 0644)
write(data) → sync() → close()          // 失败任意一步删 tmp 后返回
os.Rename(tmp, localPath)
```

写失败时清理 tmp 文件；rename 失败时保留 tmp 等待下次 pull 清理（CleanTmpResidue / cleanTmpFiles）。

`writeAtomic` 完成后不修改本地 mtime——diff 比对维度为 size+SHA-1，本地 mtime 不参与判等。

#### 1.9.2 *.tmp 全链路语义

| 阶段 | 行为 |
|---|---|
| pull 启动前 | `cleanTmpFiles` 删除 `paths` 范围所有 `*.tmp` |
| diff 扫描 | `walkLocalFiles` 跳过 `*.tmp`（不计入 `Added/Modified`） |
| push | 同上，`*.tmp` 永远不会被推到远端 |
| pull 写入 | tmp 仅作为单文件 rename 中转，rename 后立即消失 |

### 1.10 展示层（`BuildWebDiff`）

`BuildWebDiff(d DiffResult) WebDiffView` 把 `DiffResult` 折成按路径升序的扁平清单，面向 Web 同步对话框展示：

- `Added` → 状态 `"A"`（本地有，远端无有效记录）
- `Modified` → 状态 `"M"`（双侧都有但内容不同）
- `Removed` → 状态 `"D"`（远端有，本地无）
- `Same` 不进入结果——面板只展示需要决策的条目

每条记录附带 `RemoteDeleted`（远端存在删除标记，说明该文件是被他人删除的而非本地新建）、`RemoteUpdatedAt`（远端记录更新时间，毫秒）与 `NeedsRestart` 标记。

#### 1.10.1 重启提示判定

变更路径满足以下条件之一即为"需重启"（`needsRestart`）：

- `path` 为 `agents/{name}/agent.md`
- `path` 以 `agents/{name}/mcp/` 前缀开始（含 `agents/{name}/mcp` 本身）
- `path` 为 `agents/{name}`（整个 Agent 目录新增或删除）

`agents/{name}/skills/...` 下的变更不需要重启，下一次请求即生效。

任意条目命中时 `WebDiffView.NeedsRestart` 为 true，由前端在拉取完成后提示用户重启服务。

### 1.11 错误约定

| 错误 | 来源 | 处理 |
|---|---|---|
| `ErrSyncDisabled` | `r == nil` 时调用 `disabledSyncManager` 任意方法 | HTTP 层统一映射为 409 `sync_disabled` |
| `sync: empty path` / `path traversal` / `not in whitelist` | `ValidateSyncPath` | HTTP 层映射为 400 `invalid_request`，提示路径非法 |
| `sync: path %q is inside a skill directory` | 同上 | 提示用户改用整个 skill 目录 |
| `sync push %s: ...` / `sync pull %s: ...` | pushOne/pullOne 包装 | 透传底层 `repo.Put/Get/Delete` 错误 |
| `repo.ErrNotFound`（推送删远端、拉取删本地） | 幂等场景 | 视为成功，不返回错误 |

### 1.12 安全约束

- 路径遍历：拒绝任何含 `..` 的输入
- 白名单：只接受 `SyncableResourceRoots` 范围内的路径
- skill 目录原子性：拒绝直接操作 `agents/<name>/skills/<skill>/<file>`
- 权限：sync 操作不修改文件 mode，拉取写入新文件统一为 `0644`，新建目录 `0755`
- 凭据隔离：数据库凭据从 bootstrap.yaml 加载，sync 模块不直接读该文件

### 1.13 文件结构

```
internal/sync/
├── sync.go         SyncManager 接口、disabledSyncManager、localSyncManager、push/pull 流程
├── diff.go         DiffResult、ComputeDiff、walkLocalFiles
├── webview.go      WebDiffEntry/WebDiffView、BuildWebDiff、重启提示判定
├── resource.go     SyncableResourceRoots、ValidateSyncPath、isDirectSkillFile
├── resolver.go     ResolveLocalPaths（辅助函数，当前主链路未直接使用）
└── *_test.go       单元测试

internal/api/handler/
└── sync.go         SyncHandler：/web/sync/diff|push|pull 三个端点的 HTTP 绑定层
```

#### 1.13.1 resolver.go 的当前定位

`ResolveLocalPaths` 提供"类别目录展开为子项列表"的能力（`skills` → `skills/weather`、`skills/translator`...），是一个独立的辅助函数。`Push/Pull/Diff` 链路调用的是 `resolveSyncPaths`（仅校验，不展开），递归展开交给 `ComputeDiff` 内部的 walker（`walkLocalFiles` + `ResourceRepo.List`）处理。`ResolveLocalPaths` 不参与主 sync 流程，仅自带单元测试覆盖。

### 1.14 可观测性

- 不写日志文件、不接入 message 模块
- 错误通过 `error` 链路向上层传递，由 HTTP 绑定层（`internal/api/handler/sync.go`）统一映射为状态码与业务 status 值

## 二、迭代说明

### 2.1 2026-09-16：同步入口收敛到 Web

- **移除**：`groot push` / `groot pull` / `groot diff` 三个 CLI 子命令（`internal/cmd/push.go`、`pull.go`、`diff_cmd.go` 及 `cmd/groot/main.go` 中的注册与 `openSyncRepo`）
- **移除**：CLI 渲染层 `RenderDiff` / `FormatDiff`（`internal/sync/render.go`）
- **移除**：`sync.ConfirmContinue` 交互确认（`groot user reset` 的确认逻辑改为 `internal/cmd` 包内实现）
- **调整**：重启提示判定 `needsRestart` 迁移到 `webview.go`，语义不变
- **保留**：`SyncManager` 接口与全部同步语义（白名单、diff 算法、Phase A→B、`*.tmp` 过滤等），Web 端点 `/web/sync/*` 是唯一入口

### 2.2 2026-06-10：迁移到数据库后端

历史版本基于 MinIO 对象存储 + size+mtime 容差实现，文档详见 [`archive/2026-06-08-sync-design.md`](archive/2026-06-08-sync-design.md)。本版相对上一版的差异：

#### 持久化抽象

- **新增**：sync 模块走 `repo.ResourceRepo` 接口（`Put` / `Get` / `Stat` / `List` / `Delete`）
- **退役**：`storage.Storage` 接口在 sync 模块内的全部使用；`internal/storage/` 整包退役
- **新增**：`internal/repo/resourcedb/` 实现 `ResourceRepo`（数据库后端），`internal/repo/resourcelocal/` 实现本地文件系统占位

#### 数据载体

- **调整**：远端从 MinIO bucket 内的对象迁移到 `shared_resources` 表中以 `path` 为主键的行
- **调整**：远端内容存储从 MinIO 对象字节流迁移到 `shared_resources.content`（MySQL `LONGBLOB` / PG `BYTEA`）；任意字节流（含可执行二进制）原样存储
- **新增**：`shared_resources.content_hash` 列存 SHA-1 hex（40 字符）
- **新增**：`shared_resources.size` / `updated_at` 列冗余存放，避免反复 `LENGTH(content)`

#### Diff 比对

- **调整**：判等维度从"size + mtime ± 1s 容差"改为"size + SHA-1 hex"
- **退役**：`mtimeTolerance = time.Second` 常量及相关比较逻辑
- **退役**：push/pull 完成后 `os.Chtimes(localPath, mtime, mtime)` 锚定本地 mtime 的步骤——hash 比对天然免疫时钟漂移

#### 配置入口

- **退役**：`env.yaml` 中的 `minio` 节
- **新增**：`env.yaml` 中的 `database` 节决定后端
- **调整**：`ErrSyncDisabled` 错误信息更新为 `"sync: 仅在 MySQL/PostgreSQL 模式下可用 — 请在 env.yaml 中配置 database 节"`

#### 命令措辞

- 当前 `RenderDiff` 的输出措辞仍沿用 `HOME → MinIO` / `MinIO → HOME` / `HOME ↔ MinIO`，与底层后端从 MinIO 迁移到数据库的事实存在偏差，但不影响功能正确性
- diff 中性分组的 header 仍写为 `Modified (size or mtime differs)`；实际比对维度是 size + content_hash，header 文案与判等维度存在偏差

#### 保留不变

- SyncManager 接口的 `Push` / `Pull` / `Diff` / `CleanTmpResidue` 方法签名
- 白名单根 `SyncableResourceRoots`、路径遍历防护、skill 目录原子性约束
- `*.tmp` 全链路过滤语义
- push / pull / diff 三种渲染输出 schema
- 重启提示仅 pull 输出
- CLI `-y/--yes` 跳过确认
- Phase A → Phase B 顺序保证

### 2.3 统一 Agent 机制（2026-12-03）

详见 [统一 Agent 机制设计文档](2026-12-03-unified-agent-design.md)。

- **调整**：同步白名单由 `config.yaml` / `skills/` / `subagents/` / `mcp/` / `GROOT.md` 收敛为单一根 `agents/`；各 Agent 的定义、skill 与 MCP 都在 `agents/{name}/` 下。
- **调整**：skill 目录原子性规则改为 `agents/{name}/skills/{skill}/{file...}`。
- **调整**：重启提示判定改为 `agents/{name}/agent.md`、`agents/{name}/mcp/` 与 `agents/{name}` 目录本身；`agents/{name}/skills/` 变更不需要重启。
- **移除**：`config.yaml` 同步条目；节点本地配置 `bootstrap.yaml` 不参与同步。
