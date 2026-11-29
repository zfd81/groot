# 移除单进程模式实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 删除 `--single-process` 参数及整条单进程链路，使「监督进程 + 工作进程」成为唯一启动方式，双进程模型、重启能力与其余行为保持不变。

**Architecture:** 按依赖顺序自外向内拆除：先删 API 层「实例不支持重启」的参数与 409 分支，再删 lifecycle 的角色/控制器能力判断与 CLI 参数，最后清理 status 文案、前端分支与文档。每步都保持 `go build ./...` 可编译、相关单元测试通过。

**Tech Stack:** Go 1.26.1、Hertz、Vue 3 + TypeScript + Vite、pytest（仅用户执行，本计划不运行）。

**Spec:** `docs/superpowers/specs/2026-11-29-remove-single-process-design.md`

> **执行记录：** 实际账本位于 `.superpowers/sdd/2026-11-29-remove-single-process/progress.md`；各任务快照的父提交为上一任务快照（基线 `aab378c`），而非下文各步骤字面写的 `-p HEAD`。原因见账本 Rulings 1-3。

## Global Constraints

- 所有工作直接在 `master` 工作区进行，不创建分支或 worktree（CLAUDE.md「Git 分支与提交规范」）。
- 不执行 `git commit`。每个任务结束用悬空快照记录工作区：临时索引 + `git write-tree` + `git commit-tree`，不触碰 HEAD、真实索引和分支；快照哈希写入 `.superpowers/sdd/remove-single-process/progress.md`（该目录已被 gitignore）。
- 不修改历史文档 `docs/superpowers/specs/2026-09-22-instance-restart-design.md` 与 `docs/superpowers/plans/2026-09-22-instance-restart.md`。
- 只运行 Go 单元测试；`tests/python/` 系统测试由用户执行，本计划不运行。
- 不新增测试目录、测试框架或依赖。
- 每个任务完成后 `gofmt -l cmd internal` 无输出（涉及 Go 的任务）。
- 前端验证命令固定为 `cd web && npm run build`（含 `vue-tsc -b` 类型检查）。
- 冒烟使用临时 `GROOT_HOME` 与端口 18089，结束后删除临时目录，不触碰 `~/.groot`。

## Review Focus

- 仍带 `--single-process` 的启动脚本：应在参数解析阶段以非零码失败并提示未知参数，不能悄悄以监督进程启动。
- 升级后对仍在运行的旧版本实例执行 `groot status`：可能读到 `process_mode=single`，应原样显示而不是空白或报错。
- 本机重启链路：409 分支删除后，本机重启仍应返回 202、投递点对点消息并最终以退出码 3 退出。
- 前端错误处理：删除 `restart_unsupported` 分支后，`member_not_found` 与通用错误仍照常提示，`vue-tsc` 通过。
- 健康检查：`process_mode` 仍为 `supervised`，`pid` 仍是工作进程 PID。

---

### Task 1: API 层移除「实例不支持重启」

**Files:**
- Modify: `internal/api/handler/cluster.go:30-54,113-121`
- Modify: `internal/api/server.go:135`
- Test: `internal/api/handler/cluster_test.go`

**Interfaces:**
- Consumes: `lifecycle.Role.ProcessMode()`（保持不变）。
- Produces: `func NewClusterHandler(members repo.MemberRepo, selfID func() string, sender RestartSender, log *logger.Logger) *ClusterHandler`（去掉第 4 个 `restartSupported bool` 参数）。

- [ ] **Step 1: 改测试为先（红）**

`internal/api/handler/cluster_test.go`：
1. 删除整个 `TestRestart_SelfUnsupported409` 函数（约 227-237 行）。
2. 把文件中所有 `NewClusterHandler(...)` 调用的第 4 个布尔参数删除。受影响的形态是：
   - `NewClusterHandler(fake, nil, nil, false, logger.NewNop())` → `NewClusterHandler(fake, nil, nil, logger.NewNop())`
   - `NewClusterHandler(fake, fixedSelfID("n-001"), s, true, logger.NewNop())` → `NewClusterHandler(fake, fixedSelfID("n-001"), s, logger.NewNop())`
   - 其余同理，包括 `nil` logger 与 `nil` sender 的组合。

- [ ] **Step 2: 运行确认编译失败**

Run: `go test ./internal/api/handler/ -run 'TestClusterHandler_SelfField|TestRestart' -v`
Expected: FAIL 编译错误，包含 `too many arguments in call to NewClusterHandler`。

- [ ] **Step 3: 修改实现**

`internal/api/handler/cluster.go`：
1. `ClusterHandler` 结构体删除 `restartSupported bool` 字段（保留 `members`、`selfID`、`sender`、`log`）。
2. `NewClusterHandler` 签名去掉 `restartSupported bool`；返回结构体字面量去掉该字段；函数注释删除 `- restartSupported 为本实例是否支持重启（工作进程模式为 true）` 一行。
3. `Restart` 方法删除以下分支，保留 `self := regID == h.selfID()`：

```go
if self && !h.restartSupported {
	errbody.Write(rc, 409, "实例以单进程模式运行，不支持重启",
		errbody.TypeInvalidRequest, "", "restart_unsupported")
	return
}
```

`internal/api/server.go:58` 的参数注释改为 `role lifecycle.Role, // 进程角色：决定健康检查的 process_mode`。

`internal/api/server.go:135` 改为：

```go
clusterH := handler.NewClusterHandler(members, clusterInst.RegID, restartSender, log)
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/api/handler/ -run 'TestClusterHandler_SelfField|TestRestart' -v`
Expected: 全部 PASS，包含 `TestRestart_SelfSupported202`、`TestRestart_UnknownMember404`、`TestRestart_OtherMemberSendsPointToPoint`。

Run: `grep -rn "restartSupported\|restart_unsupported" internal/api`
Expected: 无输出。

- [ ] **Step 5: 生成悬空快照（不提交）**

Run:
```bash
cd /Users/bonc/workspace/groot
IDX=$(mktemp -u /tmp/groot-index-XXXXXX)
GIT_INDEX_FILE="$IDX" git read-tree HEAD
GIT_INDEX_FILE="$IDX" git add -A
TREE=$(GIT_INDEX_FILE="$IDX" git write-tree)
SNAP=$(git commit-tree "$TREE" -p HEAD -m "snapshot: remove single-process task1 api")
rm -f "$IDX"
mkdir -p .superpowers/sdd/remove-single-process
echo "| Task 1 | $SNAP | API 移除 restartSupported/409 |" >> .superpowers/sdd/remove-single-process/progress.md
echo "$SNAP"
```
Expected: 输出 40 位哈希；`git status` 中改动仍在工作区。

---

### Task 2: lifecycle 与 CLI 移除单进程角色

**Files:**
- Modify: `internal/lifecycle/role.go`
- Modify: `internal/lifecycle/controller.go`
- Modify: `internal/lifecycle/cluster_handler.go:54-58,64-68`
- Modify: `internal/lifecycle/stdin_watch.go:5`
- Modify: `cmd/groot/main.go:44-57,104,270,551,633,671`
- Test: `internal/lifecycle/role_test.go`
- Test: `internal/lifecycle/controller_test.go`
- Test: `internal/lifecycle/cluster_handler_test.go`

**Interfaces:**
- Consumes: `handler.NewClusterHandler(members, selfID, sender, log)`（Task 1 产出）。
- Produces:
  - `func DetectRole(supervisedEnv string) Role`
  - 角色仅 `RoleSupervisor`、`RoleWorker`
  - `func NewController() *Controller`
  - `func (c *Controller) RequestRestart()`（无返回值）
  - `Role.ProcessMode() string` 只返回 `supervised` / `supervisor`
  - 删除 `ErrRestartUnsupported`、`Role.RestartSupported`、`Controller.RestartSupported`

- [ ] **Step 1: 改测试为先（红）**

`internal/lifecycle/role_test.go`：
1. `TestDetectRole` 改为三列结构 `{name string, supervisedEnv string, want Role}`，用例为：
   `{"默认为监督进程", "", RoleSupervisor}`、`{"环境变量标记为工作进程", "1", RoleWorker}`、`{"环境变量非 1 不算工作进程", "true", RoleSupervisor}`；调用 `DetectRole(c.supervisedEnv)`。
2. `TestRole_ProcessMode` 删除 `RoleSingle` 断言，只断言 `RoleWorker → "supervised"`、`RoleSupervisor → "supervisor"`。
3. 删除整个 `TestRole_RestartSupported`。

`internal/lifecycle/controller_test.go`：
1. 所有 `NewController(RoleWorker)` 改为 `NewController()`；`NewController(RoleSingle)` 随测试删除而消失。
2. 删除 `TestController_SingleRejectsRestart`。
3. `TestController_FirstReasonWins` 中 `if err := c.RequestRestart(); err != nil { ... }` 改为直接 `c.RequestRestart()`。
4. 删除 `"errors"` import。

`internal/lifecycle/cluster_handler_test.go`：
1. 所有 `NewController(RoleWorker)` / `NewController(RoleSingle)` 改为 `NewController()`。
2. 删除 `TestClusterHandler_SingleModeRejects`。
3. 删除 `"errors"` import。

- [ ] **Step 2: 运行确认编译失败**

Run: `go test ./internal/lifecycle/ -run 'TestDetectRole|TestController|TestClusterHandler' -v`
Expected: FAIL 编译错误，包含 `too many arguments in call to NewController` 或 `too many arguments in call to DetectRole`。

- [ ] **Step 3: 修改 lifecycle 实现**

`internal/lifecycle/role.go` 最终形态：

```go
package lifecycle

// EnvSupervised 是监督进程拉起工作进程时设置的环境变量；值为 "1" 表示工作进程。
const EnvSupervised = "GROOT_SUPERVISED"

// Role 是进程在双进程模型中的角色。
type Role int

const (
	// RoleSupervisor 监督进程：不加载业务，只拉起并看护工作进程。
	RoleSupervisor Role = iota
	// RoleWorker 工作进程：由监督进程拉起，承担全部业务，支持重启。
	RoleWorker
)

// DetectRole 判定角色：环境变量 GROOT_SUPERVISED=1 → Worker；否则 Supervisor。
func DetectRole(supervisedEnv string) Role {
	if supervisedEnv == "1" {
		return RoleWorker
	}
	return RoleSupervisor
}

// ProcessMode 返回健康检查与 status 命令展示用的模式字符串。
func (r Role) ProcessMode() string {
	switch r {
	case RoleWorker:
		return "supervised"
	default:
		return "supervisor"
	}
}
```

`internal/lifecycle/controller.go`：
1. 删除 `"errors"` import（`"sync"` 保留）。
2. 删除 `ErrRestartUnsupported` 变量及其注释块。
3. `Controller` 结构体删除 `role Role` 字段。
4. 构造函数改为 `func NewController() *Controller { return &Controller{done: make(chan Reason, 1)} }`，注释改为「创建控制器」。
5. `RequestRestart` 改为：

```go
// RequestRestart 请求以重启原因停止。
func (c *Controller) RequestRestart() {
	c.RequestStop(ReasonRestart)
}
```

6. 删除 `Controller.RestartSupported` 方法。

`internal/lifecycle/cluster_handler.go`：
1. 删除 Handle 中的能力预检：

```go
if !h.ctrl.RestartSupported() {
	return ErrRestartUnsupported
}
```

2. `time.AfterFunc` 内改为直接调用：

```go
time.AfterFunc(h.delay, func() {
	h.ctrl.RequestRestart()
})
```

`internal/lifecycle/stdin_watch.go` 注释第 5 行改为：
`// 工作进程用它监听监督进程关闭管道的"请停下来"通知。`

- [ ] **Step 4: 修改 CLI 与启动接线**

`cmd/groot/main.go`：
1. `var` 块删除 `singleProcess bool`。
2. `init()` 删除 `flag.BoolVar(&singleProcess, "single-process", ...)` 一行。
3. 角色判定改为 `role := lifecycle.DetectRole(os.Getenv(lifecycle.EnvSupervised))`。
4. `ctrl := lifecycle.NewController(role)` 改为 `ctrl := lifecycle.NewController()`。
5. 第 551 行注释改为 `// 停止来源 2：监督进程关闭了 stdin 管道（仅工作进程）`。
6. `printHelp()` 删除 `--single-process` 选项行；「示例」中删除 `groot --single-process        # 单进程运行，不启动监督进程` 一行。

- [ ] **Step 5: 运行测试确认通过**

Run: `go build ./...`
Expected: 退出码 0。

Run: `go test ./internal/lifecycle/ -v`
Expected: 全部 PASS，无 `TestRole_RestartSupported`、`TestController_SingleRejectsRestart`、`TestClusterHandler_SingleModeRejects`。

Run: `go test ./internal/api/... ./internal/cmd/...`
Expected: 全部 PASS（`internal/cmd` 的 status 测试在 Task 3 前仍应通过，因为 `single` 分支尚未删除）。

Run: `gofmt -l cmd internal`
Expected: 无输出。

- [ ] **Step 6: 生成悬空快照（不提交）**

Run:
```bash
cd /Users/bonc/workspace/groot
IDX=$(mktemp -u /tmp/groot-index-XXXXXX)
GIT_INDEX_FILE="$IDX" git read-tree HEAD
GIT_INDEX_FILE="$IDX" git add -A
TREE=$(GIT_INDEX_FILE="$IDX" git write-tree)
SNAP=$(git commit-tree "$TREE" -p HEAD -m "snapshot: remove single-process task2 lifecycle cli")
rm -f "$IDX"
echo "| Task 2 | $SNAP | lifecycle 角色/控制器 + CLI 参数移除 |" >> .superpowers/sdd/remove-single-process/progress.md
echo "$SNAP"
```
Expected: 输出 40 位哈希。

---

### Task 3: 移除 status 的 single 文案

**Files:**
- Modify: `internal/cmd/status.go:246-256`
- Test: `internal/cmd/status_test.go:445-456`

**Interfaces:**
- Consumes: 健康检查可能返回的 `process_mode` 字符串。
- Produces: `processModeLabel(mode string) string` 仅识别 `supervised`，其余原样返回。

- [ ] **Step 1: 改测试为先（红）**

`internal/cmd/status_test.go` 的 `TestProcessModeLabel` 用例表改为：

```go
cases := map[string]string{
	"supervised": "监督进程 + 工作进程（支持重启）",
	"single":     "single",
	"":           "",
	"weird":      "weird",
}
```

`"single": "single"` 固定「旧实例返回 single 时原样显示」这一行为。

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/cmd/ -run TestProcessModeLabel -v`
Expected: FAIL，`processModeLabel("single") = "单进程（不支持重启）", want "single"`。

- [ ] **Step 3: 修改实现**

`internal/cmd/status.go` 删除：

```go
case "single":
	return "单进程（不支持重启）"
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/cmd/ -run 'TestProcessModeLabel|TestPrintStatusOutput_ProcessInfo' -v`
Expected: PASS。

- [ ] **Step 5: 生成悬空快照（不提交）**

Run:
```bash
cd /Users/bonc/workspace/groot
IDX=$(mktemp -u /tmp/groot-index-XXXXXX)
GIT_INDEX_FILE="$IDX" git read-tree HEAD
GIT_INDEX_FILE="$IDX" git add -A
TREE=$(GIT_INDEX_FILE="$IDX" git write-tree)
SNAP=$(git commit-tree "$TREE" -p HEAD -m "snapshot: remove single-process task3 status")
rm -f "$IDX"
echo "| Task 3 | $SNAP | status 移除 single 文案 |" >> .superpowers/sdd/remove-single-process/progress.md
echo "$SNAP"
```
Expected: 输出 40 位哈希。

---

### Task 4: 前端移除 restart_unsupported

**Files:**
- Modify: `web/src/components/settings/ClusterPanel.vue:113-116`
- Modify: `web/src/i18n/messages/zh-cn.ts:327`
- Modify: `web/src/i18n/messages/en.ts:327`

**Interfaces:**
- Consumes: 重启端点不再返回 409 `restart_unsupported`（Task 1 产出）。
- Produces: 前端只处理 `member_not_found` 与通用错误。

- [ ] **Step 1: 确认引用范围**

Run: `grep -rn "restartUnsupported\|restart_unsupported" web/src`
Expected: 恰好 3 处：`ClusterPanel.vue` 的 `if` 分支、`zh-cn.ts` 的文案键、`en.ts` 的文案键。

- [ ] **Step 2: 删除分支与文案**

`web/src/components/settings/ClusterPanel.vue` 删除：

```ts
if (e instanceof ApiError && e.code === 'restart_unsupported') {
  ElNotification.warning({ title: t('cluster.restartTitle'), message: t('cluster.restartUnsupported') })
  return
}
```

`web/src/i18n/messages/zh-cn.ts` 删除 `restartUnsupported: '该实例以单进程模式运行，不支持重启',`。

`web/src/i18n/messages/en.ts` 删除 `restartUnsupported: 'That instance runs in single-process mode and cannot be restarted',`。

- [ ] **Step 3: 构建验证**

Run: `cd web && npm run build`
Expected: 退出码 0，`vue-tsc -b` 无类型错误。

Run: `grep -rn "restartUnsupported\|restart_unsupported" web/src`
Expected: 无输出。

- [ ] **Step 4: 生成悬空快照（不提交）**

Run:
```bash
cd /Users/bonc/workspace/groot
IDX=$(mktemp -u /tmp/groot-index-XXXXXX)
GIT_INDEX_FILE="$IDX" git read-tree HEAD
GIT_INDEX_FILE="$IDX" git add -A
TREE=$(GIT_INDEX_FILE="$IDX" git write-tree)
SNAP=$(git commit-tree "$TREE" -p HEAD -m "snapshot: remove single-process task4 frontend")
rm -f "$IDX"
echo "| Task 4 | $SNAP | 前端移除 restart_unsupported |" >> .superpowers/sdd/remove-single-process/progress.md
echo "$SNAP"
```
Expected: 输出 40 位哈希。

---

### Task 5: README 与测试用例汇总

**Files:**
- Modify: `README.md:322,1197,2766`
- Modify: `tests/TEST_CASES.md:115-121,140,151,166`

**Interfaces:**
- Consumes: 前四个任务完成后的最终行为。
- Produces: 文档只描述双进程模型，不再出现单进程模式。

- [ ] **Step 1: 修改 README**

1. 第 322 行末删除句子：`调试或由容器运行时托管重启的场景可用 \`groot --single-process\` 以单进程运行（该模式不支持 Web 重启）。` 保留前面的双进程说明，句子以「`ps` 中会看到两个 `groot` 进程，属正常现象。」结尾。
2. 第 1197 行删除 `groot --single-process     # 单进程运行（无监督进程，不支持 Web 重启）`，代码块只保留 `groot` 与 `groot -p 9090` 两行。
3. 第 2766 行 `environment` 说明改为：`工作目录、数据库类型（sqlite/mysql/postgres）、日志目录、进程 PID、进程模式（\`supervised\`：由监督进程看护，支持重启）`。

- [ ] **Step 2: 修改测试用例汇总**

`tests/TEST_CASES.md`：
1. `TestDetectRole` 行内容改为 `环境变量 / 默认 → Worker / Supervisor`。
2. `TestRole_ProcessMode` 行内容改为 `角色到 supervised / supervisor 字符串`。
3. 删除 `TestRole_RestartSupported` 行。
4. 删除 `TestController_SingleRejectsRestart` 行。
5. 删除 `TestClusterHandler_SingleModeRejects` 行。
6. 删除 `TestRestart_SelfUnsupported409` 行。
7. `TestProcessModeLabel` 行内容改为 `模式字符串到中文说明，未知值原样返回`。

- [ ] **Step 3: 验证无残留**

Run: `grep -rn "single-process\|单进程\|restart_unsupported\|restartUnsupported" README.md tests/TEST_CASES.md`
Expected: 无输出。

- [ ] **Step 4: 生成悬空快照（不提交）**

Run:
```bash
cd /Users/bonc/workspace/groot
IDX=$(mktemp -u /tmp/groot-index-XXXXXX)
GIT_INDEX_FILE="$IDX" git read-tree HEAD
GIT_INDEX_FILE="$IDX" git add -A
TREE=$(GIT_INDEX_FILE="$IDX" git write-tree)
SNAP=$(git commit-tree "$TREE" -p HEAD -m "snapshot: remove single-process task5 docs")
rm -f "$IDX"
echo "| Task 5 | $SNAP | README/TEST_CASES 更新 |" >> .superpowers/sdd/remove-single-process/progress.md
echo "$SNAP"
```
Expected: 输出 40 位哈希。

---

### Task 6: 全量验证与双进程冒烟

**Files:**
- 无源码修改；仅运行验证并用快照记录最终工作区。

**Interfaces:**
- Consumes: Task 1-5 的全部改动。
- Produces: 验证结论与最终悬空快照。

- [ ] **Step 1: 全仓库残留检查**

Run: `grep -rn "single-process\|restart_unsupported\|restartUnsupported" --exclude-dir=.git --exclude-dir=node_modules --exclude-dir=dist --exclude-dir=docs .`
Expected: 无输出。

Run: `grep -rn "单进程" --exclude-dir=.git --exclude-dir=node_modules --exclude-dir=dist --exclude-dir=docs .`
Expected: 无输出。

- [ ] **Step 2: 格式化、构建与单元测试**

Run: `gofmt -l cmd internal`
Expected: 无输出。

Run: `go build ./...`
Expected: 退出码 0。

Run: `go test ./internal/...`
Expected: 全部 `ok`，无 `FAIL`，退出码 0。

Run: `cd web && npm run build`
Expected: 退出码 0。

- [ ] **Step 3: 构建二进制并冒烟双进程**

Run:
```bash
cd /Users/bonc/workspace/groot
go build -o dist/groot ./cmd/groot
HOME_TMP=$(mktemp -d /tmp/groot-home-XXXXXX)
GROOT_HOME="$HOME_TMP" ./dist/groot init >/tmp/groot-init.log 2>&1
GROOT_HOME="$HOME_TMP" ./dist/groot -p 18089 >/tmp/groot-smoke.log 2>&1 &
SUP=$!
for i in $(seq 1 30); do
  if curl -sf http://127.0.0.1:18089/web/health >/tmp/groot-health.json; then break; fi
  sleep 1
done
echo "supervisor=$SUP worker=$(pgrep -P "$SUP" -f groot)"
ps -o pid,ppid,command -p "$SUP" $(pgrep -P "$SUP" -f groot)
grep -o '"process_mode":"supervised"' /tmp/groot-health.json
grep -o '"pid":"[0-9]*"' /tmp/groot-health.json
kill -TERM "$SUP"
wait "$SUP"
echo "supervisor_exit=$?"
sleep 1
pgrep -f "dist/groot -p 18089" || echo "no leftover groot"
rm -rf "$HOME_TMP"
```
Expected:
- `ps` 输出两行 `groot`：监督进程（父 PID 为 shell）与工作进程（父 PID 为监督进程 PID）。
- 健康检查输出包含 `"process_mode":"supervised"` 与一个数字 PID。
- `supervisor_exit=0`。
- 最后输出 `no leftover groot`，端口 18089 已释放。

- [ ] **Step 4: 验证旧参数被拒绝**

Run: `./dist/groot --single-process; echo "exit=$?"`
Expected: stderr 包含 `flag provided but not defined: -single-process`，`exit=2`，不启动任何进程。

- [ ] **Step 5: 生成最终悬空快照**

Run:
```bash
cd /Users/bonc/workspace/groot
IDX=$(mktemp -u /tmp/groot-index-XXXXXX)
GIT_INDEX_FILE="$IDX" git read-tree HEAD
GIT_INDEX_FILE="$IDX" git add -A
TREE=$(GIT_INDEX_FILE="$IDX" git write-tree)
SNAP=$(git commit-tree "$TREE" -p HEAD -m "snapshot: remove single-process final")
rm -f "$IDX"
echo "| Task 6 | $SNAP | 全量验证与冒烟 |" >> .superpowers/sdd/remove-single-process/progress.md
echo "$SNAP"
```
Expected: 输出 40 位哈希；`git status` 仍显示改动保留在工作区。
