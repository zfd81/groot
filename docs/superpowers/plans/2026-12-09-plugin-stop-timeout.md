# Python 插件停止超时可配置 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 Python 插件托管系统添加可配置的全局停止超时（`stop_timeout`），默认 30 秒，解决插件关闭超时被强制杀死触发 macOS 崩溃报告的问题。

**Architecture:** 在 `GlobalConfig` 结构体中新增 `StopTimeout` 字段，通过 YAML 配置读取，在 `Manager.Start()` 中传递给 `supervisorConfig.StopTimeout`，最终由 supervisor 的 shutdown 流程使用。配置为全局生效，无插件时不影响系统行为。

**Tech Stack:** Go 1.x, YAML (gopkg.in/yaml.v3), Go testing

**Spec:** `docs/superpowers/specs/2026-12-08-plugin-stop-timeout-design.md`

## Global Constraints

- 默认值：`stop_timeout: 30s`
- 配置值必须大于 0，否则返回错误并使用默认配置
- 开发阶段，不考虑向后兼容
- 所有改动遵循项目目录结构规范
- 单元测试必须覆盖正常流程、边界条件、错误处理
- 所有 commit 需用户明确请求，不自动提交

## Review Focus

1. **配置值为 0 或负数** - 应返回错误并使用默认配置（30s）
2. **配置文件缺失 `stop_timeout` 字段** - 应使用默认值 30s（向后兼容）
3. **配置值未传递导致 supervisor 使用硬编码 10s** - 必须在 Manager.Start 中显式传递
4. **无插件时配置读取** - 不应影响系统行为（m.sup == nil 时直接返回）
5. **模板文件与文档同步** - `template/plugin.yaml` 和 `README.md` 必须包含新配置项

---

### Task 1: 在 GlobalConfig 中添加 StopTimeout 字段

**Files:**
- Modify: `internal/plugin/config.go:21-25` (GlobalConfig struct)
- Modify: `internal/plugin/config.go:36-42` (DefaultGlobalConfig)
- Modify: `internal/plugin/config.go:75-81` (LoadGlobalConfig validation)
- Test: `internal/plugin/config_test.go`

**Interfaces:**
- Consumes: 无
- Produces: `GlobalConfig.StopTimeout time.Duration` 字段，默认 30s

- [ ] **Step 1: Write the failing test**

在 `internal/plugin/config_test.go` 中添加测试用例：

```go
func TestLoadGlobalConfig_StopTimeout(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		want     time.Duration
		wantErr  bool
	}{
		{name: "默认值", content: "", want: 30 * time.Second, wantErr: false},
		{name: "显式设置", content: "stop_timeout: 60s\n", want: 60 * time.Second, wantErr: false},
		{name: "零值", content: "stop_timeout: 0s\n", want: 30 * time.Second, wantErr: true},
		{name: "负数", content: "stop_timeout: -10s\n", want: 30 * time.Second, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.content)
			cfg, err := LoadGlobalConfig(path)
			if tt.wantErr && err == nil {
				t.Fatal("应返回错误")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("不应返回错误: %v", err)
			}
			if cfg.StopTimeout != tt.want {
				t.Errorf("StopTimeout = %v, want %v", cfg.StopTimeout, tt.want)
			}
		})
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/plugin/... -v -run TestLoadGlobalConfig_StopTimeout`
Expected: FAIL with "StopTimeout undefined"

- [ ] **Step 3: Implement StopTimeout field in GlobalConfig**

在 `internal/plugin/config.go` 中：

1. 在 `GlobalConfig` 结构体中添加字段：
   ```go
   StopTimeout time.Duration `yaml:"stop_timeout"`
   ```

2. 在 `DefaultGlobalConfig()` 中设置默认值：
   ```go
   StopTimeout: 30 * time.Second,
   ```

3. 在 `LoadGlobalConfig()` 中添加校验（在 RequestTimeout 校验之后）：
   ```go
   if cfg.StopTimeout <= 0 {
       return DefaultGlobalConfig(), fmt.Errorf("全局配置 %s 无效: stop_timeout 必须大于 0, got %v", path, cfg.StopTimeout)
   }
   ```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/plugin/... -v -run TestLoadGlobalConfig_StopTimeout`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/plugin/config.go internal/plugin/config_test.go
git commit -m "feat: add stop_timeout field to GlobalConfig"
```

---

### Task 2: 在 Manager.Start 中传递 StopTimeout 到 supervisor

**Files:**
- Modify: `internal/plugin/manager.go:184-193` (newSupervisor call)
- Test: `internal/plugin/manager_test.go`

**Interfaces:**
- Consumes: `GlobalConfig.StopTimeout` (Task 1)
- Produces: supervisor 使用配置的 StopTimeout 而非硬编码默认值

- [ ] **Step 1: Write the failing test**

在 `internal/plugin/manager_test.go` 中添加测试，验证配置的超时被正确传递：

```go
func TestManager_StopTimeoutPropagation(t *testing.T) {
	home, pluginsDir := newTestHome(t, map[string][]string{"asr-router": validPluginFiles})
	writeFakeInterpreter(t, pluginsDir)
	
	// 写入自定义 stop_timeout 配置
	configPath := filepath.Join(pluginsDir, "plugin.yaml")
	customConfig := "stop_timeout: 45s\n"
	if err := os.WriteFile(configPath, []byte(customConfig), 0o644); err != nil {
		t.Fatalf("写入配置失败: %v", err)
	}
	
	proc := readyHoldingProcess(200, managerReadySingle)
	runner := &fakeRunner{spawn: func(int) (childProcess, error) { return proc, nil }}
	m := newManagerWithRunner(managerOptions(home), runner)
	
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	defer m.Stop(ctx)
	
	waitFor(t, 2*time.Second, "进程进入 running", func() bool {
		return m.Status().Process.Status == "running"
	})
	
	// 验证 supervisor 收到了正确的 StopTimeout
	if m.sup == nil {
		t.Fatal("supervisor 未创建")
	}
	if m.sup.stopTimeout != 45*time.Second {
		t.Errorf("supervisor.stopTimeout = %v, want %v", m.sup.stopTimeout, 45*time.Second)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/plugin/... -v -run TestManager_StopTimeoutPropagation`
Expected: FAIL with "stopTimeout = 10s, want 45s"

- [ ] **Step 3: Implement StopTimeout propagation in Manager.Start**

在 `internal/plugin/manager.go` 的 `newSupervisor` 调用中添加 `StopTimeout` 参数：

```go
sup := newSupervisor(supervisorConfig{
    PluginsDir:  m.pluginsDir,
    Interpreter: interpreter,
    SDKPath:     sdkPath,
    Plugins:     m.validPlugins(),
    Config:      m.cfg,
    Log:         m.log,
    LogLevel:    m.opts.LogLevel,
    Runner:      m.runner,
    StopTimeout: m.cfg.StopTimeout,  // 新增这一行
})
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/plugin/... -v -run TestManager_StopTimeoutPropagation`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/plugin/manager.go internal/plugin/manager_test.go
git commit -m "feat: pass stop_timeout from config to supervisor"
```

---

### Task 3: 更新插件配置模板和文档

**Files:**
- Modify: `internal/plugin/template/plugin.yaml`
- Modify: `internal/plugin/assets_test.go:94-100` (TestEnsureLayout_TemplateContent)
- Modify: `README.md:2440-2450` (插件配置章节)

**Interfaces:**
- Consumes: `stop_timeout` 配置项（Task 1）
- Produces: 用户可见的配置模板和文档

- [ ] **Step 1: Update plugin.yaml template**

在 `internal/plugin/template/plugin.yaml` 中添加 `stop_timeout` 注释：

```yaml
# Python 插件全局配置；取消注释即生效，缺省值如下。
# startup_timeout: 180s
# request_timeout: 120s
# stop_timeout: 30s
# permission:
#   asr-router: chat
```

- [ ] **Step 2: Update template content test**

在 `internal/plugin/assets_test.go` 的 `TestEnsureLayout_TemplateContent` 中更新期望内容：

```go
wantYAML := "# Python 插件全局配置；取消注释即生效，缺省值如下。\n" +
    "# startup_timeout: 180s\n" +
    "# request_timeout: 120s\n" +
    "# stop_timeout: 30s\n" +
    "# permission:\n" +
    "#   asr-router: chat\n"
```

- [ ] **Step 3: Run template test**

Run: `go test ./internal/plugin/... -v -run TestEnsureLayout_TemplateContent`
Expected: PASS

- [ ] **Step 4: Update README.md**

在 `README.md` 的插件配置章节（约 2440-2450 行）添加 `stop_timeout` 说明：

```yaml
# Python 插件全局配置；取消注释即生效，缺省值如下。
# startup_timeout: 180s    # 插件进程启动超时
# request_timeout: 120s    # 插件请求处理超时
# stop_timeout: 30s        # 插件进程停止超时（优雅关闭等待时间）
# permission:
#   asr-router: chat
```

并在配置说明表格或段落中添加：

```
- `stop_timeout`: 插件进程优雅停止的等待上限，默认 30 秒。超时后插件进程会被强制杀死。如果插件关闭时需要清理大量资源（如卸载大模型），可以适当增大此值。
```

- [ ] **Step 5: Commit**

```bash
git add internal/plugin/template/plugin.yaml internal/plugin/assets_test.go README.md
git commit -m "docs: add stop_timeout to plugin config template and README"
```

---

### Task 4: 运行完整测试套件验证

**Files:**
- Test: `internal/plugin/` (all tests)

**Interfaces:**
- Consumes: Tasks 1-3 的所有改动
- Produces: 全部测试通过的验证

- [ ] **Step 1: Run all plugin package tests**

Run: `go test ./internal/plugin/... -v`
Expected: All tests PASS, 0 failures

- [ ] **Step 2: Run integration test (optional but recommended)**

Run: `go build -o dist/groot ./cmd/groot && ./dist/groot plugins init`
Expected: 生成的 `~/.groot/plugins/plugin.yaml` 包含 `stop_timeout: 30s` 注释

- [ ] **Step 3: Verify no regressions**

Run: `go test ./internal/... -short`
Expected: All tests PASS, 0 failures

- [ ] **Step 4: Final commit (if needed)**

```bash
git add -A
git commit -m "test: verify stop_timeout implementation"
```

---

## Self-Review

**1. Spec coverage:**
- ✅ `GlobalConfig.StopTimeout` 字段 → Task 1
- ✅ 默认值 30 秒 → Task 1
- ✅ 配置校验（>0）→ Task 1
- ✅ Manager 传递配置到 supervisor → Task 2
- ✅ 模板和文档更新 → Task 3
- ✅ 测试覆盖 → Tasks 1, 2, 4

**2. Step scan:**
- 每个步骤都有明确的文件路径和代码签名
- 测试步骤包含具体的测试函数名和断言
- 验证步骤包含具体的命令和期望输出

**3. Type consistency:**
- `StopTimeout` 在所有任务中保持一致
- `time.Duration` 类型一致
- YAML tag `stop_timeout` 一致

**4. Review Focus:**
- ✅ 配置值为 0 或负数 → Task 1 Step 1 测试覆盖
- ✅ 配置文件缺失字段 → Task 1 Step 1 测试覆盖（"默认值"用例）
- ✅ 配置值未传递 → Task 2 Step 1 测试覆盖
- ✅ 无插件时配置读取 → 已有 `TestManager_NoPluginsDoesNotStartProcess` 覆盖
- ✅ 模板文件与文档同步 → Task 3

**5. Proportion:**
- 计划约 200 行，设计文档约 100 行
- 代码块主要用于测试用例，实现部分只给出签名和关键行
- 符合计划文档的预期比例
