# 移除 Agent 定时任务层 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 删除面向 Agent 的定时任务层，使模型、对话与对外 API 都无法创建或触发定时任务；保留 `internal/scheduler` 调度引擎与集群消息清理作业。

**Architecture:** 先拆掉 Leader 装配与 HTTP 入口，使功能不可达；再清理设置、配置、权限与插件白名单；随后删除应用层与仓储包、内置工具机制和建表语句；最后同步 Web UI、文档与系统测试。每个任务结束时 `go build ./...` 通过，Go 单元测试保持绿色。

**Tech Stack:** Go、gocron、sqlx（SQLite / MySQL / PostgreSQL）、Hertz、Vue 3 + TypeScript、pytest（系统测试只改不跑）。

**Spec:** [移除 Agent 定时任务层设计文档](../specs/2026-12-05-remove-agent-schedule-design.md)。实施者必须同时阅读设计文档；本计划只写设计文档没有定下的实施决定。

## Global Constraints

- 直接在 `master` 工作区开发。不建分支、不建 worktree、不执行 `git commit`、不改动 HEAD 与真实索引。
- 每个任务结束时做悬空快照，SHA 与本任务的验证输出摘要记入 `.superpowers/sdd/remove-agent-schedule/progress.md`：

  ```bash
  IDX="$(git rev-parse --git-dir)/sdd-snapshot-index"
  GIT_INDEX_FILE="$IDX" git read-tree HEAD
  GIT_INDEX_FILE="$IDX" git add -A
  tree=$(GIT_INDEX_FILE="$IDX" git write-tree)
  git commit-tree "$tree" -p HEAD -m "snapshot: task N <name>"
  ```

- 每个实现任务开始前加载 `superpowers:test-driven-development`。删除型任务没有可先写的行为测试，红灯由编译失败或既有测试引用来体现，计划中已逐条注明。
- 完成全部任务后加载 `superpowers:verification-before-completion`，按 Task 11 的命令逐项验证。
- 修改的 Go 文件运行 `gofmt -w`。编译产物只输出到 `dist/`。
- 数据库遵循「只新建、不改写」：只删除新建库的建表语句，绝不写 `DROP`、`ALTER`、`DELETE`、`UPDATE`、回填或结构探测。
- 旧库中的 `schedule_tasks`、`schedule_executions` 及其数据原样保留；旧任务执行留下的会话按普通会话保留。
- Python 系统测试（`tests/python/`）只修改，不运行；由用户运行。本计划只做 `py_compile` 语法检查。
- 配置键名保持 `schedule.max_concurrent_tasks`，不重命名；旧 `bootstrap.yaml` 与旧 `plugin.yaml` 必须能直接启动。
- 设计文档与 README 遵守项目的输出结构规范：功能设计部分只做正面陈述，差异写在迭代说明章节。

## Review Focus

设计文档隐含、容易漏测的五种情况，各自的测试已写入对应任务：

1. 旧 `bootstrap.yaml` 含 `schedule.sync_interval`：不得报错，`max_concurrent_tasks` 仍生效。（Task 3）
2. 旧 `plugin.yaml` 声明 `permission: {某插件: schedule}`：不得启动失败，按未知值回退为 `all`。（Task 6）
3. 已有 API Key 带 `schedule` 权限：认证仍可通过，其他权限照常生效，不因权限集合含未知值报错。（Task 6）
4. 新建库不创建调度表：`SELECT` 两张表必须失败。（Task 7）
5. 旧库已有调度表与数据：`Migrate` 不得删除或改写它们。（Task 7）

---

### Task 1: 移除 Leader 上的用户任务装配与 HTTP 调度入口

**Files:**
- Modify: `cmd/groot/main.go`（import 块 `schedule` / `mcp`；`319-333`、`337-395`、`396-411`、`450`）
- Modify: `internal/api/server.go`（import `:24`、参数 `:44`、handler `:123`、`RegisterRoutes` 调用 `:158`）
- Modify: `internal/api/router.go`（参数 `:47`、路由块 `:174-183`）
- Delete: `internal/api/handler/schedule.go`、`internal/api/handler/schedule_test.go`

**Interfaces:**
- Produces: `api.NewServer` 不再接收 `scheduleMgr **schedule.Manager`。
- Produces: Leader 启动时只创建 `*scheduler.Scheduler` 并注册集群消息清理作业。
- Keeps: `internal/scheduler`、`cluster.NewMessageCleanupTask`、Leader 启停回调。

- [ ] **Step 1: 修改 `cmd/groot/main.go`**

删除 `internal/schedule`、`internal/mcp` 两个 import。删除 `scheduleMgr / scheduleEngine / scheduleStorage / scheduleRunner` 变量与 `schedule.NewStorage / NewRunner` 初始化。`startLeaderTasks` 中保留 `scheduler.New`、集群消息清理注册与 `sched.Start()`，删除以下内容：`schedule.NewEngine / Start`、`syncInterval` 与 `system-sync` 作业、`schedule.NewManager`、`SetBuiltinGate`、`schedule.NewScheduleTools`、`RegisterBuiltinTools`。`stopLeaderTasks` 删除 `UnregisterBuiltinTools` 分支。`api.NewServer` 调用删除 `&scheduleMgr` 实参。把 `exec` 的注释「used by both API server and schedule runner」改为「used by API server」。

- [ ] **Step 2: 修改 `internal/api/server.go` 与 `internal/api/router.go`**

`NewServer` 删除 `scheduleMgr **schedule.Manager` 参数与 `internal/schedule` import；删除 `scheduleH := handler.NewScheduleHandler(...)`，并从 `RegisterRoutes` 实参列表删除 `scheduleH`。`RegisterRoutes` 删除 `scheduleH *handler.ScheduleHandler` 参数与 `// Schedule endpoints` 整块。

- [ ] **Step 3: 删除 handler 文件**

```bash
rm internal/api/handler/schedule.go internal/api/handler/schedule_test.go
```

- [ ] **Step 4: 格式化并验证**

Run: `gofmt -w cmd/groot/main.go internal/api/server.go internal/api/router.go && go build ./...`
Expected: 编译通过。

Run: `go test ./internal/api/... ./internal/scheduler/... ./internal/cluster/... -count=1`
Expected: 全部 PASS。

Run: `grep -n "scheduleGroup\|scheduleH\|ScheduleHandler" internal/api/router.go internal/api/server.go cmd/groot/main.go`
Expected: 无输出。

- [ ] **Step 5: 快照**

按 Global Constraints 的命令做快照，SHA 记入 `progress.md`。

---

### Task 2: 移除设置层与 Web 设置接口中的调度项

**Files:**
- Modify: `internal/setting/runtime.go`（`:53`、`:100-112` 注释、`:304-310`、`:359`、`:447-453`）
- Modify: `internal/setting/settings.go`（`:34`、`:150-166`、`:187`）
- Modify: `internal/setting/defaults.go`（`:64-66`）
- Modify: `internal/setting/assemble.go`（`:35`）
- Modify: `internal/setting/migrate_legacy.go`（`:89`）
- Modify: `internal/config/migrate_legacy.go`（`:26`、`:94`）
- Modify: `internal/api/types/types.go`（`:348-366` 注释、`:405-410`）
- Modify: `internal/api/handler/setting.go`（`:212-215`、`:285`、`:290-313`）
- Test: `internal/setting/runtime_test.go`、`internal/setting/migrate_legacy_test.go`、`internal/setting/defaults_test.go`
- Test: `internal/api/handler/setting_test.go`
- Test: `internal/config/migrate_legacy_test.go`

**Interfaces:**
- Removes: `setting.KeyScheduleEnabled`、`Settings.Schedule(ctx)`、`defaultScheduleEnabled`、`RuntimeSettings.Schedule`、`types.ScheduleSettings`、`RuntimeSettingsPayload.Schedule`。
- Produces: `AssembleConfig` 以 `config.ScheduleConfig{MaxConcurrentTasks: s.static.Schedule.MaxConcurrentTasks}` 填充 `config.Config.Schedule`。
- Produces: `/web/settings/runtime` 的请求与响应不再含 `schedule` 分区；提交时多出的 `schedule` 字段被 JSON 解码忽略。

- [ ] **Step 1: 先改测试，确认红灯**

删除 `internal/api/handler/setting_test.go` 中的 `TestSettingHandler_PutRuntimeScheduleEnabled`、缺 `schedule` 分区 400 的用例；把带 `"schedule":{"enabled":false}` 的请求体与回读断言去掉。删除 `internal/setting/runtime_test.go` 的 `TestRuntime_ScheduleEnabledRoundTrip` 与脏值用例中对 `KeyScheduleEnabled` 的引用。删除 `internal/setting/defaults_test.go` 对 `defaultScheduleEnabled()` 的断言。删除 `internal/setting/migrate_legacy_test.go` 与 `internal/config/migrate_legacy_test.go` 中对 `ScheduleEnabled` 的断言。

Run: `go test ./internal/setting/... ./internal/api/handler/... ./internal/config/... -count=1`
Expected: 编译失败（引用了仍存在但即将删除的符号，或断言与实现不符）。

- [ ] **Step 2: 删除设置层调度字段**

`internal/setting/runtime.go`：删除 `KeyScheduleEnabled` 常量、`RuntimeSettings.Schedule` 字段及其相关注释、`scheduleFrom`、`runtimeToRows` 中的调度键、`RuntimeStatic` 中的 `Schedule` 赋值。`RuntimeSettings` 的注释只保留限流在线生效说明。

`internal/setting/settings.go`：删除 `Schedule()` 方法（含注释），删除 `Runtime()` 中 `Schedule: scheduleFrom(...)`。

`internal/setting/defaults.go`：删除 `defaultScheduleEnabled`。

`internal/setting/assemble.go`：`Schedule:` 行改为 `config.ScheduleConfig{MaxConcurrentTasks: s.static.Schedule.MaxConcurrentTasks}`。

`internal/setting/migrate_legacy.go`：删除 `addTrue(KeyScheduleEnabled, ...)`。

`internal/config/migrate_legacy.go`：删除 `LegacyBusiness.ScheduleEnabled` 字段与赋值。

- [ ] **Step 3: 删除 Web 设置接口的调度分区**

`internal/api/types/types.go`：删除 `ScheduleSettings` 类型、`RuntimeSettingsPayload.Schedule` 字段与相关注释。

`internal/api/handler/setting.go`：删除 `req.Schedule == nil` 的 400 分支；响应体删除 `Schedule:` 字段；`payloadToRuntime` 删除 `out.Schedule.Enabled = p.Schedule.Enabled`，注释改为「base 提供请求体不携带的 RateLimit.CleanupInterval」。配置表中已有的 `schedule.enabled` 行不删除、不改写，代码不再读取它。

- [ ] **Step 4: 格式化并验证**

Run: `gofmt -w internal/setting/*.go internal/config/migrate_legacy.go internal/api/types/types.go internal/api/handler/setting.go && go build ./...`
Expected: 编译通过。

Run: `go test ./internal/setting/... ./internal/api/handler/... ./internal/config/... -count=1`
Expected: 全部 PASS。

- [ ] **Step 5: 快照**

---

### Task 3: 精简 bootstrap 与 config 的调度参数

**Files:**
- Modify: `internal/config/config.go`（`:39-44`）
- Modify: `internal/config/bootstrap.go`（`:28-32`、`applyBootstrapDefaults` 中 `SyncInterval` 缺省）
- Modify: `internal/config/bootstrap_template.go`（`:13`、`:39-44`）
- Modify: `internal/config/migrate_legacy.go`（`legacyConfigFile.Schedule` 改为 `ScheduleBootstrap`、`buildBootstrapFromLegacy` 的 `Schedule` 构造）
- Test: `internal/config/bootstrap_test.go`（`:45-46`、`:81-103`）
- Test: `internal/config/migrate_legacy_test.go`（`:70`、`:105-106`、`:204-206`）
- Test: `internal/setting/runtime_test.go`（`staticCfg` 的 `ScheduleBootstrap` 字面量）

**Interfaces:**
- Produces: `config.ScheduleBootstrap{MaxConcurrentTasks int}`、`config.ScheduleConfig{MaxConcurrentTasks int}`。
- Produces: 旧 `bootstrap.yaml` 中的 `schedule.sync_interval` 被 `yaml.Unmarshal` 忽略；`max_concurrent_tasks` 继续生效。
- Keeps: `schedule.max_concurrent_tasks` 键名与默认值 3。

- [ ] **Step 1: 先改测试**

`internal/config/bootstrap_test.go`：缺省值断言改为只检查 `MaxConcurrentTasks == 3`。新增模板断言：

```go
func TestGenerateBootstrapTemplate_NoSyncInterval(t *testing.T) {
	if strings.Contains(GenerateBootstrapTemplate(), "sync_interval") {
		t.Fatal("bootstrap 模板不应再出现 sync_interval")
	}
}
```

`TestLoadBootstrap_Values` 的 `schedule:` 输入改成：

```yaml
schedule:
  max_concurrent_tasks: 9
  sync_interval: 10s   # 已移除的键，应被忽略
```

断言 `b.Schedule.MaxConcurrentTasks == 9`，并删除 `SyncInterval` 断言。`internal/config/migrate_legacy_test.go` 删除 `SyncInterval` 断言；`staticCfg` 只保留 `MaxConcurrentTasks: 5`。

- [ ] **Step 2: 运行，确认红灯**

Run: `go test ./internal/config/ ./internal/setting/ -run 'Bootstrap|Legacy|Runtime' -count=1`
Expected: `TestGenerateBootstrapTemplate_NoSyncInterval` 失败（模板仍含 `sync_interval`）。

- [ ] **Step 3: 精简结构体与缺省值**

`internal/config/config.go`：`ScheduleConfig` 只保留 `MaxConcurrentTasks`，注释改为「调度器构造参数」。

`internal/config/bootstrap.go`：`ScheduleBootstrap` 删除 `SyncInterval`；`applyBootstrapDefaults` 删除 `SyncInterval` 缺省赋值。

`internal/config/bootstrap_template.go`：调度器段改为：

```
# ─── 调度器构造参数 ───
#schedule:
#  max_concurrent_tasks: 3            # 最大并发执行数
```

并删除文件头注释中的「定时任务开关等」字样。

`internal/config/migrate_legacy.go`：`legacyConfigFile.Schedule` 的类型由 `ScheduleConfig` 改为 `ScheduleBootstrap`（保留旧 `env.yaml` 的 `max_concurrent_tasks` 迁移；`sync_interval` 因新类型无该字段而被忽略）；`buildBootstrapFromLegacy` 的 `Schedule` 只保留 `MaxConcurrentTasks`。

- [ ] **Step 4: 格式化并验证**

Run: `gofmt -w internal/config/*.go && go build ./... && go test ./internal/config/... ./internal/setting/... -count=1`
Expected: 全部 PASS。

- [ ] **Step 5: 快照**

---

### Task 4: 删除调度应用层与仓储实现

**Files:**
- Delete: `internal/schedule/`（全部 14 个 Go 文件）
- Delete: `internal/repo/scheduledb/`（`schedule.go`、`schedule_test.go`）
- Delete: `internal/repo/schedule.go`
- Modify: `internal/repo/repofactory/factory.go`（`:23`、`:53`）
- Modify: `tests/sysdb/dbtest.go`（import `:19`、表清单 `:64`、`testSchedule` 调用与函数 `:129` 起）
- Modify: `internal/api/handler/chat.go:26`（注释去掉 `schedule.Runner` 引用）
- Modify: `internal/memory/idgen.go:20`（注释去掉「定时任务」来源）

**Interfaces:**
- Removes: `schedule.ScheduleRepo`、`repofactory.Repos.Schedule`、`schedule.Task`、`schedule.ExecutionRecord` 等全部类型。
- Keeps: `repofactory` 其余仓储与 `tests/sysdb` 的成员、记忆测试。

- [ ] **Step 1: 删除应用层与仓储**

```bash
rm -rf internal/schedule internal/repo/scheduledb
rm internal/repo/schedule.go
```

- [ ] **Step 2: 修改 repofactory 与 sysdb**

`internal/repo/repofactory/factory.go`：删除 `Schedule schedule.ScheduleRepo` 字段、`scheduledb` import、`Schedule: scheduledb.New(...)` 赋值。

`tests/sysdb/dbtest.go`：删除 `internal/schedule` import；表清单删除 `schedule_executions`、`schedule_tasks`；删除 `testSchedule(repos.Schedule)` 调用与整个 `testSchedule` 函数。

- [ ] **Step 3: 修正注释**

`internal/api/handler/chat.go:26` 改为「抽成接口是为了 handler 单元测试能注入替身。」`internal/memory/idgen.go:20` 的来源列表删除「定时任务」。

- [ ] **Step 4: 格式化并验证**

Run: `gofmt -w internal/repo/repofactory/factory.go tests/sysdb/dbtest.go internal/api/handler/chat.go internal/memory/idgen.go && go build ./...`
Expected: 编译通过。

Run: `go test ./... -count=1`
Expected: 全部 PASS（`tests/sysdb` 只编译，不运行）。

Run: `go test ./internal/api/handler/ -run 'WebAdminDeletesScheduledSession' -count=1`
Expected: PASS。旧调度会话按普通会话保留，Web 管理员仍可删除，这条既有用例用于确认没有引入过滤逻辑。

- [ ] **Step 5: 快照**

---

### Task 5: 移除 MCP 内置工具注册与门控

**Files:**
- Modify: `internal/mcp/manager.go`（`:25-27`、`:34`、`:36`、`:48`、`:50`、`:56-109`、`:119-130`、`:132-155`、`:182-192`、`:233`、`:262`、`:328`）
- Delete: `internal/mcp/manager_builtin_test.go`

**Interfaces:**
- Removes: `BuiltinGroupSchedule`、`SetBuiltinGate`、`RegisterBuiltinTools`、`UnregisterBuiltinTools`、`hiddenGroups`、`builtinHidden`。
- Produces: `GetTools` 只返回外部 MCP 的 eino tools；`GetTool / ListTools / ToolCount` 只反映外部 MCP 工具。

- [ ] **Step 1: 删除测试**

```bash
rm internal/mcp/manager_builtin_test.go
```

- [ ] **Step 2: 精简 Manager**

删除 `BuiltinGroupSchedule` 常量、`builtinTools` 与 `builtinGates` 字段及初始化、`SetBuiltinGate`、`hiddenGroups`、`builtinHidden`、`RegisterBuiltinTools`、`UnregisterBuiltinTools`。`GetTools` 删除 builtin 循环；`GetTool`、`ListTools`、`ToolCount` 删除 hidden 参数与过滤；相关注释同步删除。

- [ ] **Step 3: 格式化并验证**

Run: `gofmt -w internal/mcp/manager.go && go build ./... && go test ./internal/mcp/... ./internal/agent/... -count=1`
Expected: 全部 PASS。

- [ ] **Step 4: 快照**

---

### Task 6: 移除 schedule 权限点、插件白名单与错误码

**Files:**
- Modify: `internal/repo/apikey.go:21`
- Modify: `internal/plugin/config.go`（`validPermissions` `:85-94`）
- Test: `internal/plugin/config_test.go:99`
- Modify: `internal/api/middleware/auth.go`（`:209-212`）
- Test: `internal/api/middleware/auth_test.go`（`:144-168`、`:375`）
- Modify: `internal/api/errbody/errbody.go`（`:47`、`:55`）

**Interfaces:**
- Produces: `repo.ValidPermissions` 为 `chat / status / detail / history / session / delete / all`。
- Produces: `plugin.ValidPermission("schedule") == false`；`permissionFor` 对 `schedule` 返回 `all`。
- Removes: `CodeScheduleNotFound`、`CodeScheduleUnavailable`；`getRequiredPermission` 不再有 `/schedule` 分支。

- [ ] **Step 1: 先改测试**

`internal/plugin/config_test.go` 的 `valid` 列表删除 `"schedule"`，并在 `invalid` 列表加入 `"schedule"`。新增：

```go
func TestPermissionFor_RemovedScheduleFallsBackToAll(t *testing.T) {
	cfg := GlobalConfig{Permission: map[string]string{"p": "schedule"}}
	if got := permissionFor(cfg, "p"); got != "all" {
		t.Fatalf("permissionFor(schedule) = %q, want all", got)
	}
}
```

`internal/api/middleware/auth_test.go`：`TestAuth_PermissionDenied` 与 `TestAuth_AllPermission` 改用 `DELETE /sess/x`（需要 `delete` 权限）验证。路径映射表把 `{"/schedule/1", consts.MethodDelete, "schedule"}` 改为 `{"/schedule/1", consts.MethodDelete, "all"}`。

新增：

```go
// TestAuth_UnknownSchedulePermissionStillAuthenticates 已有 Key 带已移除的权限点时，
// 认证照常通过，只是不满足任何具体权限点。
func TestAuth_UnknownSchedulePermissionStillAuthenticates(t *testing.T) {
	m, keys, _, _ := newTestMiddleware(t)
	k := &repo.APIKey{
		ID: "20261205120001", Name: "legacy", Permissions: []string{"schedule"},
		ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now(),
	}
	if err := keys.Create(context.Background(), k); err != nil {
		t.Fatalf("Create: %v", err)
	}
	token, err := auth.Sign(k, testSecret)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	rc := serveAuth(m, consts.MethodGet, "/sess/history", func(rc *app.RequestContext) {
		rc.Request.Header.Set("Authorization", "Bearer "+token)
	})
	if rc.Response.StatusCode() != 403 {
		t.Fatalf("status = %d, want 403（认证通过但无 history 权限）", rc.Response.StatusCode())
	}
}
```

- [ ] **Step 2: 运行，确认红灯**

Run: `go test ./internal/plugin/ ./internal/api/middleware/ -run 'Permission' -count=1`
Expected: `TestValidPermission` 与新用例失败（`schedule` 仍合法、映射仍为 `schedule`）。

- [ ] **Step 3: 删除权限点与错误码**

`internal/repo/apikey.go`：`ValidPermissions` 删除 `"schedule"`。

`internal/plugin/config.go`：`validPermissions` 删除 `"schedule"`。

`internal/api/middleware/auth.go`：删除 `// Schedule endpoints` 分支。

`internal/api/errbody/errbody.go`：删除 `CodeScheduleNotFound`、`CodeScheduleUnavailable`。

- [ ] **Step 4: 格式化并验证**

Run: `gofmt -w internal/repo/apikey.go internal/plugin/config.go internal/api/middleware/auth.go internal/api/errbody/errbody.go && go build ./... && go test ./internal/plugin/... ./internal/api/... ./internal/repo/... -count=1`
Expected: 全部 PASS。

- [ ] **Step 5: 快照**

---

### Task 7: 移除调度表建表语句

**Files:**
- Modify: `internal/db/migrate.go`（SQLite `:42-69`；MySQL `:204-230`；PostgreSQL `:366-394`）
- Test: `internal/db/db_test.go:18-23`
- Test: `internal/db/migrate_test.go`（新增两个用例）

**Interfaces:**
- Produces: 新库只有 10 张表，不含 `schedule_tasks`、`schedule_executions`。
- Keeps: 已存在的同名表与其数据不被 `Migrate` 改动。

- [ ] **Step 1: 先写测试**

`internal/db/db_test.go` 的表清单删除 `schedule_tasks`、`schedule_executions`。

在 `internal/db/migrate_test.go` 新增：

```go
func TestMigrate_FreshDBHasNoScheduleTables(t *testing.T) {
	sqlxDB := openEmptyDB(t)
	if err := Migrate(sqlxDB, DialectSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	for _, tbl := range []string{"schedule_tasks", "schedule_executions"} {
		var n int
		if err := sqlxDB.Get(&n, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, tbl); err != nil {
			t.Fatalf("query sqlite_master: %v", err)
		}
		if n != 0 {
			t.Errorf("新库不应创建表 %s", tbl)
		}
	}
}

func TestMigrate_PreservesExistingScheduleTables(t *testing.T) {
	sqlxDB := openEmptyDB(t)
	if _, err := sqlxDB.Exec(`CREATE TABLE schedule_tasks (task_id TEXT PRIMARY KEY, name TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schedule_tasks: %v", err)
	}
	if _, err := sqlxDB.Exec(`INSERT INTO schedule_tasks (task_id, name) VALUES ('old', 'kept')`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := Migrate(sqlxDB, DialectSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	var name string
	if err := sqlxDB.Get(&name, `SELECT name FROM schedule_tasks WHERE task_id='old'`); err != nil {
		t.Fatalf("旧表数据不应被删除或改写: %v", err)
	}
	if name != "kept" {
		t.Fatalf("name = %q, want kept", name)
	}
}
```

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./internal/db/ -run 'ScheduleTables' -count=1`
Expected: `TestMigrate_FreshDBHasNoScheduleTables` 失败（表存在）。

- [ ] **Step 3: 删除三种方言的建表语句**

删除 SQLite 的 `schedule_tasks` / `schedule_executions` 建表与 6 条索引、MySQL 的两段 `CREATE TABLE`、PostgreSQL 的两段建表与 6 条索引。相邻语句的逗号与顺序保持不变。

- [ ] **Step 4: 运行，确认通过**

Run: `gofmt -w internal/db/*.go && go test ./internal/db/... -count=1`
Expected: 全部 PASS，包括两个新用例。

- [ ] **Step 5: 快照**

---

### Task 8: 移除 Web UI 中的调度设置与权限选项

**Files:**
- Modify: `web/src/api/runtime.ts`（`ScheduleSettings`、`RuntimeSettings.schedule`、默认值与深拷贝）
- Modify: `web/src/components/settings/SettingsModal.vue:834-844`
- Modify: `web/src/i18n/messages/zh-cn.ts:207-209`
- Modify: `web/src/i18n/messages/en.ts:207-209`
- Modify: `web/src/components/settings/ApiKeysPanel.vue:23`
- Test: `cd web && npm run build`（`vue-tsc` 类型检查）

**Interfaces:**
- Produces: `RuntimeSettings` 不再有 `schedule` 字段；设置面板没有调度分组；API Key 权限选项不含 `schedule`。

- [ ] **Step 1: 修改类型与默认值**

`runtime.ts` 删除 `ScheduleSettings` 接口、`RuntimeSettings.schedule`、`defaultRuntimeSettings()` 与 `cloneRuntimeSettings()` 中的 `schedule`。

- [ ] **Step 2: 修改界面与文案**

`SettingsModal.vue` 删除整个 `<div class="config-group">` 调度分组。`zh-cn.ts`、`en.ts` 删除 `configSchedule`、`scheduleEnabled`、`scheduleEnabledDesc`。`ApiKeysPanel.vue` 的 `permissionOptions` 删除 `'schedule'`。

- [ ] **Step 3: 构建验证**

Run: `cd web && npm run build`
Expected: 构建成功，`vue-tsc` 无类型错误。

- [ ] **Step 4: 快照**

---

### Task 9: 文档同步

**Files:**
- Modify: `README.md`（下述段落）
- Modify: `docs/plugin-development.md:425`
- Modify: `docs/superpowers/specs/2026-04-18-groot-agent-design.md`
- Modify: `docs/superpowers/specs/2026-09-02-jwt-apikey-auth-design.md`
- Modify: `docs/superpowers/specs/2026-11-02-openai-compatible-rest-api-design.md`
- Modify: `docs/superpowers/specs/2026-11-05-db-schema-create-only-design.md`
- Modify: `docs/superpowers/specs/2026-09-27-bootstrap-config-design.md`
- Modify: `docs/superpowers/specs/2026-05-16-api-design.md`
- Modify: `docs/superpowers/specs/2026-05-11-schedule-design.md`（文首状态）
- Modify: `docs/superpowers/specs/2026-09-30-schedule-notification-design.md`（文首状态）
- Modify: `internal/cmd/init.go:68`

**Interfaces:**
- Produces: README 不再描述任何定时任务能力；两份调度设计文档标注已废弃；六份当前行为规格追加指向本文档的迭代记录。

- [ ] **Step 1: 清理 README 的能力描述**

逐段处理：功能表 `:38`；运行时数据与业务配置提及 `:225`、`:286`、`:424`、`:428`、`:446`；配置块 `:475-477`（保留 `max_concurrent_tasks`，删除「是否允许模型创建定时任务」与 `sync_interval`）；`:552`、`:576`、`:600`、`:623`、`:626`；API 列表 `:676`；会话规则 `:690-691`；`:697`；`:714`；`:760`；`:766`；`:998`；`:1137`；`:1385`；权限表 `:1548-1554`；会话标题与删除说明 `:2799`、`:2803`、`:3005`、`:3056`；API 章节 `:3118-3268`（7.18-7.24）、`:3273-3289`（7.25）；使用场景 `:3458-3510`（9.3）；问答 `:3597-3680`（Q8-Q11、Q13）；附录 `:3719`、`:3731-3740`、`:3775-3784`；变更记录 `:3886`、`:3894-3898`。删除条目，不重排既有章节编号。归属为空的旧会话仍由 Web 管理员管理，相关句子改写为通用表述，不出现「定时任务」。

- [ ] **Step 2: 插件文档**

`docs/plugin-development.md:425` 的可用权限点删除 `schedule`。

- [ ] **Step 3: 设计文档**

两份调度设计文档在文首「状态」行改为「已废弃（2026-12-05 移除）」，并加一行指向 `2026-12-05-remove-agent-schedule-design.md`。

六份当前行为规格各自修正正文后，在「迭代说明」末尾追加同一条记录：

```
### 2.x 移除 Agent 定时任务层（2026-12-05）

- 移除：`/schedule` 接口、`schedule` 权限点、定时任务表与内置调度工具。详见 [移除 Agent 定时任务层设计文档](2026-12-05-remove-agent-schedule-design.md)。
```

各文档的正文修正点：

- `2026-04-18-groot-agent-design.md`：删除 §4.7 Schedule、§4.8 Notify；删除架构表、模块表、内置工具表、配置示例/字段表、数据库表清单中的调度行；删除「Schedule.Engine → Memory」等模块关系与「定时任务」能力条目。
- `2026-09-02-jwt-apikey-auth-design.md`：权限点清单删除 `schedule`（`:29`）。
- `2026-11-02-openai-compatible-rest-api-design.md`：API 清单、路径表、`user` 头说明、错误码表、路由说明、迭代说明中的 `/schedule/*` 与 `schedule_*` 行全部删除（`:33`、`:60-66`、`:101`、`:113`、`:148`、`:156`、`:578`、`:605`、`:658`、`:688`、`:744`）。
- `2026-11-05-db-schema-create-only-design.md`：建表清单由 12 张改为 10 张，删除 `schedule_tasks`、`schedule_executions`（`:14`）。
- `2026-09-27-bootstrap-config-design.md`：`schedule` 构造参数删除 `sync_interval`，只保留 `max_concurrent_tasks`；删除「定时任务开关在配置表」的描述。
- `2026-05-16-api-design.md`：API 清单与权限点清单删除 `/schedule` 与 `schedule`。

- [ ] **Step 4: 代码注释**

`internal/cmd/init.go:68` 删除「schedules」。

- [ ] **Step 5: 验证**

Run: `grep -n "定时任务\|schedule_create\|/schedule" README.md docs/plugin-development.md`
Expected: 无输出。

Run: `grep -rn "2026-12-05-remove-agent-schedule-design" docs/superpowers/specs/*.md`
Expected: 至少 8 处（两份废弃文档 + 六份迭代记录）。

- [ ] **Step 6: 快照**

---

### Task 10: Python 系统测试与用例文档

**Files:**
- Delete: `tests/python/test_schedule_api.py`
- Modify: `tests/python/conftest.py`（`:384` 注释、`:407-411` 配置块）
- Modify: `tests/python/test_cli_commands.py`（`:21`、`:26`、`:204`、`:234-242`）
- Modify: `tests/python/test_web_auth.py`（`:19`、`:252-257`）
- Modify: `tests/python/test_apikeys_api.py`（`:12`）
- Modify: `tests/python/test_authentication.py`（`:11`）
- Modify: `tests/python/test_cluster.py:63`
- Modify: `tests/python/test_multi_agent.py:77`
- Modify: `tests/python/test_multi_agent_real_llm.py:130`
- Modify: `tests/python/test_supplementary.py:366`
- Modify: `tests/TEST_CASES.md`（`:365-366`、`:372`、`:379`、`:382`、`:1081-1097`、`:1305`、`:1367`）

**Interfaces:**
- Produces: 系统测试不再引用 `/schedule`、`schedule` 权限点、`schedule.enabled` 或 `schedule_create`。

- [ ] **Step 1: 删除调度 API 测试**

```bash
rm tests/python/test_schedule_api.py
```

- [ ] **Step 2: 更新其余用例**

`conftest.py`：删除 `:407-411` 的 `schedule` 配置块；`:384` 注释删除「调度」字样。`test_cli_commands.py`：删除 TC-CLI-108 中 `/schedule` 503 的断言与注释；文档字符串删掉 `schedule`。`test_web_auth.py`：删除 `test_cookie_access_schedule`，TC-WEB-012 只保留 `/sess/history`。`test_apikeys_api.py`、`test_authentication.py` 的权限全集删除 `schedule`。`test_cluster.py`、`test_multi_agent.py`、`test_multi_agent_real_llm.py` 删除 `schedule` 配置键（只保留无关字段时整块删除）。`test_supplementary.py:366` 删除 `/schedule` 路径。`TEST_CASES.md` 删除调度相关行与章节；`TC-CLI-103` 的「不含已移除的 schedule 子命令」改为不含 `chat/push/pull/diff`。

- [ ] **Step 3: 语法检查**

Run: `python3 -m py_compile tests/python/conftest.py tests/python/test_cli_commands.py tests/python/test_web_auth.py tests/python/test_apikeys_api.py tests/python/test_authentication.py tests/python/test_cluster.py tests/python/test_multi_agent.py tests/python/test_multi_agent_real_llm.py tests/python/test_supplementary.py`
Expected: 无输出（全部通过）。

Run: `grep -rn "schedule\|/schedule" tests/python --include='*.py' --exclude-dir=.venv`
Expected: 无输出。

- [ ] **Step 4: 快照**

---

### Task 11: 全量验证与收尾

**Files:** 无新增；验证整个工作区。

- [ ] **Step 1: 格式化检查**

Run: `gofmt -l $(find cmd internal tests/sysdb -name '*.go')`
Expected: 无输出。

- [ ] **Step 2: 编译与单元测试**

Run: `go build ./...`
Expected: 通过。

Run: `go test ./... -count=1`
Expected: 全部 PASS。

- [ ] **Step 3: 数据库系统测试（SQLite）**

Run: `go run tests/sysdb/dbtest.go sqlite`
Expected: 输出全部 pass，无 `FAIL`。

- [ ] **Step 4: Web 构建**

Run: `cd web && npm run build`
Expected: 构建成功。

- [ ] **Step 5: 残留引用扫描**

Run: `grep -rn "BuiltinGroupSchedule\|KeyScheduleEnabled\|ScheduleSettings\|schedule_create\|/schedule" --include='*.go' --include='*.ts' --include='*.vue' --exclude-dir=node_modules .`
Expected: 无输出。

Run: `grep -rn "schedule_tasks\|schedule_executions" --include='*.go' --include='*.ts' --include='*.vue' --exclude-dir=node_modules .`
Expected: 无输出（`tests/sysdb` 与 `internal/db` 已清理）。

Run: `grep -rn 'groot/internal/schedule"\|internal/repo/scheduledb"' --include='*.go' .`
Expected: 无输出。

- [ ] **Step 6: 复核 Review Focus**

逐条确认五个用例通过：Task 3 的旧 YAML 忽略用例、Task 6 的插件回退与已有 Key 用例、Task 7 的两个建表用例。

- [ ] **Step 7: 快照并收尾**

做最后一次快照，SHA 记入 `progress.md`。全部任务与整体评审通过后删除 `.superpowers/sdd/remove-agent-schedule/`。
