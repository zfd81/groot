# 技能目录递归删除 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 `agents/<agent>/skills/<skill>`（含 `SKILL.md`）一次删除整个目录；普通目录仍需为空，所有删除仍弹二次确认。

**Architecture:** 后端在 `canDeleteRecursively` 中增加「技能目录」准入：路径恰为四段 `agents/<agent>/skills/<skill>`、真实目录、且直接包含常规文件 `SKILL.md`。前端确认流程不变。其余删除、保护与别名规则不变。

**Tech Stack:** Go 1.26（Hertz 后端）、Vue 3 + TypeScript + Element Plus、pytest 系统测试。

**Spec:** `docs/superpowers/specs/2026-12-14-skill-recursive-delete-design.md`

## Global Constraints

- 所有开发直接在 `master` 工作区，禁止创建分支/worktree；禁止 git 提交，除非用户明确要求。
- 每个 `internal/` 行为变更配套 Go 单测，测试与源码同目录。
- 不引入新测试框架；Python 测试只做语法检查，用户运行。
- `gofmt`；前端沿用现有无分号、单引号、2 空格风格。
- 设计文档功能部分正面陈述，差异只写迭代说明。
- 删除仍为单次 API 调用；不新增批量删除或逐层清理入口。

## Review Focus

- `agents/<agent>/skills/<skill>` 没有 `SKILL.md` 时仍必须返回「目录非空」，不能误递归。
- `SKILL.md` 是目录而不是文件时不得视为技能标记。
- 经符号链接/目录别名访问技能目录时只移除链接本身，不递归目标。
- `agents/<agent>/skills` 根目录仍然不可删除。
- 技能目录删除仍弹二次确认；确认后一次递归删除。

---

### Task 1: 后端技能目录递归删除

**Files:**
- Modify: `internal/webfiles/service.go`
- Test: `internal/webfiles/service_test.go`
- Test: `internal/api/handler/files_test.go`

**Interfaces:**
- Produces（包内）：
  - `const skillManifestFile = "SKILL.md"`
  - `func isSkillPath(n string) bool`：恰为 `agents/<agent>/skills/<skill>` 四段，首段字面 `agents`、第三段字面 `skills`，两段名称非空。
  - `func hasSkillManifest(abs string) bool`：`os.Lstat(filepath.Join(abs, skillManifestFile))` 成功且 `Mode().IsRegular()`（严格常规文件，符号链接与 FIFO 不算）。
  - `func canDeleteRecursively(n, real, abs string) bool`：新增技能分支。

- [ ] **Step 1: 写失败测试**

在 `service_test.go` 增加：

```go
func TestDelete_SkillDirRecursive(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustWriteFile(t, home, "agents/groot/skills/groot-skill/SKILL.md", "---\nname: groot-skill\n---\n")
	mustWriteFile(t, home, "agents/groot/skills/groot-skill/scripts/a.py", "x")
	mustAgent(t, home, "a")
	mustWriteFile(t, home, "agents/a/skills/s/SKILL.md", "---\nname: s\n---\n")
	mustWriteFile(t, home, "agents/a/skills/s/scripts/a.py", "x")
	for _, p := range []string{"agents/groot/skills/groot-skill", "agents/a/skills/s"} {
		if err := svc.Delete(p); err != nil { t.Fatalf("Delete(%s): %v", p, err) }
		mustNotExist(t, home, p)
	}
}

func TestDelete_SkillWithoutManifestNotRecursive(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	mustWriteFile(t, home, "agents/a/skills/plain/notes.md", "x")
	if err := svc.Delete("agents/a/skills/plain"); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("无 SKILL.md 的非空目录应 ErrNotEmpty, got %v", err)
	}
	mustExist(t, home, "agents/a/skills/plain/notes.md")
}

func TestDelete_SkillManifestDirNotRecursive(t *testing.T) {
	svc, home := newServiceForTest(t)
	mustAgent(t, home, "a")
	mustMkdirAll(t, home, "agents/a/skills/s/SKILL.md")
	mustWriteFile(t, home, "agents/a/skills/s/notes.md", "x")
	if err := svc.Delete("agents/a/skills/s"); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("SKILL.md 为目录时应 ErrNotEmpty, got %v", err)
	}
}
```

同时修改既有断言：
- `TestService_Delete` 中 `agents/groot/skills/my-skill`（fixture 含 `SKILL.md`）改为删除成功并 `mustNotExist`；不再期望 `ErrNotEmpty`。
- `TestDelete_OtherNonEmptyDirStillRejected` 的 `agents/a/skills/s/SKILL.md` 改为 `agents/a/skills/s/notes.md`，使其成为无 `SKILL.md` 的普通目录，继续断言 `ErrNotEmpty`。

`files_test.go` 增加：

```go
func TestFilesHandler_DeleteSkillRecursive(t *testing.T) {
	h, home := newFilesHandlerForTest(t)
	mustWrite(home, "agents/groot/skills/demo/SKILL.md", "---\nname: demo\n---\n")
	rc := deleteCtx("path=agents/groot/skills/demo")
	h.Delete(context.Background(), rc)
	if rc.Response.StatusCode() != 200 { t.Fatalf("status=%d body=%s", rc.Response.StatusCode(), rc.Response.Body()) }
	if _, err := os.Stat(filepath.Join(home, "agents/groot/skills/demo")); !os.IsNotExist(err) { t.Errorf("技能目录未删除: %v", err) }
}
```

（若测试 helper 名称不同，按文件内现有 helper 适配。）

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/webfiles -run 'TestDelete_Skill' -v`
Expected: FAIL（技能目录被 `ErrNotEmpty` 拒绝）。

- [ ] **Step 3: 实现**

`service.go`：
- 定义 `skillManifestFile`、`isSkillPath`、`hasSkillManifest`。
- `Delete` 的目录分支调用 `canDeleteRecursively(n, real, abs)`。
- `canDeleteRecursively` 在 plugins/agents 分支之后增加：
  ```go
  return isSkillPath(n) && hasSkillManifest(abs)
  ```
- 更新 `Delete` 与 `canDeleteRecursively` 的文档注释：递归删除对象为「完整 Agent 目录、完整插件目录、完整技能目录」。

- [ ] **Step 4: 运行测试**

Run: `gofmt -w internal/webfiles internal/api/handler && go test ./internal/webfiles ./internal/api/handler -count=1`
Expected: PASS。

- [ ] **Step 5: 快照** 由控制器执行，实施者不做 git 操作。

---

### Task 2: 文档与系统测试

**Files:**
- Modify: `README.md`
- Modify: `docs/superpowers/specs/2026-09-13-file-panel-design.md`
- Modify: `tests/TEST_CASES.md`
- Modify: `tests/python/test_files_api.py`

**Interfaces:**
- Consumes: Task 1 的后端行为（无编译依赖）。

- [ ] **Step 1: 文档与台账**

- `README.md` 文件面板规则：技能目录可整体删除但仍有二次确认；普通目录仍需为空；`skills/` 根不可删。
- `2026-09-13-file-panel-design.md`：功能设计部分更新删除规则；新增 `### 2.6 技能目录递归删除迭代` 链接 `2026-12-14-skill-recursive-delete-design.md` 并列出差异。
- `tests/TEST_CASES.md`：在文件面板小节增加「技能目录一次删除」「无 SKILL.md 的非空目录仍拒绝」「技能删除仍有二次确认」。
- `tests/python/test_files_api.py`：`TestFilesCrud.test_full_lifecycle` 第 6 步改为直接删除含 `SKILL.md` 的技能目录并断言 200、目录消失；清理步骤相应简化；模块 docstring 说明技能目录递归删除。

- [ ] **Step 2: 验证**

Run: `python3 -m py_compile tests/python/test_files_api.py`
Expected: 无输出、退出码 0。

- [ ] **Step 3: 快照** 由控制器执行，实施者不做 git 操作。
