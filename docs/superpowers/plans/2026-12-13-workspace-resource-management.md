# 工作空间资源管理与目录权限实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为工作空间面板补齐 Skill / MCP / Agent / Plugin 四组「新建 + 上传」入口，收紧目录操作权限，隐藏插件基础设施目录，并把 `plugins` 纳入配置同步。

**Architecture:** 后端新增一个整包导入接口（`POST /web/files/import`），服务端先把资源写入目标父目录下的隐藏暂存目录，完成名称、形态与必需文件校验后原子占位目标名并迁入；前端头部改为四组下拉菜单，共用一个上传对话框。目录权限、隐藏规则、重命名/删除与同步范围分别在 `internal/webfiles`、`internal/plugin`、`internal/agent`、`internal/sync` 中实现，前端菜单只是服务端规则的镜像。

**Tech Stack:** Go 1.x（hertz、yaml.v3、eino）、Vue 3 + TypeScript + Element Plus + Pinia、pytest（系统测试由用户运行）。

**Spec:** `docs/superpowers/specs/2026-12-13-workspace-resource-import-design.md`

## Global Constraints

- 所有开发直接在 `master` 工作区进行；不创建分支或 worktree。
- **不执行 git commit / push。** 每个任务末尾用悬空快照记录工作区状态：临时索引 + `git write-tree` + `git commit-tree`，不触碰 HEAD、真实索引与分支。所有改动留在工作区，等用户明确要求再提交。
- 进度账本写在 `.superpowers/sdd/workspace-resource-management/progress.md`（已 gitignore），整体评审通过后删除。
- 不引入新依赖。Go 代码 `gofmt`；每个 `internal/` 包的新增行为必须有 Go 单元测试，测试通过后才进入下一任务。
- 前端无单元测试框架；每个前端任务以 `cd web && npm run build`（含 `vue-tsc`）通过为验证，交互由手工确认。
- 路径规则大小写：受保护/隐藏条目的比较不区分大小写；递归删除的准入（`agents/<name>`、`plugins/<name>`）首段按字面精确匹配。
- 导入限制：单批 ≤ 500 文件、单文件 ≤ 20MB、合计 ≤ 64MB；导出排除 `.` 开头路径、`__pycache__/`、`*.pyc`，Plugin 另排除根下 `models/`。
- 插件同步排除：`plugins/.sdk`、`plugins/.venv`、`plugins/_template`、`plugins/<name>/models/`、`__pycache__/`、`*.pyc`、`.groot-import-*`。

## Review Focus

1. **本机没有 `plugins` 目录时的全量同步**：不能把数据库里的插件记录判为「远端多余」并在推送时删除。Task 9 的 `TestResolveSyncPaths_FullSyncSkipsPluginsWhenMissing` 与 `TestPush_FullSyncWithoutPluginsKeepsRemoteRecords` 锁定。
2. **同名资源的并发/重复导入**：第二次必须 409，不能覆盖第一次。Task 6 的 `TestImport_ExistingTargetConflicts` 与 `TestImport_SecondCallConflicts` 锁定。
3. **导入失败后的残留**：目标位置与 `.groot-import-*` 暂存目录都不能留下半成品。Task 6 的 `TestImport_FailureLeavesNoTargetOrStaging` 锁定。
4. **插件改名/删除时 `plugin.yaml` 缺失或损坏**：操作本身必须成功，权限按默认值生效，不因配置文件问题回滚目录操作。Task 2 的 `TestMigratePermission_MalformedConfig` 与 Task 8 的 `TestFilesHandler_RenamePluginMalformedPermissionConfig` 锁定。
5. **隐藏目录的所有入口**：`plugins/.sdk`、`.venv`、`_template` 不能出现在列表，直接 list/content/download/save/rename/delete/upload 均 404，且不参与同步。Task 1 的 `TestResolver_Hidden_PluginInfrastructure` 与 Task 10 的 `TestIsIgnoredPath_PluginExclusions` 锁定。

---

## File Structure

| 文件 | 责任 |
|---|---|
| `internal/webfiles/resolver.go` | 隐藏规则、文件/目录上传许可 |
| `internal/webfiles/service.go` | 上传目标、重命名/删除规则（agent.md 保护、插件名校验、插件递归删除） |
| `internal/webfiles/import.go` | 导入模型、校验、暂存与发布 |
| `internal/webfiles/scaffold.go` | 四类资源新建（增加 Plugin） |
| `internal/plugin/create.go` / `discover.go` | 插件名规则（新建/改名） |
| `internal/plugin/permission.go` | `plugin.yaml` 权限键迁移与移除 |
| `internal/agent/agent_definition.go` | 导出定义校验 |
| `internal/agent/agent_registry.go` | 忽略 `agents/` 下 `.` 开头目录 |
| `internal/api/handler/files.go` | 导入/新建/上传/改名/删除的 HTTP 绑定与错误映射 |
| `internal/api/router.go` | `/files/import` 路由 |
| `internal/sync/resource.go` / `resolver.go` / `diff.go` / `ignore.go` / `sync.go` / `webview.go` | `plugins` 同步范围、排除项与重启标记 |
| `web/src/components/files/FilePanel.vue` | 四组入口、对话框装配、完成后定位 |
| `web/src/components/files/ImportDialog.vue` | 上传对话框与本地校验 |
| `web/src/components/files/ScaffoldDialog.vue` | 新建对话框（Plugin） |
| `web/src/components/files/FileTree.vue` / `agentPath.ts` | 菜单矩阵与路径规则 |
| `web/src/components/files/agentOptions.ts` | 共享的 Agent 列表与路径解析 |
| `web/src/api/files.ts` / `types.ts` | 导入 API 封装与类型 |
| `web/src/stores/files.ts` | `pluginsAvailable` |
| `web/src/i18n/messages/{zh-cn,en}.ts` | 新文案 |
| `README.md`、`docs/superpowers/specs/2026-09-13-file-panel-design.md`、`tests/TEST_CASES.md`、`tests/python/test_files_api.py` | 文档与系统测试 |

---

### Task 1: 隐藏插件基础设施与上传许可拆分

**Files:**
- Modify: `internal/webfiles/resolver.go`
- Modify: `internal/webfiles/service.go`
- Modify: `internal/webfiles/resolver_test.go`
- Modify: `internal/webfiles/service_test.go`
- Modify: `internal/api/handler/files_test.go`

**Interfaces:**
- Consumes: 无。
- Produces: `func (r *Resolver) Hidden(n string) bool`（扩展规则）、`func (r *Resolver) CanUploadFile(n string) bool`、`func (r *Resolver) CanUploadDir(n string) bool`。删除 `Resolver.CanUpload`。

- [ ] **Step 1: 写失败测试**

在 `resolver_test.go` 增加：

```go
func TestResolver_Hidden_PluginInfrastructure(t *testing.T) {
	r, _ := newResolverForTest(t)
	hidden := []string{
		"plugins/.sdk", "plugins/.SDK/x", "plugins/.venv/bin/python",
		"plugins/_template/app/main.py", "agents/.groot-import-abc/x",
		"plugins/.groot-import-xyz/a.py",
	}
	for _, n := range hidden {
		if !r.Hidden(n) { t.Errorf("Hidden(%q) = false, want true", n) }
	}
	visible := []string{"plugins", "plugins/web_search", "plugins/web_search/app", "agents", "plugins/.sdkx"}
	for _, n := range visible {
		if r.Hidden(n) { t.Errorf("Hidden(%q) = true, want false", n) }
	}
}

func TestResolver_CanUploadFile(t *testing.T) {
	r, _ := newResolverForTest(t)
	allowed := []string{
		"agents/groot/mcp", "agents/groot/skills/my-skill",
		"agents/groot/skills/my-skill/scripts", "plugins/web_search",
		"plugins/web_search/app", "logs",
	}
	for _, n := range allowed {
		if !r.CanUploadFile(n) { t.Errorf("CanUploadFile(%q) = false, want true", n) }
	}
	denied := []string{"", "agents", "agents/groot", "agents/groot/skills", "plugins", "plugins/.sdk"}
	for _, n := range denied {
		if r.CanUploadFile(n) { t.Errorf("CanUploadFile(%q) = true, want false", n) }
	}
}

func TestResolver_CanUploadDir(t *testing.T) {
	r, _ := newResolverForTest(t)
	for _, n := range []string{"plugins/web_search", "plugins/web_search/app"} {
		if !r.CanUploadDir(n) { t.Errorf("CanUploadDir(%q) = false, want true", n) }
	}
	for _, n := range []string{"", "agents", "agents/groot", "agents/groot/mcp", "agents/groot/skills/my-skill", "plugins", "plugins/.venv", "logs"} {
		if r.CanUploadDir(n) { t.Errorf("CanUploadDir(%q) = true, want false", n) }
	}
}
```

在 `service_test.go` 的 `newServiceForTest` 增加 fixture：`mustMkdir("plugins/web_search/app")`、`mustWrite("plugins/plugin.yaml", "")`、`mustMkdir("plugins/.venv/bin")`、`mustMkdir("plugins/_template/app")`。新增 `TestService_List_HidesPluginInfrastructure`：`List("plugins")` 的条目名只能是 `plugin.yaml`、`web_search`、`requirements.txt`（若 fixture 有）。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/webfiles -run 'TestResolver_(Hidden_PluginInfrastructure|CanUploadFile|CanUploadDir)|TestService_List_HidesPluginInfrastructure' -v`
Expected: FAIL（`CanUploadFile`/`CanUploadDir` 未定义；`.sdk` 仍可见）。

- [ ] **Step 3: 实现规则**

`resolver.go`：

```go
func (r *Resolver) Hidden(n string) bool {
	if n == "" { return false }
	segs := strings.Split(n, "/")
	if len(segs) == 1 && strings.HasPrefix(strings.ToLower(n), "groot.db") { return true }
	for _, seg := range segs {
		if strings.HasPrefix(strings.ToLower(seg), ".groot-import-") { return true }
	}
	if len(segs) >= 2 && strings.EqualFold(segs[0], "plugins") {
		switch strings.ToLower(segs[1]) {
		case ".sdk", ".venv", "_template":
			return true
		}
	}
	return false
}

func (r *Resolver) CanUploadFile(n string) bool {
	if n == "" || hasDotDotSegment(n) || r.Hidden(n) { return false }
	segs := strings.Split(n, "/")
	if len(segs) == 1 {
		return !strings.EqualFold(segs[0], "agents") && !strings.EqualFold(segs[0], "plugins")
	}
	switch {
	case strings.EqualFold(segs[0], "agents"):
		if len(segs) == 2 { return false }
		if len(segs) == 3 && strings.EqualFold(segs[2], "skills") { return false }
		return true
	case strings.EqualFold(segs[0], "plugins"):
		return true
	default:
		return true
	}
}

func (r *Resolver) CanUploadDir(n string) bool {
	if n == "" || hasDotDotSegment(n) || r.Hidden(n) { return false }
	segs := strings.Split(n, "/")
	return len(segs) >= 2 && strings.EqualFold(segs[0], "plugins")
}
```

`hasDotDotSegment` 复用现有 `CanUpload` 中的 `"."`/`".."` 检查逻辑。`service.go` 的 `Mkdir` 改用 `CanUploadDir`；`UploadTarget` 在 `strings.Contains(relpath, "/")` 时用 `CanUploadDir`，否则用 `CanUploadFile`。删除 `CanUpload`。

- [ ] **Step 4: 更新既有测试与 fixture**

- `resolver_test.go`：删除/替换 `TestResolver_CanUpload`、`TestResolver_CanUpload_Defensive`。
- `service_test.go`：
  - `TestService_UploadTarget` 的允许目录改为 `agents/groot/mcp`、`agents/groot/skills/my-skill`、`plugins/web_search`、`logs`；新增 `agents`、`agents/groot`、`agents/groot/skills`、`plugins` 返回 `ErrForbidden`。
  - `TestService_Mkdir` 的成功/重复/非法名场景改用 `plugins/web_search`；`agents/groot/mcp` 改为断言 `ErrForbidden`。
  - `TestService_UploadTarget_FileName` 的基准目录改为 `plugins/web_search`。
  - `TestService_UploadTarget_RelPath`：单段仍用 `agents/groot/mcp`；多段基准改为 `plugins/web_search`；新增 `UploadTarget("agents/groot/mcp", "A/sub/note.md", 1)` 返回 `ErrForbidden`。
- `files_test.go` 的 `newFilesHandlerForTest` 增加 `plugins/web_search/app` fixture；`TestFilesHandler_Upload` 的 relpath 用例基准改为 `plugins/web_search`，并增加上传到 `agents/groot/skills` 返回 403 的断言；`TestFilesHandler_UploadPrepare` 基准改为 `plugins/web_search`，并增加基准 `agents/groot/skills` 返回 403。

- [ ] **Step 5: 运行测试**

Run: `gofmt -w internal/webfiles && go test ./internal/webfiles ./internal/api/handler -count=1`
Expected: PASS。

- [ ] **Step 6: 悬空快照**

```bash
SNAP_INDEX=$(mktemp)
GIT_INDEX_FILE=$SNAP_INDEX git read-tree HEAD
GIT_INDEX_FILE=$SNAP_INDEX git add -A
TREE=$(GIT_INDEX_FILE=$SNAP_INDEX git write-tree)
GIT_INDEX_FILE=$SNAP_INDEX git commit-tree "$TREE" -p HEAD -m "snapshot: task 1 hidden dirs and upload split"
rm -f "$SNAP_INDEX"
```

---

### Task 2: 插件名规则与权限键迁移

**Files:**
- Modify: `internal/plugin/discover.go`
- Modify: `internal/plugin/create.go`
- Create: `internal/plugin/permission.go`
- Create: `internal/plugin/permission_test.go`
- Modify: `internal/plugin/create_test.go`、`internal/plugin/discover_test.go`

**Interfaces:**
- Consumes: 现有 `pluginNameRe`、`reservedPluginNames`、`Discover`、`LoadGlobalConfig`。
- Produces:
  - `func ValidPluginName(name string) bool`
  - `func PluginNameConflicts(pluginsDir, name, except string) bool`
  - `func MigratePermission(pluginsDir, oldName, newName string) error`
  - `func RemovePermission(pluginsDir, name string) error`

- [ ] **Step 1: 写失败测试**

`permission_test.go`：

```go
func TestMigratePermission_RenamesKeyAndKeepsComments(t *testing.T) {
	dir := t.TempDir()
	cfg := "# 全局配置\nstartup_timeout: 1m\npermission:\n  old_plugin: chat  # 旧插件\n  other: status\n"
	os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(cfg), 0o644)
	if err := MigratePermission(dir, "old_plugin", "new_plugin"); err != nil { t.Fatal(err) }
	got, _ := os.ReadFile(filepath.Join(dir, "plugin.yaml"))
	if !strings.Contains(string(got), "new_plugin: chat  # 旧插件") { t.Errorf("权限键未迁移或注释丢失: %s", got) }
	if strings.Contains(string(got), "old_plugin:") { t.Errorf("旧键仍存在: %s", got) }
}

func TestMigratePermission_MalformedConfig(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("permission: [\n"), 0o644)
	if err := MigratePermission(dir, "a", "b"); err == nil { t.Error("损坏的 YAML 应返回错误") }
}

func TestRemovePermission(t *testing.T) { /* 写入含 permission 的 yaml，Remove 后键消失，注释保留 */ }
func TestPluginNameConflicts_ExceptSource(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "foo-bar"), 0o755)
	if !PluginNameConflicts(dir, "foo-bar", "") { t.Error("同名应冲突") }
	if PluginNameConflicts(dir, "foo-bar", "foo-bar") { t.Error("排除源自身后不应冲突") }
	if !PluginNameConflicts(dir, "foo_bar", "") { t.Error("-/_ 归一化重名应冲突") }
}
```

`create_test.go` 增加 `TestValidPluginName`：`web-search`、`a1` 为真；`Web`、`_x`、`.x`、`healthz`、`"a/b"`、`""` 为假。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/plugin -run 'Test(ValidPluginName|PluginNameConflicts|MigratePermission|RemovePermission)' -v`
Expected: FAIL（函数未定义）。

- [ ] **Step 3: 实现**

- `discover.go`：新增 `ValidPluginName(name string) bool`（`pluginNameRe.MatchString` 且非保留名）。让 `Discover` 的 `Invalid` 判定复用该函数。
- `create.go`：新增 `PluginNameConflicts(pluginsDir, name, except string) bool`：遍历 `Discover`，跳过 `p.Name == except`，比较 `p.Name == name` 或归一化后相同；`ValidateNewPluginName` 改为调用 `ValidPluginName` + `PluginNameConflicts` + 目标 `os.Stat`。
- `permission.go`：用 `yaml.v3` 的 `yaml.Node` 读取 `plugins/plugin.yaml`；定位根 mapping 的 `permission` key（缺失或文件不存在 → `nil`）；在该 mapping 中查找 `oldName` key，改成 `newName`（若 `newName` 已存在则删除旧 key）；`RemovePermission` 删除 key。写回用 `os.WriteFile(tmp)` + `os.Rename`，保留原文件权限 0644。不要重新序列化整个 `GlobalConfig`，避免丢注释。

- [ ] **Step 4: 运行测试**

Run: `gofmt -w internal/plugin && go test ./internal/plugin -count=1`
Expected: PASS。

- [ ] **Step 5: 悬空快照**

按 Task 1 Step 6 的脚本，`-m "snapshot: task 2 plugin name and permission helpers"`。

---

### Task 3: Agent 定义文件保护、插件递归删除与改名

**Files:**
- Modify: `internal/webfiles/service.go`
- Modify: `internal/webfiles/service_test.go`
- Modify: `internal/api/handler/files_test.go`

**Interfaces:**
- Consumes: `plugin.ValidPluginName`、`plugin.PluginNameConflicts`（Task 2）。
- Produces: 后端行为——任一 `agents/<name>/agent.md` 禁止删除；`plugins/<name>` 可递归删除；插件目录改名按插件名规则校验。

- [ ] **Step 1: 写失败测试**

`service_test.go`：

```go
func TestDelete_AnyAgentDefinitionForbidden(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	if err := svc.Delete("agents/a/agent.md"); !errors.Is(err, ErrForbidden) { t.Errorf("非默认 Agent 的 agent.md 删除应 ErrForbidden, got %v", err) }
	mustExist(t, home, "agents/a/agent.md")
}

func TestDelete_PluginDirRecursive(t *testing.T) {
	svc, home := newServiceForTest(t)
	if err := os.MkdirAll(filepath.Join(home, "plugins/web_search/app"), 0o755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(home, "plugins/web_search/app/main.py"), []byte("x"), 0o644); err != nil { t.Fatal(err) }
	if err := svc.Delete("plugins/web_search"); err != nil { t.Fatalf("Delete plugin: %v", err) }
	mustNotExist(t, home, "plugins/web_search")
	if err := svc.Delete("plugins"); !errors.Is(err, ErrForbidden) { t.Errorf("plugins 根删除应 ErrForbidden, got %v", err) }
}

func TestRename_Plugin(t *testing.T) {
	svc, home := newServiceForTest(t)
	os.MkdirAll(filepath.Join(home, "plugins/foo-bar"), 0o755)
	if err := svc.Rename("plugins/foo-bar", "plugins/Foo"); !errors.Is(err, ErrInvalid) { t.Errorf("非法插件名应 ErrInvalid, got %v", err) }
	if err := svc.Rename("plugins/foo-bar", "plugins/foo_bar"); err != nil { t.Errorf("仅 -/_ 互换的改名应允许, got %v", err) }
	if err := svc.Rename("plugins/foo_bar", "plugins/web_search"); !errors.Is(err, ErrExists) { t.Errorf("与已有插件重名应 ErrExists, got %v", err) }
}
```

`files_test.go`：`TestFilesHandler_DeleteAgent` 增加 `{"path":"agents/bot/agent.md"}` 返回 403；新增 `TestFilesHandler_DeletePlugin`（非空插件目录 200、`plugins` 403）。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/webfiles -run 'Test(Delete_AnyAgentDefinitionForbidden|Delete_PluginDirRecursive|Rename_Plugin)' -v`
Expected: FAIL。

- [ ] **Step 3: 实现**

`service.go`：

- `Delete`：在 `isProtectedPath` 检查之后、`os.Lstat` 之前，对 `n` 与 `real` 各判一次 `isAgentDefinitionFile(...)`，命中返回 `ErrForbidden`。
- 新增：
  ```go
  func isPluginPath(n string) bool // 恰为 plugins/<name>，首段字面 "plugins"
  func isPluginEntry(n string) bool // 恰为 plugins/<name>，首段大小写不敏感
  ```
- `canDeleteRecursively` 增加插件分支：`isPluginPath(n) && real == n`。
- `Rename`：在 `isAgentEntry` 分支之后增加插件分支：
  ```go
  if isPluginEntry(fromN) || isPluginEntry(fromReal) {
      newName := path.Base(toN)
      if !plugin.ValidPluginName(newName) { return ErrInvalid }
      oldName := path.Base(fromN)
      if plugin.PluginNameConflicts(plugin.PluginsDir(s.res.Home()), newName, oldName) { return ErrExists }
  }
  ```
  只对目录生效（`os.Stat(fromAbs).IsDir()`），文件改名不受影响。

- [ ] **Step 4: 运行测试**

Run: `gofmt -w internal/webfiles && go test ./internal/webfiles ./internal/api/handler -count=1`
Expected: PASS。

- [ ] **Step 5: 悬空快照**

按 Task 1 Step 6 的脚本，`-m "snapshot: task 3 agent definition and plugin dir rules"`。

---

### Task 4: Agent 定义校验导出与注册表忽略隐藏目录

**Files:**
- Modify: `internal/agent/agent_definition.go`
- Modify: `internal/agent/agent_registry.go`
- Modify: `internal/agent/agent_definition_test.go`
- Modify: `internal/agent/agent_registry_test.go`

**Interfaces:**
- Produces: `func ValidateDefinition(raw []byte) error`；`listAgentDirs` 跳过 `.` 开头的目录名。

- [ ] **Step 1: 写失败测试**

```go
func TestValidateDefinition(t *testing.T) {
	if err := ValidateDefinition([]byte("---\ndescription: d\n---\nbody")); err != nil { t.Errorf("合法定义不应报错: %v", err) }
	if err := ValidateDefinition([]byte("")); err == nil { t.Error("空定义应报错") }
	if err := ValidateDefinition([]byte("---\ndescription: \"\"\n---\n")); err == nil { t.Error("空 description 应报错") }
}

func TestListAgentDirs_IgnoresDotDirs(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"groot", "bot", ".groot-import-x"} {
		os.MkdirAll(filepath.Join(dir, name), 0o755)
	}
	got := listAgentDirs(dir, logger.NewNop())
	if len(got) != 2 { t.Fatalf("listAgentDirs = %v, want groot/bot", got) }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/agent -run 'Test(ValidateDefinition|ListAgentDirs_IgnoresDotDirs)' -v`
Expected: FAIL。

- [ ] **Step 3: 实现**

- `agent_definition.go`：`func ValidateDefinition(raw []byte) error { _, err := parseAgentDefinition(raw); return err }`。
- `agent_registry.go` 的 `listAgentDirs`：在 `os.Stat` 之前 `if strings.HasPrefix(name, ".") { continue }`。

- [ ] **Step 4: 运行测试**

Run: `gofmt -w internal/agent && go test ./internal/agent -count=1`
Expected: PASS。

- [ ] **Step 5: 悬空快照**

按 Task 1 Step 6 的脚本，`-m "snapshot: task 4 agent definition validation and dot dirs"`。

---

### Task 5: 导入计划与校验

**Files:**
- Create: `internal/webfiles/import.go`
- Create: `internal/webfiles/import_test.go`

**Interfaces:**
- Consumes: `plugin.ValidPluginName`、`plugin.PluginNameConflicts`、`Resolver.Resolve`、`validAgentName`、`scaffoldNameRe`、`validFileName`。
- Produces（同包内，供 Task 6 使用）:
  ```go
  const MaxImportFiles = 500
  const MaxImportTotalSize = 64 << 20
  var ErrPluginsNotInitialized = errors.New("plugins dir not initialized")

  type ImportFile struct { RelPath string; Size int64; Open func() (io.ReadCloser, error) }
  type ImportError struct { Status int; Code, Reason string }
  func (e *ImportError) Error() string

  type importPlan struct {
      kind, name, agent string
      parentRel, targetRel, manifest string
      files []ImportFile // RelPath 已去掉资源根段
      mcpFile *ImportFile
  }
  func (s *Service) planImport(kind, agentName string, files []ImportFile) (*importPlan, error)
  ```

- [ ] **Step 1: 写失败测试**

表驱动 `TestPlanImport_Valid`：

| kind | agent | 文件 | 期望 targetRel |
|---|---|---|---|
| skill | "" | `s/SKILL.md`, `s/scripts/a.py` | `agents/groot/skills/s` |
| mcp | "" | `server.json` | `agents/groot/mcp/server.json` |
| agent | "" | `bot/agent.md`, `bot/mcp/x.json` | `agents/bot` |
| plugin | "" | `web_search/app/main.py`, `web_search/app/__init__.py`, `web_search/requirements.txt` | `plugins/web_search` |

失败用例（每条断言错误类型/`ImportError.Status`）：
- 未知 kind → 400。
- 文件数为 0 或 501 → 400。
- 目录类路径首段不一致、文件在根段（`s`）、重复 RelPath → 400。
- 名称非法：Skill `1s`、Agent `groot`、Agent 32 字符、Plugin `Web`、Plugin `healthz` → 400。
- 缺必需文件（Skill 缺 `SKILL.md`、Agent 缺 `agent.md`、Plugin 缺任一必需文件）→ 400。
- MCP 非 `.json`、两个文件 → 400。
- `agentName` 非空且 kind=agent/plugin → 400。
- 单文件 >20MB、合计 >64MB → 413。
- 排除项：`s/__pycache__/x.pyc`、`s/a.pyc`、Plugin `p/models/w.bin` → 400；Skill `s/models/w.bin` 允许（`models` 只对 Plugin 排除）。
- 目标已存在 → 409（`ErrExists`）。
- `plugins` 目录不存在（kind=plugin）→ `ErrPluginsNotInitialized`。
- 运行时标识冲突：已有 `agents/groot/skills/other/SKILL.md`（frontmatter `name: s`）时导入 `s` → 409；已有 `mcp/other.json`（`"name":"x"`）时导入 `x.json` → 409。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/webfiles -run 'TestPlanImport' -v`
Expected: FAIL（类型未定义）。

- [ ] **Step 3: 实现 `planImport`**

按设计 §1.4.3 的 1–8 步：

- 路径逐段校验：复用 `validFileName`；拒绝以 `.` 开头段（`validFileName` 已做）与重复段。
- 目录类：所有 `RelPath` 首段必须相同；去掉首段后的路径存入 `files`；必需文件按去根后的精确路径比较。
- 排除项：任一段 `__pycache__` 或文件名后缀 `.pyc` 时返回 400；kind=plugin 且去根后的首段为 `models` 时返回 400。
- 名称规则：Skill/MCP 用 `scaffoldNameRe`；Agent 用 `validAgentName`；Plugin 用 `plugin.ValidPluginName` + `plugin.PluginNameConflicts(pluginsDir, name, "")`。
- 所属 Agent：`agentName` 空 → `groot`；校验 `agents/<agent>` 是目录。
- 目标父目录解析与存在性：Skill/MCP 的 `skills`/`mcp` 缺失允许；`agents`、`plugins` 必须存在。
- `os.Lstat(targetAbs)` 已存在 → `ErrExists`。
- 运行时标识唯一：`skillNameInUse(agentDir, name)`、`mcpNameInUse(agentDir, name)`；返回 `ImportError{Status:409, Code:"exists", Reason:"..."}`。
- 本任务实现 `parseSkillFrontmatter(data []byte) (name string, err error)`（供唯一性扫描与 Task 6 内容校验共用）：`strings.TrimSpace` 后必须以 `---` 开头，找到 `\n---` 闭合，闭合前的 YAML 解到含 `Name` 字段的结构体（YAML 键 `name`），`name` 非空。

- [ ] **Step 4: 运行测试**

Run: `gofmt -w internal/webfiles && go test ./internal/webfiles -run 'TestPlanImport' -count=1`
Expected: PASS。

- [ ] **Step 5: 悬空快照**

按 Task 1 Step 6 的脚本，`-m "snapshot: task 5 import planning and validation"`。

---

### Task 6: 导入暂存、内容校验与发布

**Files:**
- Modify: `internal/webfiles/import.go`
- Modify: `internal/webfiles/import_test.go`

**Interfaces:**
- Consumes: `planImport`（Task 5）、`agent.ValidateDefinition`（Task 4）、`mcp.MCPConfig`。
- Produces: `func (s *Service) Import(kind, agentName string, files []ImportFile) (string, error)`。

- [ ] **Step 1: 写失败测试**

`import_test.go` 增加：

- `TestImport_Skill`：提交 `imported-skill/SKILL.md`（frontmatter `name: imported-skill`）与 `imported-skill/scripts/a.py`；断言 `agents/groot/skills/imported-skill/...` 内容正确、返回路径正确、暂存目录不存在。
- `TestImport_MCP`：单文件 `server.json` `{"name":"server","type":"stdio","isActive":false}` 落到 `agents/groot/mcp/server.json`。
- `TestImport_Plugin`：提交 `imported-plugin/app/main.py`、`imported-plugin/app/__init__.py`、`imported-plugin/requirements.txt`；断言落到 `plugins/imported-plugin/`，返回路径正确；`models/w.bin` 与 `__pycache__` 不参与导入。
- `TestImport_Agent`：`bot/agent.md`（`description: d`）+ 文件；断言 `agents/bot/agent.md`、`mcp/`、`skills/` 存在。
- `TestImport_ExistingTargetConflicts`（导入 fixture 已存在的 `my-skill` → `ErrExists`）与 `TestImport_SecondCallConflicts`（连续两次导入 `imported-skill` → 第二次 `ErrExists`，第一次内容不变）。
- `TestImport_FailureLeavesNoTargetOrStaging`：Skill 缺 frontmatter / MCP `name` 为空 / Agent `description` 为空；断言目标不存在，目标父目录下没有 `.groot-import-*`。
- `TestImport_StaleStagingCleaned`：在父目录建 `.groot-import-old` 并把 mtime 设为 25 小时前，导入后旧目录消失、新资源存在。
- `TestImport_SkillFrontmatter`：`SKILL.md` 无 frontmatter、未闭合、YAML 非法、`name` 为空 → 400 `ImportError`。
- `TestImport_MCPValidation`：`type` 非法；`isActive=true` 的 stdio 缺 `command`；sse 缺 `baseUrl`；`isActive=false` 允许空 `command`。
- `TestImport_CreatesMCPParent`：`agents/groot/mcp` 缺失时导入成功并创建目录。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/webfiles -run 'TestImport' -v`
Expected: FAIL（`Import` 未定义）。

- [ ] **Step 3: 实现**

按设计 §1.4.3 的 9–14 步与 §1.4.6：

- 父目录 `MkdirAll`（Skill/MCP）。
- 暂存：`os.MkdirTemp(parentAbs, ".groot-import-")`；目录类在暂存内建 `<name>/` 并写文件；MCP 写 `<name>.json`。
- 内容校验：调用 Task 5 的 `parseSkillFrontmatter`；Agent 调 `agent.ValidateDefinition`；MCP 解析 `mcp.MCPConfig` 并校验 `name`、`type`、活动字段、`Validate()`。
- 占位与发布：
  - 目录类：`os.Mkdir(targetAbs, 0755)`；再把暂存内容迁入。Skill 最后迁 `SKILL.md`，Agent 最后迁 `agent.md`；插件先迁 `app/__init__.py`、`requirements.txt`，最后迁 `app/main.py`。失败删除目标与暂存。
  - MCP：`os.OpenFile(targetAbs, O_WRONLY|O_CREATE|O_EXCL, 0644)` 后写入暂存内容；失败删除目标与暂存。
  - Agent 发布后 `MkdirAll(target/mcp)`、`MkdirAll(target/skills)`。
- 错误映射：`os.IsExist`/`os.IsNotExist` 转 `ErrExists`/`ErrNotFound`；其余返回 `ImportError` 或裸错误（handler 映射 500）。
- 暂存清理：`cleanStaleStaging(parentAbs)` 删除 mtime 超过 24h 的 `.groot-import-*`。
- 暂存路径由 `os.MkdirTemp` 直接创建、迁移与清理，不要经过 `Resolver.Resolve`（Task 1 已把 `.groot-import-*` 设为隐藏）。

- [ ] **Step 4: 运行测试**

Run: `gofmt -w internal/webfiles && go test ./internal/webfiles -count=1`
Expected: PASS。

- [ ] **Step 5: 悬空快照**

按 Task 1 Step 6 的脚本，`-m "snapshot: task 6 import staging and publish"`。

---

### Task 7: 新建 Plugin

**Files:**
- Modify: `internal/webfiles/scaffold.go`
- Modify: `internal/webfiles/scaffold_test.go`

**Interfaces:**
- Consumes: `plugin.ValidPluginName`、`plugin.PluginNameConflicts`、`plugin.CreatePlugin`、`plugin.PluginsDir`。
- Produces: `Scaffold("plugin", name, "")` 返回 `plugins/<name>/app/main.py`，生成三个模板文件。

- [ ] **Step 1: 写失败测试**

```go
func TestScaffold_Plugin(t *testing.T) {
	svc, home := newServiceForTest(t) // fixture 已有 plugins/
	rel, err := svc.Scaffold("plugin", "word-count", "")
	if err != nil { t.Fatalf("Scaffold plugin: %v", err) }
	if rel != "plugins/word-count/app/main.py" { t.Fatalf("path = %q", rel) }
	for _, f := range []string{"app/__init__.py", "app/main.py", "requirements.txt"} {
		if _, err := os.Stat(filepath.Join(home, "plugins/word-count", filepath.FromSlash(f))); err != nil { t.Errorf("%s 未生成: %v", f, err) }
	}
	if _, err := svc.Scaffold("plugin", "word-count", ""); !errors.Is(err, ErrExists) { t.Errorf("重名应 ErrExists, got %v", err) }
	if _, err := svc.Scaffold("plugin", "Bad", ""); err == nil { t.Error("非法名应报错") } else { var ie *ImportError; if !errors.As(err, &ie) || ie.Status != 400 { t.Errorf("非法名应 ImportError/400, got %v", err) } }
	if _, err := svc.Scaffold("plugin", "x", "groot"); !errors.Is(err, ErrInvalid) { t.Errorf("plugin 携带 agent 应 ErrInvalid, got %v", err) }
}

func TestScaffold_PluginRequiresInit(t *testing.T) {
	home := t.TempDir(); os.MkdirAll(filepath.Join(home,"agents/groot"),0o755)
	svc, _ := NewService(home)
	if _, err := svc.Scaffold("plugin", "web-search", ""); !errors.Is(err, ErrPluginsNotInitialized) { t.Errorf("got %v", err) }
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/webfiles -run 'TestScaffold_Plugin' -v`
Expected: FAIL。

- [ ] **Step 3: 实现**

`Scaffold` 增加 `case "plugin"`：`agentName != ""` → `ErrInvalid`；`!plugin.ValidPluginName(name)` → `ImportError{Status:400, Code:"invalid_request", Reason:"插件名只能包含小写字母、数字、下划线和连字符，且不能是保留名 healthz"}`；`plugin.PluginsDir(home)` 不存在 → `ErrPluginsNotInitialized`；`PluginNameConflicts(..., "")` → `ErrExists`；`plugin.CreatePlugin` 失败时目标已存在 → `ErrExists`，否则裸错误；返回 `plugins/<name>/app/main.py`。

- [ ] **Step 4: 运行测试**

Run: `gofmt -w internal/webfiles && go test ./internal/webfiles -count=1`
Expected: PASS。

- [ ] **Step 5: 悬空快照**

按 Task 1 Step 6 的脚本，`-m "snapshot: task 7 scaffold plugin"`。

---

### Task 8: HTTP 导入接口、新建 Plugin 与插件权限接线

**Files:**
- Modify: `internal/api/handler/files.go`
- Modify: `internal/api/router.go`
- Modify: `internal/api/server.go`
- Modify: `internal/api/handler/files_test.go`

**Interfaces:**
- Consumes: `webfiles.Service.Import`（Task 6）、`ImportError`、`ErrPluginsNotInitialized`、`plugin.MigratePermission`/`RemovePermission`（Task 2）。
- Produces:
  - `POST /web/files/import`
  - `FilesHandler.Import`
  - `NewFilesHandler(homeDir string, log *logger.Logger)`（签名变化）
  - `Scaffold` 接受 `kind=plugin`

- [ ] **Step 1: 写失败测试**

`files_test.go`：

- `TestFilesHandler_Import`：构造 multipart，字段 `kind=skill`、`agent=groot`，文件字段名为 `url.PathEscape("my-skill/SKILL.md")` 等；断言 200、`path`、落盘内容。
- 错误：无文件 400；非法 kind 400；目标已存在 409；缺 `SKILL.md` 400 且 `message` 含「SKILL.md」；`plugins` 不存在时 kind=plugin 400 且 code `plugins_not_initialized`。
- `TestFilesHandler_ScaffoldPlugin`：`{"kind":"plugin","name":"word-count"}` 200，返回 `plugins/word-count/app/main.py`。
- `TestFilesHandler_RenamePluginMigratesPermission`：fixture 写 `plugins/plugin.yaml` 含 `permission: {web_search: chat}`；POST rename `plugins/web_search` → `plugins/web-search`；断言目录改名且权限键变成 `web-search: chat`。
- `TestFilesHandler_DeletePluginRemovesPermission`：删除 `plugins/web_search` 后权限键消失。
- `TestFilesHandler_RenamePluginMalformedPermissionConfig`：fixture 写损坏的 `plugins/plugin.yaml`（内容 `permission: [`）；rename 仍返回 200，目录改名成功，服务端只记日志。
- 更新 `newFilesHandlerForTest` 调用 `NewFilesHandler(home, logger.NewNop())`。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/api/handler -run 'TestFilesHandler_(Import|ScaffoldPlugin|RenamePlugin|DeletePlugin)' -v`
Expected: FAIL。

- [ ] **Step 3: 实现**

- `FilesHandler` 增加 `log *logger.Logger`；`NewFilesHandler` 接收并保存；`server.go` 传入 `log`。
- `Import`：
  ```go
  form, err := rc.MultipartForm()
  // kind := first(form.Value["kind"]); agent := first(form.Value["agent"])
  // for key, headers := range form.File: relpath, _ := url.PathUnescape(key); 每个 header 生成
  // ImportFile{RelPath: relpath, Size: h.Size, Open: func() (io.ReadCloser, error) { return h.Open() }}
  ```
  按 key 排序保证稳定；无文件 → 400。
- `writeFilesError`：先 `errors.As(err, &ie)` 映射 `ImportError`（Status 缺省 400；`Status==403` 用 `TypePermission`），再处理 `ErrPluginsNotInitialized`（400，code `plugins_not_initialized`，具体 message），最后现有映射。
- `Scaffold` 的结构体 Kind 已支持任意字符串；服务层已支持 plugin，无需改 handler。
- `router.go`：`filesGroup.POST("/import", filesH.Import)`。
- 权限迁移接线：
  ```go
  // Rename 成功后
  if oldName, ok := pluginDirName(req.From); ok {
      _ = oldName
      if err := plugin.MigratePermission(plugin.PluginsDir(h.svc.Home()), oldName, path.Base(req.To)); err != nil {
          h.log.Info("迁移插件权限键失败", zap.Error(err))
      }
  }
  // Delete 成功后
  if name, ok := pluginDirName(rc.Query("path")); ok {
      if err := plugin.RemovePermission(plugin.PluginsDir(h.svc.Home()), name); err != nil {
          h.log.Info("移除插件权限键失败", zap.Error(err))
      }
  }
  ```
  `pluginDirName` 只接受恰为 `plugins/<name>`（两段，首段字面 `plugins`）。迁移前用 `os.Stat(filepath.Join(h.svc.Home(), from))`（删除用 query path）确认条目是目录；文件不触发权限键迁移。

- [ ] **Step 4: 运行测试**

Run: `gofmt -w internal/api && go test ./internal/api/handler ./internal/api -count=1`
Expected: PASS。

- [ ] **Step 5: 悬空快照**

按 Task 1 Step 6 的脚本，`-m "snapshot: task 8 import handler and plugin permissions"`。

---

### Task 9: 同步白名单加入 plugins 与范围裁剪

**Files:**
- Modify: `internal/sync/resource.go`
- Modify: `internal/sync/resolver.go`
- Modify: `internal/sync/sync.go`
- Modify: `internal/sync/resource_test.go`、`internal/sync/resolver_test.go`、`internal/sync/sync_test.go`

**Interfaces:**
- Consumes: 无。
- Produces:
  - `SyncableResourceRoots = []string{"agents", "plugins"}`
  - `resolveSyncPaths(homeDir string, paths []string) ([]string, error)`
  - `isPluginSystemRel(rel string) bool`（`plugins/.sdk`、`.venv`、`_template`、`.groot-import-*`）

- [ ] **Step 1: 写失败测试**

- `TestValidateSyncPath_Plugins`：`plugins`、`plugins/web_search`、`plugins/web_search/app/main.py` 通过；`plugins/.sdk/x`、`plugins/.venv/bin/python`、`plugins/_template/app/main.py`、`plugins/.groot-import-x/a` 返回 `ErrInvalidPath`。
- `TestResolveSyncPaths_FullSyncSkipsPluginsWhenMissing`：home 只有 `agents`；`resolveSyncPaths(home, nil)` 不含 `plugins`。
- `TestResolveSyncPaths_ExplicitPluginsMissing`：显式 `[]string{"plugins"}` → `ErrInvalidPath`。
- `TestResolveLocalPaths_PluginsCategory`：home 下 `plugins/web_search`、`plugins/plugin.yaml`、`plugins/.sdk`；`ResolveLocalPaths(home, []string{"plugins"})` 只含前两项。
- `TestPush_FullSyncWithoutPluginsKeepsRemoteRecords`：用 fake `ResourceRepo` 预置远端 `plugins/x/app/main.py`，home 无 `plugins`；`Push(nil)` 后远端记录仍在。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/sync -run 'Test(ValidateSyncPath_Plugins|ResolveSyncPaths_|ResolveLocalPaths_PluginsCategory|Push_FullSyncWithoutPluginsKeepsRemoteRecords)' -v`
Expected: FAIL。

- [ ] **Step 3: 实现**

- `resource.go`：白名单加 `plugins`；`ValidateSyncPath` 对 `isPluginSystemRel(path)` 返回 `invalidPathf(...)`。
- `resolver.go`：`isCategoryDir` 增加 `rel == "plugins"`；`listCategoryChildren` 跳过 `isPluginSystemRel(child)`。
- `sync.go`：`resolveSyncPaths` 改为接收 `homeDir`，四处调用同步更新；全量时若 `os.Stat(homeDir/plugins)` 不是目录则跳过 `plugins`；显式 `plugins` 范围在本机目录不存在时返回 `invalidPathf("插件目录不存在，请先运行 groot plugins init")`。

- [ ] **Step 4: 运行测试**

Run: `gofmt -w internal/sync && go test ./internal/sync -count=1`
Expected: PASS。

- [ ] **Step 5: 悬空快照**

按 Task 1 的脚本，`-m "snapshot: task 9 sync plugins whitelist"`。

---

### Task 10: 同步排除项、目录跳过与重启标记

**Files:**
- Modify: `internal/sync/ignore.go`
- Modify: `internal/sync/diff.go`
- Modify: `internal/sync/webview.go`
- Modify: `internal/sync/sync.go`
- Modify: `internal/sync/ignore_test.go`、`internal/sync/diff_test.go`、`internal/sync/webview_test.go`

**Interfaces:**
- Consumes: `isPluginSystemRel`（Task 9）。
- Produces: `IsIgnoredPath` 扩展规则；`walkLocalFiles` 对目录使用 `fs.SkipDir`；`needsRestart` 对 `plugins` 路径返回 true。

- [ ] **Step 1: 写失败测试**

- `TestIsIgnoredPath_PluginExclusions`：以下为 true：`plugins/.sdk/x.py`、`plugins/.venv/bin/python`、`plugins/_template/app/main.py`、`plugins/web_search/models/weights.bin`、`plugins/web_search/app/__pycache__/main.pyc`、`plugins/web_search/app/main.pyc`、`plugins/.groot-import-x/a.py`。以下为 false：`plugins/web_search/app/main.py`、`plugins/web_search/requirements.txt`、`plugins/plugin.yaml`。
- `TestWalkLocalFiles_SkipsPluginExclusions`：建 `plugins/web_search/{app/main.py,app/__pycache__/x.pyc,models/w.bin}`；walk `plugins` 只返回 `web_search/app/main.py`。
- `TestNeedsRestart_Plugins`：`plugins/web_search/app/main.py` 为 true；`agents/groot/skills/s/SKILL.md` 仍为 false。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/sync -run 'Test(IsIgnoredPath_PluginExclusions|WalkLocalFiles_SkipsPluginExclusions|NeedsRestart_Plugins)' -v`
Expected: FAIL。

- [ ] **Step 3: 实现**

- `ignore.go`：在现有 basename 规则前增加相对路径规则（`isPluginSystemRel`、`plugins/<name>/models`、`__pycache__` 段、`*.pyc`）。注释说明这些规则只对 `plugins` 下生效。
- `diff.go` 的 `walkLocalFiles`：先算 `rel`，用 `filepath.ToSlash(rel)` 调 `IsIgnoredPath`；目录命中时返回 `filepath.SkipDir`；单文件分支同样用 rel。
- `webview.go` 的 `needsRestart`：`if len(parts) >= 2 && parts[0] == "plugins" { return true }`。
- `sync.go` 的 `cleanTmpFiles`：目录命中 `IsIgnoredPath` 时 `filepath.SkipDir`。

- [ ] **Step 4: 运行测试**

Run: `gofmt -w internal/sync && go test ./internal/sync -count=1`
Expected: PASS。

- [ ] **Step 5: 悬空快照**

按 Task 1 的脚本，`-m "snapshot: task 10 sync excludes and restart flags"`。

---

### Task 11: 前端基础（API、store、agentOptions、i18n）

**Files:**
- Create: `web/src/components/files/agentOptions.ts`
- Modify: `web/src/api/files.ts`、`web/src/api/types.ts`
- Modify: `web/src/stores/files.ts`
- Modify: `web/src/i18n/messages/zh-cn.ts`、`web/src/i18n/messages/en.ts`

**Interfaces:**
- Produces:
  - `export const MAIN_AGENT = 'groot'`
  - `export async function loadAgentNames(): Promise<string[]>`
  - `export function agentOfPath(p: string): string`
  - `filesApi.importResource(kind: 'skill'|'mcp'|'agent'|'plugin', agent: string, items: {path:string; file:File}[]): Promise<{status:string; path:string}>`
  - `filesApi.scaffold` 的 kind 增加 `'plugin'`
  - `useFilesStore().pluginsAvailable: Ref<boolean>`
  - `useFilesStore().refreshPluginsAvailable(): Promise<void>`（`list('plugins')` 成功置 true，404 置 false）

- [ ] **Step 1: 实现 agentOptions**

```ts
import { filesApi } from '../../api/files'
export const MAIN_AGENT = 'groot'
export async function loadAgentNames(): Promise<string[]> { /* list('agents')，过滤目录与大小写不敏感 groot */ }
export function agentOfPath(p: string): string { /* /^agents\/([^/]+)\// */ }
```

- [ ] **Step 2: 实现 importResource 与类型**

`files.ts` 用 `FormData`；每个条目 `fd.append(encodeURIComponent(it.path), it.file)`；`kind`、`agent` 为普通字段；错误处理复制现有 `upload` 的 401/信封解析逻辑。`types.ts` 增加 `FileImportResp`。

- [ ] **Step 3: store 与 i18n**

`files.ts` store 增加 `pluginsAvailable = ref(false)` 与 `async function refreshPluginsAvailable()`（`filesApi.list('plugins')` 成功置 true，404 置 false，其他错误不改状态），并导出。i18n 增加（中英各一份）：
`groupSkill/groupMcp/groupAgent/groupPlugin`、`newPlugin`、`uploadSkill/uploadMcp/uploadAgent/uploadPlugin`、`selectDir/selectFile`、`importSelected`、`importEmpty`、`importTooMany`、`importTooLarge`、`importNameInvalid`、`importPluginNameInvalid`、`importSkillNoManifest`、`importAgentNoDefinition`、`importPluginMissing`、`importMcpInvalid`、`importMcpNoName`、`importRunning`、`pluginNotInitialized`、`runtimeAssetsSkipped`、`deletePluginConfirm`、`uploadPluginNeedsRestart`。保留 `uploadDir*`。

- [ ] **Step 4: 验证**

Run: `cd web && npm run build`
Expected: 构建与 `vue-tsc` 通过。

- [ ] **Step 5: 悬空快照**

按 Task 1 的脚本，`-m "snapshot: task 11 web api store i18n"`。

---

### Task 12: 上传对话框 `ImportDialog.vue`

**Files:**
- Create: `web/src/components/files/ImportDialog.vue`

**Interfaces:**
- Consumes: `filesApi.importResource`、`loadAgentNames`、`MAIN_AGENT`、i18n keys（Task 11）。
- Produces: props `{modelValue:boolean; kind:'skill'|'mcp'|'agent'|'plugin'; title:string; defaultAgent?:string}`；emits `update:modelValue`、`imported(path:string, name:string, agent:string)`。

- [ ] **Step 1: 实现组件**

- `el-dialog`（380px、`align-center`、`append-to-body`）。
- Skill/MCP：所属 Agent 下拉（`loadAgentNames`）。
- 选择器：目录 `webkitdirectory multiple`；MCP `accept=".json,application/json"`。
- 过滤：隐藏段、`__pycache__`、`*.pyc`；Plugin 根 `models/`；提示 `runtimeAssetsSkipped`。
- 校验：名称规则（Skill/MCP 字母开头 ≤64；Agent 同规则 ≤31 且不能是 `groot`；Plugin `^[a-z0-9][a-z0-9_-]*$` 且非 `healthz`）；必需文件；MCP `JSON.parse` + `name`；数量/大小。
- 提交：`filesApi.importResource(kind, agent, items)`；成功 emit；失败 `ElMessage.error(e.message)`。
- 打开时：仅 `kind === 'plugin'` 探测 `filesApi.list('plugins')`，404 → 显示 `pluginNotInitialized` 并禁用提交；其他类型不探测。

- [ ] **Step 2: 验证**

Run: `cd web && npm run build`
Expected: PASS。

- [ ] **Step 3: 悬空快照**

按 Task 1 的脚本，`-m "snapshot: task 12 import dialog"`。

---

### Task 13: 新建 Plugin 与头部四组入口

**Files:**
- Modify: `web/src/components/files/ScaffoldDialog.vue`
- Modify: `web/src/components/files/FilePanel.vue`

**Interfaces:**
- Consumes: `agentOptions`、`ImportDialog`、store `pluginsAvailable`、`filesApi.scaffold`。
- Produces: 头部四组下拉菜单；Plugin 组按 `pluginsAvailable` 渲染；新建/上传完成后展开定位。

- [ ] **Step 1: 扩展 `ScaffoldDialog.vue`**

- `Kind = 'skill'|'mcp'|'agent'|'plugin'`；`hasAgentField` 排除 plugin。
- Plugin 名称正则 `/^[a-z0-9][a-z0-9_-]*$/`、保留名 `healthz`、错误文案 `importPluginNameInvalid`。
- 打开 Plugin 对话框时探测 `list('plugins')`；404 显示 `pluginNotInitialized` 并禁用创建。
- 使用 `agentOptions.ts` 替换组件内的 Agent 列表逻辑。

- [ ] **Step 2: 改造 `FilePanel.vue` 头部**

- 用 `el-dropdown` 包裹四个图标按钮（Skill 沿用 `BoltIcon`、MCP `WrenchIcon`、Agent 🤖、Plugin 🧩）；菜单项 `新建 <类型>` / `上传 <类型>…`。
- Plugin 组 `v-if="files.pluginsAvailable"`。
- 窄宽度：`.panel-title` 增加 `flex-shrink:1; min-width:0; overflow:hidden; text-overflow:ellipsis; white-space:nowrap`。
- `onMounted(files.refreshPluginsAvailable)`，使 Plugin 组在面板打开后按 `plugins` 目录存在性显示。
- 每个按钮右下角 7px `▾` 角标；`el-tooltip` 200ms 向下提示 `Skill 资源` / `MCP 资源` / `Agent 资源` / `Plugin 资源`。
- 状态：`importOpen`、`importKind`、`importTitle`、`importDefaultAgent`；`onImported(path, name, agent)` 按类型展开 `agents`/`plugins` 链、`files.refresh()`、提示（Skill 即时，其余 `needsRestart`）。
- 移除 `FilePanel.vue` 内的 `agentOfPath`，改用 `agentOptions.ts` 的共享实现。
- `scaffold(kind)` 支持 plugin；`onScaffolded` 的 plugin 分支展开 `plugins`、`plugins/<name>`、`plugins/<name>/app`，打开返回的 `app/main.py`，提示重启。
- 目录选择不支持时隐藏 Skill/Agent/Plugin 的上传菜单项。
- 接入 `<ImportDialog>`。

- [ ] **Step 3: 验证**

Run: `cd web && npm run build`
Expected: PASS。

- [ ] **Step 4: 悬空快照**

按 Task 1 的脚本，`-m "snapshot: task 13 header groups and scaffold plugin"`。

---

### Task 14: 文件树菜单矩阵与路径规则

**Files:**
- Modify: `web/src/components/files/FileTree.vue`
- Modify: `web/src/components/files/agentPath.ts`

**Interfaces:**
- Consumes: store `pluginsAvailable`、i18n。
- Produces: 菜单按设计 §1.3.6 的矩阵显示；`offersFileUpload`/`offersDirUpload`/`isSyncable`/`uploadNeedsRestart` 更新。

- [ ] **Step 1: 更新 `agentPath.ts`**

- `offersFileUpload`：false 为 `agents`、`plugins`、任一 `agents/<name>`（2 段）、`agents/<name>/skills`（3 段且第 3 段 skills）；其余 true。
- `offersDirUpload`：仅 `plugins/<name>` 及其子目录（首段 `plugins` 且段数 ≥2）为 true。
- 新增 `isPluginDirPath(path)`（2 段、首段 `plugins`）。
- `isSyncable`：现有 `agents` 规则 + 恰为 `plugins`。
- `uploadNeedsRestart`：目录在 `plugins` 下时返回 true。

- [ ] **Step 2: 更新 `FileTree.vue`**

- 根列表加载时回填 `files.pluginsAvailable = resp.entries.some(e => e.name === 'plugins' && e.type === 'dir')`。
- 行菜单按新判定函数显示；`plugins/.sdk` 等由后端过滤，不需要前端特殊处理。
- `canDelete` 对任一 Agent 定义文件（`isAgentDefinitionPath`）返回 false，`agent.md` 行不出现删除。
- 插件目录改名成功后提示 `needsRestart`。
- 插件目录删除使用 `deletePluginConfirm` 确认；删除后 `dropExpandedUnder`。
- 上传文件/目录的成功提示：目标在 `plugins` 下时使用重启文案；保留现有 `MAX_DIR_FILES`、隐藏项过滤与 `upload/prepare` 编排。
- 目录上传入口只在 `offersDirUpload` 为真的行出现。

- [ ] **Step 3: 验证**

Run: `cd web && npm run build`
Expected: PASS。

- [ ] **Step 4: 手工确认**

在浏览器中确认：头部四组菜单；`plugins` 缺失时无 Plugin 组；`agents`/`agents/groot`/`plugins` 只有同步；非默认 Agent 有改名/同步/删除；插件目录有改名/上传文件/上传目录/删除；基础设施目录不显示；窄宽度标题省略。

- [ ] **Step 5: 悬空快照**

按 Task 1 的脚本，`-m "snapshot: task 14 file tree menu matrix"`。

---

### Task 15: 文档与系统测试

**Files:**
- Modify: `README.md`
- Modify: `docs/superpowers/specs/2026-09-13-file-panel-design.md`
- Modify: `tests/TEST_CASES.md`
- Modify: `tests/python/test_files_api.py`

- [ ] **Step 1: README**

- 工作空间能力行改为：四类资源新建/上传、系统目录与锁定目录规则、插件同步。
- 「文件面板」规则表补充：Agent 定义文件不可删除；插件目录递归删除/改名；`plugins/.sdk` 等隐藏；上传许可（单文件 vs 目录）；导入限制。
- 配置同步章节说明 `plugins` 白名单与排除项。
- Plugin 章节说明 Web 入口与依赖安装仍走共享环境。

- [ ] **Step 2: 更新旧设计文档**

`2026-09-13-file-panel-design.md` 的功能设计章节同步为当前状态（头部四组、树菜单矩阵、上传范围、隐藏目录、导入接口、组件表）；把现有 `### 2.4 本次迭代` 改名为 `### 2.4 统一 Agent 布局迭代`，新增 `### 2.5 本次迭代` 指向 `2026-12-13-workspace-resource-import-design.md` 并列出差异。

- [ ] **Step 3: `tests/TEST_CASES.md`**

在 `1.20.12 文件面板` 下增加导入、隐藏目录、上传许可、插件改名/删除、Agent 定义保护、同步插件范围与排除项的行；系统测试章节补充导入用例说明。

- [ ] **Step 4: Python 系统测试**

- 更新模块说明：新增 `POST /web/files/import`；保留 upload/prepare（仅插件目录）。
- 新增 `TestFilesImport`：用 `requests` 的 multipart 字段名承载 `urllib.parse.quote(relpath, safe='')` 上传 skill/agent/mcp/plugin；断言 200 与落盘；冲突 409；缺必需文件 400。
- 新增 `TestSyncPluginsScope`：调用 `/web/sync/diff` paths `["plugins"]`；local 模式断言 409 `sync_disabled`，数据库模式由用户验证。
- 新增隐藏目录用例：若 home 下存在 `plugins/.venv`，断言 list 不返回且 content 404；不存在则 skip。
- 更新既有上传用例的目标目录以符合新许可。

- [ ] **Step 5: 验证文档与 Python 语法**

Run: `python3 -m py_compile tests/python/test_files_api.py && grep -n "workspace-resource-import" README.md docs/superpowers/specs/2026-09-13-file-panel-design.md`
Expected: 编译无输出；两处引用命中。

- [ ] **Step 6: 悬空快照**

按 Task 1 的脚本，`-m "snapshot: task 15 docs and system tests"`。

---

### Task 16: 完成前验证

**Files:** 无新增；检查全部改动。

- [ ] **Step 1: Go 格式与测试**

Run: `gofmt -l internal cmd pkg`
Expected: 无输出。

Run: `go test ./... -count=1`
Expected: 全部通过。

- [ ] **Step 2: 前端构建**

Run: `cd web && npm run build`
Expected: `vite build` 与 `vue-tsc -b` 通过。

- [ ] **Step 3: 后端编译**

Run: `go build -o dist/groot ./cmd/groot`
Expected: 成功，产物在 `dist/`。

- [ ] **Step 4: 对照 Spec 复查**

逐节核对设计文档 1.2–1.4 的能力清单、菜单矩阵、隐藏目录、同步范围、限制与错误码，确认都有对应实现与测试；把缺口补上后再进入整体评审。

- [ ] **Step 5: 悬空快照**

按 Task 1 的脚本，`-m "snapshot: task 16 verification"`。
