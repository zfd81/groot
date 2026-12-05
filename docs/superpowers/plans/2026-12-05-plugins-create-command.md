# 插件创建命令 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 新增 `groot plugins create [插件名]`，在 `{GROOT_HOME}/plugins/` 下校验名称并生成可被 Groot 直接加载的插件骨架。

**Architecture:** 校验与创建放进 `internal/plugin`，复用 `Discover` 与现有命名规则；命令层负责交互循环、参数模式、创建后复核与输出；`main.go` 增加分发与帮助；最后同步 README 与插件开发手册。骨架内容只来自二进制内嵌模板，不读取磁盘 `_template/`。

**Tech Stack:** Go 1.2x 标准库（`embed`、`os`、`bufio`、`regexp`）、Go 标准测试框架。

**Spec:** [插件创建命令设计文档](../specs/2026-12-05-plugins-create-command-design.md)。实施者必须同时阅读设计文档；本计划只写设计文档没有定下的实施决定。

## Global Constraints

- 直接在 `master` 工作区开发。不建分支、不建 worktree、不执行 `git commit`、不改动 HEAD 与真实索引。
- 每个任务结束时做悬空快照，SHA 与本任务的验证输出摘要记入 `.superpowers/sdd/plugins-create/progress.md`：

  ```bash
  IDX="$(git rev-parse --git-dir)/sdd-snapshot-index"
  GIT_INDEX_FILE="$IDX" git read-tree HEAD
  GIT_INDEX_FILE="$IDX" git add -A
  tree=$(GIT_INDEX_FILE="$IDX" git write-tree)
  git commit-tree "$tree" -p HEAD -m "snapshot: task N <name>"
  ```

- 每个任务开始前加载 `superpowers:test-driven-development`，按红/绿循环执行。
- 单元测试只写 Go 标准测试，放在与源码同目录的 `*_test.go`；不新增测试目录，不写 Python 测试。
- 修改的 Go 文件运行 `gofmt -w`。编译产物只输出到 `dist/`，命令为 `go build -o dist/groot ./cmd/groot`。
- 命令输出、错误文案、帮助文本一律使用中文，沿用 `internal/cmd/plugins.go` 的措辞风格。
- 不改动 `plugin.yaml` 的写入逻辑，不安装依赖，不重启服务。
- 文档遵守项目输出结构规范：功能设计部分只做正面陈述，差异写在迭代说明章节。

## Review Focus

设计文档隐含、容易漏测的五种情况，各自的测试已写入对应任务：

1. 交互模式输入非法名（如 `WordCount`）：打印原因后继续提示，进程不退出。（Task 3）
2. 交互模式输入空行或 EOF：打印 `已取消`，不创建任何目录，退出码 0。（Task 3）
3. 保留名 `healthz`、与已有插件精确重名、`-`/`_` 换算后重名、与无效插件目录重名：全部拒绝。（Task 1）
4. `{GROOT_HOME}/plugins` 不存在或不是目录：报错并指向 `groot plugins init`，不创建任何内容。（Task 3）
5. 磁盘 `_template/` 被改动：`create` 生成的文件仍与内嵌模板逐字节一致。（Task 2）

---

### Task 1: 插件名称校验

**Files:**
- Create: `internal/plugin/create.go`
- Test: `internal/plugin/create_test.go`

**Interfaces:**
- Consumes: `Discover(pluginsDir string, cfg GlobalConfig) []Plugin`、`pluginNamePattern`、`reservedPluginNames`（均在同包 `discover.go`）。
- Produces: `func ValidateNewPluginName(pluginsDir, name string) error` —— 校验通过返回 nil；失败返回可读中文错误。后续 `CreatePlugin` 与命令层都调用它。

- [ ] **Step 1: 写失败测试**

在 `internal/plugin/create_test.go`（`package plugin`）写表驱动测试，复用同包 `discover_test.go` 的 `mkFiles`：

```go
func TestValidateNewPluginName(t *testing.T) {
	root := t.TempDir()
	mkFiles(t, root, "asr-router", "app/__init__.py", "app/main.py", "requirements.txt")
	mkFiles(t, root, "asr_router2", "app/__init__.py", "app/main.py", "requirements.txt")
	if err := os.MkdirAll(filepath.Join(root, "broken"), 0o755); err != nil { // 无效插件目录也占用名称
		t.Fatal(err)
	}

	tests := []struct{ name, in, want string }{
		{"valid", "word-count", ""},
		{"valid underscore", "word_count", ""},
		{"empty", "", "插件名不能为空"},
		{"uppercase", "WordCount", "不符合命名规则"},
		{"leading dash", "-word", "不符合命名规则"},
		{"leading underscore", "_word", "不符合命名规则"},
		{"dot", "word.count", "不符合命名规则"},
		{"space", "word count", "不符合命名规则"},
		{"slash", "a/b", "不符合命名规则"},
		{"reserved", "healthz", "保留名称"},
		{"exact collision", "asr-router", "与已有插件"},
		{"normalized collision", "asr-router2", "换算后相同"},
		{"invalid dir collision", "broken", "与已有插件"},
	}
	// 遍历：err == nil 当 want == ""，否则 strings.Contains(err.Error(), want)
}

func TestValidateNewPluginName_TargetExists(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "taken"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateNewPluginName(root, "taken"); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("err = %v, want 已存在", err)
	}
}
```

- [ ] **Step 2: 运行测试确认红灯**

Run: `go test ./internal/plugin/ -run TestValidateNewPluginName -v`
Expected: FAIL，`undefined: ValidateNewPluginName`。

- [ ] **Step 3: 实现 `ValidateNewPluginName`**

按以下顺序返回错误，文案与设计文档 §1.3.3 表格逐字一致：

1. `name == ""` → `插件名不能为空`。
2. 不匹配 `pluginNameRe` → `插件名 %q 不符合命名规则 %s`（`%s` 为 `pluginNamePattern`）。
3. `reservedPluginNames[name]` → `插件名 %q 是保留名称（SDK 健康端点 /healthz）`。
4. 遍历 `Discover(pluginsDir, DefaultGlobalConfig())`：
   - `p.Name == name` → `插件名 %q 与已有插件 %q 重名`；
   - `strings.ReplaceAll(p.Name, "-", "_") == strings.ReplaceAll(name, "-", "_")` → `插件名 %q 与已有插件 %q 重名（- 与 _ 换算后相同）`。
5. `os.Stat(filepath.Join(pluginsDir, name))`：存在（文件或目录）→ `插件目录 %s 已存在`；错误不是 `os.IsNotExist` → `检查插件目录 %s 失败: %w`。

- [ ] **Step 4: 运行测试确认绿灯**

Run: `go test ./internal/plugin/ -run TestValidateNewPluginName -v`
Expected: PASS。

- [ ] **Step 5: 快照**

执行 Global Constraints 中的快照命令，message 为 `snapshot: task 1 plugin name validation`，SHA 写入 `.superpowers/sdd/plugins-create/progress.md`。

---

### Task 2: 创建插件骨架

**Files:**
- Modify: `internal/plugin/create.go`
- Modify: `internal/plugin/template/_template/app/main.py:1`
- Test: `internal/plugin/create_test.go`

**Interfaces:**
- Consumes: `ValidateNewPluginName`（Task 1）、`assets.ReadFile("template/_template/<相对路径>")`、`Discover`。
- Produces: `func CreatePlugin(pluginsDir, name string) ([]string, error)` —— 返回新建文件的绝对路径（顺序：`app/__init__.py`、`app/main.py`、`requirements.txt`）。

- [ ] **Step 1: 改模板首行**

把 `internal/plugin/template/_template/app/main.py` 的首行 docstring 改为：

```python
"""插件入口：handle 是本插件唯一的处理函数。"""
```

其余内容不动。

- [ ] **Step 2: 写失败测试**

在 `internal/plugin/create_test.go` 追加：

```go
func TestCreatePlugin_WritesEmbeddedTemplate(t *testing.T) {
	root := t.TempDir()
	// 磁盘上的 _template 被改动也不影响生成内容
	tampered := filepath.Join(root, "_template", "app")
	if err := os.MkdirAll(tampered, 0o755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(tampered, "main.py"), []byte("# tampered\n"), 0o644); err != nil { t.Fatal(err) }

	paths, err := CreatePlugin(root, "word-count")
	if err != nil { t.Fatalf("unexpected error: %v", err) }

	for _, rel := range []string{"app/__init__.py", "app/main.py", "requirements.txt"} {
		got, err := os.ReadFile(filepath.Join(root, "word-count", filepath.FromSlash(rel)))
		if err != nil { t.Fatalf("read %s: %v", rel, err) }
		want, err := assets.ReadFile("template/_template/" + rel)
		if err != nil { t.Fatalf("read embedded %s: %v", rel, err) }
		if !bytes.Equal(got, want) { t.Errorf("%s 内容与内嵌模板不一致", rel) }
	}
	if len(paths) != 3 { t.Errorf("paths = %v, want 3 项", paths) }
	if !filepath.IsAbs(paths[0]) { t.Errorf("paths[0] = %q, want 绝对路径", paths[0]) }

	plugins := Discover(root, DefaultGlobalConfig())
	if p := findPlugin(t, plugins, "word-count"); p.Invalid != "" {
		t.Errorf("Invalid = %q, want 空", p.Invalid)
	}
	assertNoTempDirs(t, root)
}

func TestCreatePlugin_ExistingTarget(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "word-count"), nil, 0o644); err != nil { t.Fatal(err) } // 普通文件占名：Discover 忽略，Validate 报「已存在」
	if _, err := CreatePlugin(root, "word-count"); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("err = %v, want 已存在", err)
	}
	assertNoTempDirs(t, root)
}
```

`assertNoTempDirs` 遍历 `root`，发现以 `.` 开头的条目即 `t.Fatalf`。

- [ ] **Step 3: 运行测试确认红灯**

Run: `go test ./internal/plugin/ -run TestCreatePlugin -v`
Expected: FAIL，`undefined: CreatePlugin`（模板测试同时会因内容不一致失败）。

- [ ] **Step 4: 实现 `CreatePlugin`**

1. 调用 `ValidateNewPluginName(pluginsDir, name)`，失败直接返回。
2. `os.MkdirTemp(pluginsDir, "."+name+".tmp-")`，失败返回 `创建临时目录失败: %w`；成功后 `defer os.RemoveAll(tmp)`，并 `os.Chmod(tmp, 0o755)`。
3. 对 `[]string{"app/__init__.py", "app/main.py", "requirements.txt"}` 依次：`assets.ReadFile("template/_template/" + rel)`（失败 `读取嵌入模板 %s 失败: %w`）→ `os.MkdirAll(filepath.Dir(dst), 0o755)` → `os.WriteFile(dst, data, 0o644)`（失败 `写入 %s 失败: %w`）。
4. `os.Rename(tmp, filepath.Join(pluginsDir, name))`；失败时若目标已存在返回 `插件目录 %s 已存在`，否则 `创建插件目录 %s 失败: %w`。
5. 返回三个文件的绝对路径。

- [ ] **Step 5: 运行测试确认绿灯**

Run: `go test ./internal/plugin/ -v`
Expected: 全部 PASS（含既有 Discover 测试）。

- [ ] **Step 6: 快照**

message 为 `snapshot: task 2 create plugin skeleton`，SHA 写入进度账本。

---

### Task 3: `create` 子命令

**Files:**
- Create: `internal/cmd/plugins_create.go`
- Test: `internal/cmd/plugins_create_test.go`

**Interfaces:**
- Consumes: `plugin.PluginsDir(homeDir string) string`、`plugin.CreatePlugin`、`plugin.Discover`、`plugin.InterpreterPath(pluginsDir string) string`、`plugin.DefaultGlobalConfig()`。
- Produces:
  - `type PluginsCreateFlags struct { Name string }`
  - `func ParsePluginsCreateFlags(args []string) (*PluginsCreateFlags, error)`
  - `type PluginsCreateOptions struct { In io.Reader; Out io.Writer }`
  - `func RunPluginsCreate(homeDir string, flags *PluginsCreateFlags, opts PluginsCreateOptions) error`
  - `func PrintPluginsCreateHelp()`

- [ ] **Step 1: 写失败测试**

`internal/cmd/plugins_create_test.go`（`package cmd`）：

```go
func TestRunPluginsCreate_InteractiveReprompts(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(plugin.PluginsDir(home), 0o755); err != nil { t.Fatal(err) }
	var out bytes.Buffer
	err := RunPluginsCreate(home, &PluginsCreateFlags{}, PluginsCreateOptions{
		In: strings.NewReader("BadName\nword-count\n"), Out: &out,
	})
	if err != nil { t.Fatalf("unexpected error: %v", err) }
	if !strings.Contains(out.String(), "插件名无效") { t.Errorf("输出缺少重新提示: %s", out.String()) }
	if _, err := os.Stat(filepath.Join(plugin.PluginsDir(home), "word-count", "app", "main.py")); err != nil {
		t.Errorf("插件骨架未创建: %v", err)
	}
	if !strings.Contains(out.String(), "共享虚拟环境 .venv 缺失") { t.Errorf("缺少 .venv 提示: %s", out.String()) }
}

func TestRunPluginsCreate_CancelsOnEmptyInput(t *testing.T) // In: "\n"，无错误，输出含 已取消，plugins 下无新目录
func TestRunPluginsCreate_CancelsOnEOF(t *testing.T)        // In: ""
func TestRunPluginsCreate_ArgsModeSkipsPrompt(t *testing.T) // Name: "word-count"，In 用一读即报错的 reader；无错误，输出不含 "插件名: "
func TestRunPluginsCreate_InvalidArgReturnsError(t *testing.T) // Name: "BadName"；err 含 不符合命名规则
func TestRunPluginsCreate_MissingPluginsDir(t *testing.T)      // home 为空目录；err 含 "groot plugins init"，plugins 目录不存在
func TestRunPluginsCreate_VenvPresentNoWarning(t *testing.T)   // 先创建 plugin.InterpreterPath(plugin.PluginsDir(home)) 文件；输出不含 "共享虚拟环境 .venv 缺失"
```

参数模式测试用下面的 reader，确保没有读标准输入：

```go
type failOnRead struct{ t *testing.T }
func (r failOnRead) Read([]byte) (int, error) {
	r.t.Fatal("参数模式不应读取输入")
	return 0, io.EOF
}
```

- [ ] **Step 2: 运行测试确认红灯**

Run: `go test ./internal/cmd/ -run TestRunPluginsCreate -v`
Expected: FAIL，`undefined: RunPluginsCreate`。

- [ ] **Step 3: 实现参数解析与帮助**

- 参考 `ParsePluginsInitFlags`：`-h`/`--help` 调用 `PrintPluginsCreateHelp()` 后 `os.Exit(0)`；一个非 flag 位置参数写入 `Name`；未知 flag 或多余参数返回错误。
- 帮助文本按设计文档 §1.3.1 输出（用法、行为、命名规则、两个示例）。

- [ ] **Step 4: 实现 `RunPluginsCreate`**

1. 默认 `In = os.Stdin`、`Out = os.Stdout`。
2. `pluginsDir := plugin.PluginsDir(homeDir)`；`os.Stat(pluginsDir)`：
   - 不存在 → `插件环境未初始化: %s 不存在（请先运行 groot plugins init）`；
   - 存在但不是目录 → `插件目录 %s 不是目录（请检查配置，或运行 groot plugins init）`；
   - 其它错误原样包装。
3. 交互模式（`flags.Name == ""`）：用同一个 `bufio.Scanner` 循环，单行最长 64K 足够；提示写入 Out 的 `插件名: `；`strings.TrimSpace`：
   - 空 → 打印 `已取消`，返回 nil；
   - `ValidateNewPluginName` 失败 → `插件名无效: %v`，继续提示；
   - 通过 → 跳出循环。
   参数模式：`name := flags.Name`，校验失败直接返回错误。
4. `paths, err := plugin.CreatePlugin(pluginsDir, name)`；失败返回 err。逐条打印 `创建 %s`，路径为相对 `plugins/`、正斜杠形式（`filepath.Rel` + `filepath.ToSlash`）。
5. 复核：`plugin.Discover(pluginsDir, plugin.DefaultGlobalConfig())` 按名字查找；未找到或 `Invalid != ""` 时 `os.RemoveAll(filepath.Join(pluginsDir, name))` 并返回 `插件 %s 创建后复核未通过（%s），已删除新建目录`（删除失败改为 `...，删除新建目录失败，请手动删除: %s`）。
6. 打印 `插件 %s 创建成功`。
7. `os.Stat(plugin.InterpreterPath(pluginsDir))` 失败 → 打印 `共享虚拟环境 .venv 缺失，运行 groot plugins init 后插件才能启动`。
8. 打印后续步骤（三行）：

   ```text
   后续步骤:
     1. 安装业务依赖: groot plugins 进入插件环境后执行 cd <name> && pip install -r requirements.txt
     2. 重启 Groot 使插件生效（可在 /web/health 的 checks.plugins 查看状态）
     3. 调用地址: /plugins/<name>
   ```

- [ ] **Step 5: 运行测试确认绿灯**

Run: `go test ./internal/cmd/ -run TestRunPluginsCreate -v`
Expected: PASS。

- [ ] **Step 6: 快照**

message 为 `snapshot: task 3 plugins create command`，SHA 写入进度账本。

---

### Task 4: 命令分发与帮助入口

**Files:**
- Modify: `cmd/groot/main.go`（`handlePluginsCommand`，约 `175-210`；主帮助约 `493-539`）
- Modify: `internal/cmd/plugins.go`（`PrintPluginsHelp`，约 `50-66`）

**Interfaces:**
- Consumes: `cmd.ParsePluginsCreateFlags`、`cmd.RunPluginsCreate`、`cmd.PluginsCreateOptions`（Task 3）。
- Produces: `groot plugins create` 可执行入口；两处帮助列出 `create`。

- [ ] **Step 1: 增加分发**

在 `handlePluginsCommand` 的 switch 中增加：

```go
case "create":
	flags, err := cmd.ParsePluginsCreateFlags(args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %s\n", err)
		os.Exit(1)
	}
	if err := cmd.RunPluginsCreate(cmd.GetDefaultHome(), flags, cmd.PluginsCreateOptions{In: os.Stdin, Out: os.Stdout}); err != nil {
		fmt.Fprintf(os.Stderr, "错误: %s\n", err)
		os.Exit(1)
	}
```

- [ ] **Step 2: 更新帮助**

- `PrintPluginsHelp` 子命令列表增加 `create  在 {GROOT_HOME}/plugins 下创建插件骨架`，示例增加 `groot plugins create word-count`。
- `main.go` 主帮助的 `plugins 子命令:` 段增加 `create` 一行与示例 `groot plugins create word-count  # 创建插件骨架`。

- [ ] **Step 3: 编译验证**

Run: `gofmt -w cmd/groot/main.go internal/cmd/plugins.go && go build -o dist/groot ./cmd/groot`
Expected: 退出码 0。

- [ ] **Step 4: 帮助输出验证**

Run: `dist/groot plugins -h && dist/groot -h`
Expected: 两处输出都包含 `create` 与 `groot plugins create word-count` 示例。

- [ ] **Step 5: 快照**

message 为 `snapshot: task 4 create command wiring`，SHA 写入进度账本。

---

### Task 5: 文档

**Files:**
- Modify: `README.md`（§6.1 命令总览约 `1315-1324`；§6.4 约 `1381-1408`；§7.8 约 `2364-2390`）
- Modify: `docs/plugin-development.md`（§2.2 约 `88-135`；§三 与后续示例中的 4 处 `cp -R .../_template ...`，约 `137`、`300`、`479`、`673`）

**Interfaces:**
- Consumes: 已实现的命令行为与输出（Task 1-4）。
- Produces: 文档与命令行为一致；不改代码。

- [ ] **Step 1: README 命令总览**

在 §6.1 表格 `groot plugins init` 行后增加：

```
| `groot plugins create [插件名]` | 创建插件骨架（交互提示或直接指定插件名） |
```

- [ ] **Step 2: README §6.4 与 §7.8**

- §6.4 末尾补一段：`groot plugins create <插件名>` 校验名称后从内嵌模板生成 `app/__init__.py`、`app/main.py`、`requirements.txt`；模板内容不受磁盘 `_template/` 改动影响；不安装依赖、不改 `plugin.yaml`、不重启服务。
- §7.8「自定义插件同样放进 …」改为先执行 `groot plugins create <插件名>`，并说明目录结构与 `_template/` 一致，手工复制仍可用。

- [ ] **Step 3: 插件开发手册**

- §2.2 目录树中 `_template/` 行注明「手工复制的模板副本；`groot plugins create` 使用二进制内嵌模板」。
- §三 的创建步骤改为：

  ```bash
  groot plugins create word-count
  find "$PLUGINS_DIR/word-count" -maxdepth 3 -type f -print
  ```

  保留「手工复制」作为备选说明。其余 3 处 `cp -R "$PLUGINS_DIR/_template" ...` 改为对应的 `groot plugins create <名字>`。

- [ ] **Step 4: 文档检查**

Run: `grep -rn "plugins create" README.md docs/plugin-development.md`
Expected: 命令总览、§6.4、§7.8、手册 §三与 3 个示例处均有命中；`grep -c 'cp -R "$PLUGINS_DIR/_template"' docs/plugin-development.md` 只保留备选说明中的 0-1 处。

- [ ] **Step 5: 快照**

message 为 `snapshot: task 5 create command docs`，SHA 写入进度账本。

---

### Task 6: 全量验证

**Files:** 无新增修改；只验证。

**Interfaces:**
- Consumes: Task 1-5 的全部产出。

- [ ] **Step 1: 全量单元测试**

Run: `go test ./internal/... -v 2>&1 | tail -40`
Expected: 无 FAIL；重点确认 `internal/plugin` 与 `internal/cmd` 全部 PASS。

- [ ] **Step 2: 编译**

Run: `go build -o dist/groot ./cmd/groot && gofmt -l internal/plugin internal/cmd cmd/groot`
Expected: 构建成功；`gofmt -l` 无输出。

- [ ] **Step 3: 端到端冒烟**

Run:

```bash
tmp=$(mktemp -d)
mkdir -p "$tmp/plugins"
printf 'word-count\n' | GROOT_HOME="$tmp" dist/groot plugins create
find "$tmp/plugins/word-count" -type f | sort
GROOT_HOME="$tmp" dist/groot plugins create Bad_Name; echo "exit=$?"
GROOT_HOME="$tmp" dist/groot plugins create word-count; echo "exit=$?"
rm -rf "$tmp"
```

Expected：交互创建成功并输出 .venv 缺失提示与后续步骤；`Bad_Name` 参数模式非 0 退出并提示命名规则；重复创建 `word-count` 非 0 退出并提示重名（插件目录已存在，按精确重名报告）。

- [ ] **Step 4: 收尾**

删除 `.superpowers/sdd/plugins-create/`；向用户报告验证输出与未提交的工作区改动。不执行 `git commit`。
