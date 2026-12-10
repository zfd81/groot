# Agent 卡片模型展示实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在设置中的 Agent 卡片上显示配置模型或默认对话模型，并消除重复 Agent 名称。

**Architecture:** `GET /web/agents` 从已加载的 Agent 定义中返回模型配置名称；前端卡片用元数据仓库中的默认对话模型补充未配置项。展示只涉及已有数据链路，不引入新的服务依赖或测试工具。

**Tech Stack:** Go、Hertz、Vue 3、TypeScript、Pinia、vue-i18n。

**Spec:** `docs/superpowers/specs/2026-12-10-agent-card-model-display-design.md`

## Global Constraints

- 直接在 `master` 工作区开发，不创建分支或 worktree。
- 所有工作区改动不自动提交；计划中的快照步骤用 `git write-tree` + `git commit-tree` 记录，不触碰 HEAD、索引与分支。
- Go 单元测试与源码同目录；前端沿用项目现有 Vite/Vue 工具，不引入新测试模式。
- 接口中的模型配置名称统一使用 `model`，前端对应字段为 `model: string`。
- 未配置 Agent 模型且无默认对话模型时，中文显示“未配置”，英文显示“Not configured”。
- 模型名称替代原重复的 Agent 名称，不增加额外卡片行；仅使用系统默认对话模型时附灰色“默认”标签。

## Review Focus

- Agent 未写 `model` 时，接口必须返回空字符串，前端必须回落到默认对话模型（Task 1、Task 2 的测试/构建步骤）。
- Agent 明确配置模型时，不得被默认对话模型覆盖（Task 1、Task 2）。
- 默认模型缺失时使用本地化“未配置”，不能留下空行（Task 2）。
- 长模型名必须截断并提供完整 `title`，不能撑宽卡片或挤掉“默认”标签（Task 2）。
- Agent 列表加载失败时不能阻断设置页其它数据，模型接口失败不能导致错误模型名覆盖“未配置”（Task 2，沿用现有降级逻辑）。

---

### Task 3: 默认模型来源标签

**Files:**
- Modify: `web/src/components/settings/SettingsModal.vue`
- Modify: `web/src/components/settings/agentModel.test.ts`
- Modify: `web/src/i18n/messages/zh-cn.ts`
- Modify: `web/src/i18n/messages/en.ts`
- Modify: `README.md`、`tests/TEST_CASES.md`
- Modify: `docs/superpowers/specs/2026-12-10-agent-card-model-display-design.md`

**Interfaces:**
- Consumes: 已有 `agentModelText(a, defaultModel, notConfigured)` 与 `AgentInfo.model`。
- Produces: `agentUsesDefaultModel(a: Pick<AgentInfo, 'model'>, defaultModel: string): boolean`；仅当 `a.model` 为空且 `defaultModel` 非空时为 `true`。

- [ ] **Step 1: 先扩展失败测试**

在 `agentModel.test.ts` 测试 `agentUsesDefaultModel`：显式模型为 `false`，空模型且有默认值为 `true`，两者均为空为 `false`。更新模板断言，要求同一行有模型文本与条件渲染的 `.agent-card-model-default` 标签，标签使用 `settings.default`，模型文本容器 `min-width: 0` 且标签 `flex-shrink: 0`。

- [ ] **Step 2: 运行测试确认失败**

运行：`web/node_modules/.bin/esbuild web/src/components/settings/agentModel.test.ts --bundle --platform=node --format=esm --loader:.vue=text --outfile=tests/temp/agent-model.test.mjs && node tests/temp/agent-model.test.mjs`

预期：因缺少来源判断或标签模板而 FAIL。

- [ ] **Step 3: 实现标签与长名称布局**

在 `agentModel.ts` 增加来源判断函数；模板以 flex 行包含模型文本及 `v-if` 的 `el-tag`（`size="small" effect="plain" round`）。复用 `settings.default`，不增加重复翻译。调整样式使模型文本优先截断、标签不收缩。

- [ ] **Step 4: 更新文档并验证**

README 的模型展示说明补充“默认”标签，测试汇总同步来源标签用例。运行上述前端测试、`npm --prefix web run build`、`go test ./internal/api/handler/...` 与 `git diff --check`，全部通过后删除临时 bundle。

- [ ] **Step 5: 记录完整工作区快照**

暂存完整功能文件后执行 `tree=$(git write-tree); git commit-tree "$tree" -p HEAD -m 'snapshot: Agent default model source tag'`，记录 SHA 并 `git reset`。不创建普通提交、不移动 HEAD。

### Task 1: Agent 列表返回模型配置

**Files:**
- Modify: `internal/api/types/types.go` 中 `AgentInfo`
- Modify: `internal/api/handler/agents.go` 中 `Serve` 与响应注释
- Modify: `internal/api/handler/agents_test.go`

**Interfaces:**
- Consumes: 注册表 `Get` 返回的 `agent.AgentDefinition.Model`。
- Produces: `types.AgentInfo.Model string`，JSON 字段为 `model`；未配置时为 `""`。

- [ ] **Step 1: 写失败单元测试**

在 `agents_test.go` 新增 `TestAgents_ReturnsConfiguredModel`：使用 `newTestRegistryFromFiles` 创建未写 `model` 的 groot 和 `model: translator-model` 的 `interpreter`，调用 `serveAgentsList`；为原始响应结构增加 `Model string \`json:"model"\``，断言 groot 的模型为 `""`、`interpreter` 为 `"translator-model"`。

- [ ] **Step 2: 确认测试因缺少字段而失败**

运行：`go test ./internal/api/handler -run '^TestAgents_ReturnsConfiguredModel$' -v`

预期：编译失败，提示响应结构没有 `Model` 字段。

- [ ] **Step 3: 实现模型字段与映射**

在 `types.AgentInfo` 中增加 `Model string \`json:"model"\``；`AgentsHandler.Serve` 创建响应项时设置 `Model: def.Model`。保留字段零值与 `model` 键的始终输出，更新附近接口说明。

- [ ] **Step 4: 运行相关单元测试**

运行：`go test ./internal/api/handler -run '^(TestAgents|TestAgentsHandler|TestAgentsDefinition)' -v`

预期：相关 Agent 接口测试全部 PASS。

- [ ] **Step 5: 格式化并记录工作区快照**

运行：`gofmt -w internal/api/types/types.go internal/api/handler/agents.go internal/api/handler/agents_test.go`

使用 `git add -A` 暂存本任务涉及文件、`git write-tree` 与 `git commit-tree` 创建悬空快照；随后 `git reset` 恢复索引，不创建普通提交、不移动 HEAD。

### Task 2: Agent 卡片显示模型并移除重复名称

**Files:**
- Modify: `web/src/api/types.ts` 中 `AgentInfo`
- Modify: `web/src/components/settings/SettingsModal.vue`
- Modify: `web/src/i18n/messages/zh-cn.ts`
- Modify: `web/src/i18n/messages/en.ts`

**Interfaces:**
- Consumes: Task 1 的 `AgentInfo.model: string`；Pinia 元数据仓库的 `defaultModel`（默认对话模型名称）。
- Produces: 卡片模型展示函数与 `.agent-card-model` 样式，不改变其它组件接口。

- [ ] **Step 1: 增加前端接口类型与展示规则**

在 `AgentInfo` 中增加 `model: string`。在 `SettingsModal.vue` 从 `storeToRefs(meta)` 解构 `defaultModel`，新增 `agentModelText(a: AgentInfo): string`，返回顺序固定为 `a.model || defaultModel.value || t('settings.modelNotConfigured')`。

- [ ] **Step 2: 替换卡片中的重复 Agent 名称**

将原 `.agent-card-id` 元素改为 `.agent-card-model mono`，内容与 `title` 都使用 `agentModelText(a)`；保留原行位置，不改描述和可委派名单。样式类改为 `.agent-card-model`，使用 `overflow: hidden; text-overflow: ellipsis; white-space: nowrap`，保留原上边距与透明度。

- [ ] **Step 3: 增加中英文无模型文案**

在两种语言的 `settings` 中增加 `modelNotConfigured`：中文“未配置”，英文“Not configured”。不加模型前缀或默认标签。

- [ ] **Step 4: 构建与类型检查**

运行：`cd web && npm run build`

预期：Vite 构建成功，`vue-tsc -b` 无错误，产物写入 `web/dist`。

- [ ] **Step 5: 检查展示逻辑与工作区差异**

检查：显式模型优先于默认模型；未配置模型回落默认模型；两者都为空时显示本地化文案；模板不再包含描述下方的第二个 `a.name`。运行 `git diff --check` 与 `git status --short`，确认无空白错误且改动范围符合设计。

- [ ] **Step 6: 记录工作区快照**

使用 `git add -A` 暂存本任务及设计文档、`git write-tree` 与 `git commit-tree` 创建悬空快照；随后 `git reset` 恢复索引，不创建普通提交、不移动 HEAD。
