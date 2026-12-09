# MCP 工具可用范围与加载期校验 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 MCP 加载时核对 `tools` 白名单中配置了但 Server 未报告的工具名，记 WARN 并经 `/web/health` 暴露；同时把用户手册的 MCP 章节按实现重写。

**Architecture:** 校验在 `Manager.registerLocked` 完成——它同时持有配置与本次发现结果，不需额外网络请求；结果存入 `Manager.missingTools`，经 `MCPInfo.MissingTools` 传到健康检查。文档任务独立收尾。

**Tech Stack:** Go 1.2x、Hertz、zap、`mark3labs/mcp-go`、`cloudwego/eino-ext/components/tool/mcp`；测试用 Go 标准库 `testing`。

**Spec:** `docs/superpowers/specs/2026-12-09-mcp-tool-allowlist-and-validation-design.md`

## Global Constraints

- 项目目录规范、测试规范、命名一致性规范见根目录 `CLAUDE.md`，必须遵守。
- 不创建分支、不使用 worktree，直接在 `master` 工作区开发。
- 不执行 `git commit`。每个任务结束后用悬空快照记录工作区状态：`git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "<task>"`，不触碰 HEAD、索引与分支。
- Go 代码用 `gofmt` 格式化；标识符命名沿用既有名字（`MissingTools`、`missingTools`）。
- 单测位置：与源码同目录的 `*_test.go`。
- 用户手册只改根目录 `README.md`；设计文档只改 `docs/superpowers/` 下文件。

## Review Focus

- `"tools": []` 空数组：必须等同于不配置（放行全部），不能变成"一个都不放行"。
- 工具发现失败（`discoveryError != ""`）：不写 `missing_tools`，不能让配置的每个工具都被误报为缺失。
- 同一 MCP 重新注册后，上一轮的 `missing_tools` 必须被清除。
- `isActive` 缺省为 false：MCP 不连接、不进注册表，也不出现在 `/health`。
- 配置工具名与 Server 工具名精确匹配：大小写不同、前后空格都必须判为缺失。
- 不同 MCP 暴露同名工具时，Agent 内只有一个生效（后加载覆盖先加载），白名单不解决该冲突——文档需写明。

---

### Task 1: Manager 记录缺失工具

**Files:**
- Modify: `internal/mcp/manager.go`
- Test: `internal/mcp/manager_test.go`

**Interfaces:**
- Consumes: `MCPConfig.Tools []ToolDefinition`、`registerLocked(config *MCPConfig, tools []ToolDefinition, discoveryError string)`。
- Produces:
  - `func missingConfiguredTools(configured, discovered []ToolDefinition) []string`
  - `Manager.missingTools map[string][]string`
  - `MCPInfo.MissingTools []string`
  - `registerLocked` 在 `discoveryError == ""` 时写入或清除 `m.missingTools[config.Name]`，并在非空时记 WARN。

- [ ] **Step 1: 写失败的测试**

在 `internal/mcp/manager_test.go` 追加：

```go
func TestMissingConfiguredTools(t *testing.T) {
	td := func(names ...string) []ToolDefinition {
		out := make([]ToolDefinition, len(names))
		for i, n := range names {
			out[i] = ToolDefinition{Name: n}
		}
		return out
	}
	cases := []struct {
		name       string
		configured []ToolDefinition
		discovered []ToolDefinition
		want       []string
	}{
		{"未配置白名单", nil, td("a", "b"), nil},
		{"全部存在", td("a", "b"), td("a", "b", "c"), nil},
		{"一个缺失", td("a", "x"), td("a", "b"), []string{"x"}},
		{"保持配置顺序", td("y", "a", "x"), td("a"), []string{"y", "x"}},
		{"重复名称只记一次", td("x", "x"), td("a"), []string{"x"}},
		{"精确匹配区分大小写", td("Read_File"), td("read_file"), []string{"Read_File"}},
		{"前后空格视为不同名称", td(" read_file"), td("read_file"), []string{" read_file"}},
		{"Server 无工具时全部缺失", td("a", "b"), nil, []string{"a", "b"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := missingConfiguredTools(c.configured, c.discovered)
			if len(got) != len(c.want) {
				t.Fatalf("missingConfiguredTools() = %v, want %v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("missingConfiguredTools()[%d] = %q, want %q", i, got[i], c.want[i])
				}
			}
		})
	}
}

func TestManager_RegisterRecordsMissingTools(t *testing.T) {
	mgr := newTestManager()
	cfg := &MCPConfig{
		Name: "fs", Type: MCPTypeStdio, IsActive: true,
		Tools: []ToolDefinition{{Name: "read_file"}, {Name: "write_filee"}, {Name: "read_file"}},
	}
	mgr.Register(cfg, []ToolDefinition{{Name: "read_file"}}, "")

	infos := mgr.ListWithToolCount()
	if len(infos) != 1 {
		t.Fatalf("expected 1 MCP, got %d", len(infos))
	}
	got := infos[0].MissingTools
	if len(got) != 1 || got[0] != "write_filee" {
		t.Fatalf("MissingTools = %v, want [write_filee]", got)
	}
	if infos[0].ToolCount != 1 {
		t.Errorf("ToolCount = %d, want 1", infos[0].ToolCount)
	}
}

func TestManager_RegisterClearsMissingTools(t *testing.T) {
	mgr := newTestManager()
	cfg := &MCPConfig{Name: "fs", Type: MCPTypeStdio, IsActive: true,
		Tools: []ToolDefinition{{Name: "read_file"}, {Name: "write_file"}}}
	mgr.Register(cfg, []ToolDefinition{{Name: "read_file"}}, "")
	if len(mgr.ListWithToolCount()[0].MissingTools) == 0 {
		t.Fatal("expected missing tools after first register")
	}

	mgr.Register(cfg, []ToolDefinition{{Name: "read_file"}, {Name: "write_file"}}, "")
	if got := mgr.ListWithToolCount()[0].MissingTools; len(got) != 0 {
		t.Fatalf("MissingTools = %v, want empty after re-register", got)
	}
}

func TestManager_RegisterDiscoveryErrorSkipsMissingTools(t *testing.T) {
	mgr := newTestManager()
	cfg := &MCPConfig{Name: "broken", Type: MCPTypeStdio, IsActive: true,
		Tools: []ToolDefinition{{Name: "read_file"}}}
	mgr.Register(cfg, nil, "connection refused")

	if got := mgr.ListWithToolCount()[0].MissingTools; len(got) != 0 {
		t.Fatalf("MissingTools = %v, want empty when discovery failed", got)
	}
}

func TestManager_UnregisterClearsMissingTools(t *testing.T) {
	mgr := newTestManager()
	cfg := &MCPConfig{Name: "fs", Type: MCPTypeStdio, IsActive: true,
		Tools: []ToolDefinition{{Name: "read_file"}, {Name: "write_file"}}}
	mgr.Register(cfg, []ToolDefinition{{Name: "read_file"}}, "")
	mgr.Unregister("fs")

	if _, ok := mgr.missingTools["fs"]; ok {
		t.Fatal("missingTools entry should be removed on unregister")
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

Run: `go test ./internal/mcp/ -run 'TestMissingConfiguredTools|TestManager_RegisterRecordsMissingTools|TestManager_RegisterClearsMissingTools|TestManager_RegisterDiscoveryErrorSkipsMissingTools|TestManager_UnregisterClearsMissingTools' -v`
Expected: 编译失败，`undefined: missingConfiguredTools`、`infos[0].MissingTools undefined`。

- [ ] **Step 3: 实现**

`internal/mcp/manager.go`：

1. `Manager` 结构体加字段 `missingTools map[string][]string // 配置了但 Server 未报告的工具名 (MCP name → 名称)`，`NewManager` 里初始化。
2. `MCPInfo` 加字段 `MissingTools []string`。
3. `registerLocked` 在现有注册逻辑之后加入：

```go
if discoveryError == "" {
	if missing := missingConfiguredTools(config.Tools, tools); len(missing) > 0 {
		m.missingTools[config.Name] = missing
		m.logger.Warn("MCP 配置的工具在 Server 上不存在",
			zap.String("name", config.Name), zap.Strings("missing", missing))
	} else {
		delete(m.missingTools, config.Name)
	}
} else {
	delete(m.missingTools, config.Name)
}
```

4. `Unregister` 删除 MCP 时同步 `delete(m.missingTools, name)`。
5. `ListWithToolCount` 构造 `MCPInfo` 时填 `MissingTools: m.missingTools[config.Name]`。
6. 新增纯函数（放在 `registerLocked` 附近）：

```go
// missingConfiguredTools 返回配置的 tools 中未出现在 discovered 里的名称，
// 按配置顺序去重；discovered 为空表示 Server 未报告任何工具。
func missingConfiguredTools(configured, discovered []ToolDefinition) []string {
	if len(configured) == 0 {
		return nil
	}
	have := make(map[string]struct{}, len(discovered))
	for _, t := range discovered {
		have[t.Name] = struct{}{}
	}
	seen := make(map[string]struct{}, len(configured))
	var missing []string
	for _, t := range configured {
		if _, ok := have[t.Name]; ok {
			continue
		}
		if _, dup := seen[t.Name]; dup {
			continue
		}
		seen[t.Name] = struct{}{}
		missing = append(missing, t.Name)
	}
	return missing
}
```

- [ ] **Step 4: 运行测试，确认通过**

Run: `go test ./internal/mcp/... -v`
Expected: 全部 PASS，含既有用例。

- [ ] **Step 5: 格式化并记录快照**

```bash
gofmt -l internal/mcp
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "feat(mcp): 记录配置了但 Server 未报告的工具名"
```

`gofmt -l` 无输出。

---

### Task 2: `/web/health` 输出 missing_tools

**Files:**
- Modify: `internal/api/handler/health.go`
- Test: `internal/api/handler/health_test.go`

**Interfaces:**
- Consumes: `mcp.MCPInfo`（含 `MissingTools []string`）、`mcp.Manager.ListWithToolCount()`。
- Produces: `func mcpHealthInfos(infos []mcp.MCPInfo, log *logger.Logger) []map[string]interface{}`；`Serve` 用其返回值作为 `checks.mcp_servers.info`。

- [ ] **Step 1: 写失败的测试**

在 `internal/api/handler/health_test.go` 追加（需要 import `github.com/zfd81/groot/internal/logger` 与 `github.com/zfd81/groot/internal/mcp`）：

```go
func TestMCPHealthInfos(t *testing.T) {
	infos := []mcp.MCPInfo{
		{Name: "fs", Type: mcp.MCPTypeStdio, Description: "文件操作", IsActive: true, ToolCount: 2,
			MissingTools: []string{"write_filee"}},
		{Name: "ok", Type: mcp.MCPTypeSSE, IsActive: true, ToolCount: 3},
		{Name: "broken", Type: mcp.MCPTypeStdio, IsActive: true, Error: "connection refused"},
	}
	got := mcpHealthInfos(infos, logger.NewNop())
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}

	if v, ok := got[0]["missing_tools"]; !ok {
		t.Fatal("fs: missing_tools absent")
	} else if list, ok := v.([]string); !ok || len(list) != 1 || list[0] != "write_filee" {
		t.Fatalf("fs: missing_tools = %#v", v)
	}
	if got[0]["tools_count"] != 2 {
		t.Errorf("fs: tools_count = %v, want 2", got[0]["tools_count"])
	}

	if _, ok := got[1]["missing_tools"]; ok {
		t.Error("ok: missing_tools should be omitted when empty")
	}
	if _, ok := got[2]["missing_tools"]; ok {
		t.Error("broken: missing_tools should be omitted when discovery failed")
	}
	if got[2]["error"] != "connection refused" {
		t.Errorf("broken: error = %v", got[2]["error"])
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

Run: `go test ./internal/api/handler/ -run TestMCPHealthInfos -v`
Expected: 编译失败，`undefined: mcpHealthInfos`。

- [ ] **Step 3: 实现**

把 `Serve` 中构造 `mcpInfos` 的循环原样搬进新函数，并加入 `missing_tools`：

```go
// mcpHealthInfos 把 MCP 状态转为健康检查响应中的 info 列表，error 与
// missing_tools 仅在非空时出现。
func mcpHealthInfos(infos []mcp.MCPInfo, log *logger.Logger) []map[string]interface{} {
	result := make([]map[string]interface{}, 0, len(infos))
	for _, info := range infos {
		item := map[string]interface{}{
			"name":        info.Name,
			"type":        info.Type,
			"description": info.Description,
			"isActive":    info.IsActive,
			"tools_count": info.ToolCount,
		}
		if info.Error != "" {
			item["error"] = info.Error
			log.Error("MCP has discovery error",
				zap.String("name", info.Name), zap.String("error", info.Error))
		}
		if len(info.MissingTools) > 0 {
			item["missing_tools"] = info.MissingTools
		}
		result = append(result, item)
	}
	return result
}
```

`Serve` 中改为 `mcpInfos := mcpHealthInfos(h.mcpManager.ListWithToolCount(), h.logger)`，删除原循环。

- [ ] **Step 4: 运行测试，确认通过**

Run: `go test ./internal/api/handler/... -v`
Expected: 全部 PASS。

- [ ] **Step 5: 格式化并记录快照**

```bash
gofmt -l internal/api/handler
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "feat(health): MCP 条目输出 missing_tools"
```

---

### Task 3: 修订 MCP 设计文档

**Files:**
- Modify: `docs/superpowers/specs/2026-05-10-mcp-design.md`

**Interfaces:** 无代码接口；内容必须与 Task 1、Task 2 的实现一致。

- [ ] **Step 1: 修正与实现不符的内容**

- 所有 MCP 配置目录由 `{GROOT_HOME}/mcp/` 改为 `{GROOT_HOME}/agents/{agent}/mcp/`，并说明每个 Agent 各自加载、修改后需重启。
- 删除不存在的 `groot mcp` CLI 说明与 `internal/cmd/mcp.go` 条目。
- `Manager` 结构体片段补 `missingTools map[string][]string`；方法表补 `missingConfiguredTools` 说明。
- 在「按名过滤」之后新增「加载期校验」小节：规则、日志、`MCPInfo.MissingTools`、`/web/health` 的 `missing_tools` 字段（照抄 spec 1.3.2、1.3.3）。

- [ ] **Step 2: 追加迭代说明章节**

文档末尾新增「## 迭代说明」，写明：新增缺失工具校验与 `missing_tools`；修正配置目录与已移除 CLI 的描述。功能设计正文不出现对比性表述。

- [ ] **Step 3: 核对**

Run: `grep -n '{GROOT_HOME}/mcp/\|internal/cmd/mcp.go\|groot mcp' docs/superpowers/specs/2026-05-10-mcp-design.md`
Expected: 无输出（除历史说明中明确标注已移除者外，不得残留）。

Run: `grep -n 'missing_tools\|missingTools' docs/superpowers/specs/2026-05-10-mcp-design.md`
Expected: 至少覆盖字段、校验规则、接口三处。

- [ ] **Step 4: 记录快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "docs(mcp): 修订设计文档并补充缺失工具校验"
```

---

### Task 4: 重写用户手册 MCP 章节

**Files:**
- Modify: `README.md`（5.2 全章；7.17 健康检查的字段表与响应示例）

**Interfaces:** 无代码接口；内容必须与 `internal/mcp/config.go`、`manager.go`、`internal/api/handler/health.go` 的实现一致。

- [ ] **Step 1: 重写 5.2 章节**

结构固定为：

- `5.2.1 配置目录与生效方式`：`{GROOT_HOME}/agents/{agent}/mcp/`，一个 MCP 一个 JSON；同一 Agent 内 `name` 应唯一（重名时后加载覆盖先加载）；新增、修改、删除后需重启。
- `5.2.2 连接类型`：保留现有三行表格。
- `5.2.3 配置字段`：先给通用字段表，再按 `stdio` / `sse` / `streamable_http` 给类型专属字段与示例。必须写明的语义：
  - `name` 必填；同时是 `GET /web/tools` 的分组名与 `/web/health` 条目的 `name`。
  - `description` 用于 `/web/tools` 分组标题与 `/web/health` 展示，**不是**工具描述；工具描述始终来自 Server。
  - `isActive` 省略即为 false：不连接、不发现工具，也不出现在 `/web/health`；要启用必须显式写 `true`。
  - `args` 支持 `${VAR}` 与 `~` 展开。
  - `env` 支持 `${VAR}`，与进程环境变量合并后传给子进程。
  - `headers` 用于连接、初始化、工具发现与工具调用，支持 `${VAR}`；不得覆盖传输层必需请求头。
  - JSON 解析失败或 `name` 为空时该文件被跳过，启动日志记 ERROR。
- `5.2.4 工具发现与可用范围`：
  - 启动时连接并握手（30 秒超时），随后取 Server 工具清单；单个 MCP 失败不影响其他 MCP。
  - 不写 `tools`：放行全部；写 `tools`：只放行列出项；`"tools": []` 等同不写。
  - 精确匹配、区分大小写、不支持通配符；每项只需 `name`，描述与参数 Schema 不覆盖。
  - 未放行的工具不注册：模型看不到、无法调用，`GET /web/tools` 也不显示，`tools_count` 只计放行后的数量。
  - 该字段按 Agent、按 MCP 生效。
- `5.2.5 配置核对`：
  - `tools` 中写了 Server 上没有的名称：加载时记 WARN，`GET /web/health` 对应条目出现 `missing_tools`；加载本身不受影响。
  - 工具发现失败的 MCP 在 `/web/health` 中出现 `error`，工具数为 0。
  - 不同 MCP 暴露同名工具时，Agent 内后加载的覆盖先加载的。
  - 修改配置后需要重启生效。

- [ ] **Step 2: 更新 7.17 健康检查**

- `mcp_servers` 检查项说明补：条目可含 `error`（工具发现失败）与 `missing_tools`（配置了但 Server 未报告的工具名，仅在非空时出现）。
- 健康响应示例的 `mcp_servers.info` 增加一条带 `missing_tools` 的示例。

- [ ] **Step 3: 核对**

Run: `grep -n 'tools' README.md | sed -n '1,40p'`
Expected: 5.2 章节同时出现 `tools`、`missing_tools`、`tools_count`。

Run: `grep -n '^#### 5\.2' README.md`
Expected: 依次为 5.2.1、5.2.2、5.2.3、5.2.4、5.2.5。

Run: `grep -n '{GROOT_HOME}/mcp\|root.*mcp/' README.md`
Expected: 无输出。

- [ ] **Step 4: 记录快照**

```bash
git add -A && tree=$(git write-tree) && git commit-tree "$tree" -m "docs(readme): 重写 MCP 使用章节并补充工具放行与配置核对"
```

---

## Self-Review

- Spec 1.2 每一项都有落点：按名放行/默认全量/精确匹配/定义以 Server 为准 → Task 4 文档；加载期校验 → Task 1；状态可见 → Task 2；影响面一致 → Task 1、Task 2 与 Task 4。
- 名称一致：`missingConfiguredTools`、`Manager.missingTools`、`MCPInfo.MissingTools`、`missing_tools` 在四个任务中拼写一致。
- Review Focus 六项均有测试或文档落点：空数组语义（Task 4）、发现失败不写（Task 1 测试）、重新注册清除（Task 1 测试）、`isActive` 缺省（Task 4）、精确匹配（Task 1 测试）、同名冲突（Task 4）。
