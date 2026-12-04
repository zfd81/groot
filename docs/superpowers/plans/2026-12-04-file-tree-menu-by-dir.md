# 文件树行菜单按目录用途显示 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 工作空间文件树的行菜单只列出对该条目可用的操作：Agent 目录布局中的固定目录只提供匹配的上传项，不可用的「重命名」「删除」不再置灰显示。

**Architecture:** 纯前端改动。`agentPath.ts` 增加两个纯函数判定某目录的行菜单是否提供「上传文件」/「上传目录」；`FileTree.vue` 把每个菜单项的显示条件收敛为一组判定函数，菜单项统一用 `v-if`，没有任何可用项的行不渲染「⋯」按钮。后端、上传接口、i18n 文案都不改。

**Tech Stack:** Vue 3 `<script setup>` + TypeScript、Element Plus `el-dropdown`、Node 24（可直接加载 `.ts` 做一次性断言）、`vue-tsc`。

**Spec:** `docs/superpowers/specs/2026-09-13-file-panel-design.md`（1.3.3 文件树、2.4 本次迭代）

## Global Constraints

- 只改 `web/src/components/files/agentPath.ts` 与 `web/src/components/files/FileTree.vue`。不改 `internal/`、`web/src/api/`、`web/src/i18n/`。
- 路径各段比较不区分大小写，用 `agentPath.ts` 已有的 `lowerSegs`。
- 规则只作用于表中目录本身，其子目录不受影响。
- 不引入任何测试框架或新依赖，不新增测试文件。路径函数用一次性 `node -e` 断言验证，组件用 `vue-tsc` 与前端构建验证。
- 直接在 `master` 工作区开发，不建分支或 worktree，不执行 `git commit`、`git add`（改动 HEAD 或真实索引的操作一律禁止）。
- 工作区里有与本任务无关的未提交改动（`internal/db/`、`README.md`、其他 spec），不要动它们。

各层目录的目标菜单（spec 1.3.3，同步功能未启用时不含「同步此项」）：

| 目录 | 行菜单 |
|---|---|
| `agents` | 上传目录 / 同步此项 |
| `agents/<name>`（非默认 Agent） | 重命名 / 上传文件 / 同步此项 / 删除 |
| `agents/groot`（默认 Agent） | 上传文件 / 同步此项 |
| `agents/<name>/mcp` | 上传文件 / 同步此项 |
| `agents/<name>/skills` | 上传目录 / 同步此项 |
| 其他目录 | 与现在相同，只是不可用的重命名、删除不再显示 |

## Review Focus

- 路径大小写混写（`Agents/Groot/MCP`）：与小写路径得到相同菜单。Step 1 的断言覆盖。
- 同名但不在 Agent 布局内的目录（`plugins/agents`、`agents/x/skills/foo/mcp`）：两个上传项都提供。Step 1 的断言覆盖。
- 不支持目录选择的浏览器 + 同步未启用时的 `agents`、`agents/<name>/skills`：没有任何可用项，行上不出现「⋯」按钮，不能弹出空菜单。Step 4 的 `hasMenu` 负责，且必须把 `dirUploadSupported` 算进去。
- 只读文件（`bootstrap.yaml`）：菜单只剩「下载」，「删除」的分隔线不能悬在菜单顶部。删除项出现时前面一定有别的项（文件有下载，目录能删就能改名），所以 `divided` 保持不变即可，实现者核对这一点。

---

### Task 1: 行菜单按条目可用操作显示

**Files:**
- Modify: `web/src/components/files/agentPath.ts`（文件末尾追加两个导出函数）
- Modify: `web/src/components/files/FileTree.vue`（第 1 行注释、第 9 行 import、`isDeletableAgentDir` 之后新增判定函数、模板第 346–377 行的 `el-dropdown`）

**Interfaces:**
- Produces（`agentPath.ts`）:
  - `export function offersFileUpload(path: string): boolean`
  - `export function offersDirUpload(path: string): boolean`
- Produces（`FileTree.vue` 内部，供模板使用）:
  - `canRename(data: TreeItem): boolean`
  - `canDelete(data: TreeItem): boolean`
  - `showUploadFile(data: TreeItem): boolean`
  - `showUploadDir(data: TreeItem): boolean`
  - `showSync(data: TreeItem): boolean`
  - `hasMenu(data: TreeItem): boolean`

- [ ] **Step 0: 记录基线快照**

工作区有无关改动，评审者需要精确 diff。用临时索引生成悬空快照，不触碰 HEAD 与真实索引：

```bash
cd /Users/zhangfengda/workspace/groot
snap() { local idx; idx=$(mktemp -u); GIT_INDEX_FILE=$idx git read-tree HEAD && GIT_INDEX_FILE=$idx git add -A && GIT_INDEX_FILE=$idx git write-tree | xargs -I{} git commit-tree {} -p HEAD -m "$1"; rm -f "$idx"; }
snap "base: file-tree-menu-by-dir"
```

把输出的提交哈希记为 `BASE`，写进任务报告。

- [ ] **Step 1: 写路径函数的断言脚本并确认它失败**

Run（在仓库根目录）:

```bash
node --input-type=module -e "
import assert from 'node:assert/strict'
const m = await import('./web/src/components/files/agentPath.ts')
const cases = [
  // path,                          file,  dir
  ['agents',                        false, true ],
  ['agents/groot',                  true,  false],
  ['agents/weather',                true,  false],
  ['Agents/Weather',                true,  false],
  ['agents/weather/mcp',            true,  false],
  ['agents/weather/skills',         false, true ],
  ['Agents/Groot/MCP',              true,  false],
  ['AGENTS/x/Skills',               false, true ],
  ['AGENTS',                        false, true ],
  ['agents/weather/skills/get',     true,  true ],
  ['agents/weather/mcp/sub',        true,  true ],
  ['agents/weather/other',          true,  true ],
  ['agents/x/skills/foo/mcp',       true,  true ],
  ['plugins',                       true,  true ],
  ['plugins/agents',                true,  true ],
  ['api',                           true,  true ],
]
for (const [p, f, d] of cases) {
  assert.equal(m.offersFileUpload(p), f, 'offersFileUpload ' + p)
  assert.equal(m.offersDirUpload(p), d, 'offersDirUpload ' + p)
}
console.log('OK', cases.length)
"
```

Expected: 失败，`TypeError: m.offersFileUpload is not a function`。

- [ ] **Step 2: 在 `agentPath.ts` 末尾实现两个函数**

签名见 Interfaces。两者都基于 `lowerSegs(path)`，规则：

- `offersFileUpload` 仅在以下两种路径返回 `false`：`['agents']`、`['agents', *, 'skills']`。`['agents', *]` 返回 `true`：`agent.md` 被删除后，除配置同步外，界面上只能靠在该目录上传文件补回。
- `offersDirUpload` 仅在以下两种路径返回 `false`：`['agents', *]`、`['agents', *, 'mcp']`。

每个函数上方写一行中文注释说明它决定的是行菜单入口，不是服务端的上传许可，并指向 spec 1.3.3。

- [ ] **Step 3: 重跑 Step 1 的脚本**

Expected: 输出 `OK 16`，退出码 0。

- [ ] **Step 4: 在 `FileTree.vue` 的 `<script setup>` 中加入判定函数**

第 9 行 import 增加 `offersFileUpload, offersDirUpload`。在 `isDeletableAgentDir` 之后新增（`isSyncable`、`dirUploadSupported` 是后文的函数声明与 `const`，这些函数只在模板渲染时调用，引用顺序没有问题）：

```ts
// —— 行菜单：只列出对该条目可用的操作（设计文档 §1.3.3）——

function canRename(data: TreeItem): boolean {
  return !data.readonly && !isProtected(data) && !isAgentDefinitionFile(data)
}
function canDelete(data: TreeItem): boolean {
  return !data.readonly && !isProtected(data)
}
function showUploadFile(data: TreeItem): boolean {
  return !data.leaf && offersFileUpload(data.path)
}
function showUploadDir(data: TreeItem): boolean {
  return !data.leaf && dirUploadSupported && offersDirUpload(data.path)
}
function showSync(data: TreeItem): boolean {
  return !props.syncDisabled && isSyncable(data.path)
}
// 没有任何可用操作的行不显示「⋯」按钮（文件总有「下载」）
function hasMenu(data: TreeItem): boolean {
  return (
    data.leaf ||
    canRename(data) ||
    canDelete(data) ||
    showUploadFile(data) ||
    showUploadDir(data) ||
    showSync(data)
  )
}
```

同时把第 1 行的文件头注释改为：`<!-- 懒加载文件树：el-tree lazy 模式，行悬停「⋯」菜单只列出对该条目可用的操作。 -->`

- [ ] **Step 5: 改模板中的 `el-dropdown`**

- `<el-dropdown ...>` 加 `v-if="hasMenu(data)"`。
- 「重命名」项：去掉 `:disabled`，改为 `v-if="canRename(data)"`。
- 「下载」项不变（`v-if="data.leaf"`）。
- 「上传文件」项：`v-if="showUploadFile(data)"`。
- 「上传目录」项：`v-if="showUploadDir(data)"`。
- 「同步此项」项：`v-if="showSync(data)"`。
- 「删除」项：去掉 `:disabled`，改为 `v-if="canDelete(data)"`，保留 `divided`。

菜单项顺序、`command` 值、文案 key 都不变；`onCommand` 不改。

- [ ] **Step 6: 类型检查与前端构建**

Run:

```bash
cd /Users/zhangfengda/workspace/groot/web && npm run build
```

Expected: `vite build` 输出 `✓ built in ...`，随后 `vue-tsc -b` 无任何报错，退出码 0。（产物在 `web/dist/`，已被 gitignore。）

再确认模板里不再有置灰写法：

```bash
grep -n ":disabled" /Users/zhangfengda/workspace/groot/web/src/components/files/FileTree.vue
```

Expected: 无输出。

- [ ] **Step 7: 编译后端供页面核对**

Run:

```bash
cd /Users/zhangfengda/workspace/groot && go build -o dist/groot ./cmd/groot
```

Expected: 退出码 0，无输出。菜单的实际显示由用户在页面上按 Global Constraints 的表格核对。

- [ ] **Step 8: 记录完成快照**

```bash
cd /Users/zhangfengda/workspace/groot
snap() { local idx; idx=$(mktemp -u); GIT_INDEX_FILE=$idx git read-tree HEAD && GIT_INDEX_FILE=$idx git add -A && GIT_INDEX_FILE=$idx git write-tree | xargs -I{} git commit-tree {} -p HEAD -m "$1"; rm -f "$idx"; }
snap "task1: file-tree-menu-by-dir"
```

把哈希记为 `TASK1`。报告中给出 `git diff BASE TASK1 --stat`，应只包含 `web/src/components/files/agentPath.ts` 与 `web/src/components/files/FileTree.vue` 两个文件。不执行 `git commit`。
