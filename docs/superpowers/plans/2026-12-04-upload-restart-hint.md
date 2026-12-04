# 上传成功提示与重启提示 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 文件面板上传成功后给出成功提示；单文件上传的目标是 Agent 定义文件或 MCP 配置时、目录上传的目标在 `agents` 下且本批含这两类文件时，提示同时说明重启服务后生效。

**Architecture:** 纯前端。`agentPath.ts` 新增一个纯函数 `uploadNeedsRestart(dir, relpaths)`，判定一批上传是否包含需重启才生效的文件（只在 `dir` 位于 `agents` 下时判断）；`FileTree.vue` 的单文件上传与目录上传在成功分支用它选择提示文案；`i18n` 增加三条文案。后端与上传接口不改。

**Tech Stack:** Vue 3 `<script setup>` + TypeScript、Element Plus `ElMessage`、Node 24（一次性断言）、`vue-tsc`。

**Spec:** `docs/superpowers/specs/2026-09-13-file-panel-design.md`（1.4.4 目录上传段末、2.4 本次迭代）

## Global Constraints

- 只改这四个文件：`web/src/components/files/agentPath.ts`、`web/src/components/files/FileTree.vue`、`web/src/i18n/messages/zh-cn.ts`、`web/src/i18n/messages/en.ts`，外加 `tests/TEST_CASES.md` 的手工验证一节。
- 不改 `internal/`、上传接口、`web/src/api/`；不改设计文档（设计文档已由控制者更新完毕）。
- 「重启后生效」的路径判定复用已有的 `savedNeedsRestart`（`agents/<name>/agent.md`、`agents/<name>/mcp/<file>.json`），与编辑器保存提示的规则一致。
- 目录上传的重启判断只在目标目录位于 `agents` 下（路径首段为 `agents`，不区分大小写）时进行；其他目录一律不判断。
- 单文件上传成功提示「已上传」；目标需重启时提示「已上传，重启服务后生效」。目录上传完成提示保持「已上传 {total} 个文件」，仅当目标在 `agents` 下且本批含需重启文件时改为「已上传 {total} 个文件，重启服务后生效」。
- 路径的目录拼接：`dir` 为空时直接用 `relpath`，否则 `dir + "/" + relpath`。
- 不引入测试框架或新依赖，不新增测试文件；路径函数用一次性 `node -e` 断言验证，组件用 `npm run build` 验证。
- 直接在 `master` 工作区开发，不建分支或 worktree；不执行任何改动 git 状态的命令（`commit`/`add`/`stash`/`checkout` 等）。工作区有与本任务无关的未提交改动，不要碰。
- 代码注释用中文，与所在文件风格一致。

## Review Focus

- `dir` 为空、`dir = "agents"`、`dir = "agents/<name>"`、大小写混写（`Agents/Groot`）：判定结果符合上表；路径不在 `agents` 下（`plugins`、`api`）即使批量里有 `agent.md` 也不提示重启。Step 1 的断言覆盖。
- 中途失败的上传：循环在失败处 `return`，不显示完成提示；不要把「部分成功」误报成整批完成。实现者核对 `onDirChange` 的控制流。
- 单文件上传是唯一可向 `agents/<name>` 放 `agent.md` 的入口（菜单只提供「上传文件」），它的成功提示必须覆盖重启场景。
- 重入与持续上传：`uploadInput.value = ''` 之后连续上传同一文件仍应各提示一次；提示不能依赖 input 的残留状态。

---

### Task 1: 上传成功提示与重启提示

**Files:**
- Modify: `web/src/components/files/agentPath.ts`（文件末尾追加）
- Modify: `web/src/components/files/FileTree.vue`（import 与 `onUploadChange`、`onDirChange`）
- Modify: `web/src/i18n/messages/zh-cn.ts:374-382`（`files` 文案组）
- Modify: `web/src/i18n/messages/en.ts:374-382`（`files` 文案组）
- Modify: `tests/TEST_CASES.md`（「手工验证」一节，`行菜单按目录用途显示` 行之后）

**Interfaces:**
- Produces（`agentPath.ts`）:
  - `export function uploadNeedsRestart(dir: string, relpaths: string[]): boolean`
- Consumes（`agentPath.ts` 已有）: `lowerSegs(path: string): string[]`、`savedNeedsRestart(path: string): boolean`

- [ ] **Step 0: 记录基线快照**

工作区有无关改动，评审者需要精确 diff：

```bash
cd /Users/zhangfengda/workspace/groot
snap() { local idx; idx=$(mktemp -u); GIT_INDEX_FILE=$idx git read-tree HEAD && GIT_INDEX_FILE=$idx git add -A && GIT_INDEX_FILE=$idx git write-tree | xargs -I{} git commit-tree {} -p HEAD -m "$1"; rm -f "$idx"; }
snap "base: upload-restart-hint"
```

把输出的哈希记为 `BASE` 写进报告。

- [ ] **Step 1: 写 `uploadNeedsRestart` 的断言脚本并确认它失败**

Run（仓库根目录）:

```bash
node --input-type=module -e "
import assert from 'node:assert/strict'
const m = await import('./web/src/components/files/agentPath.ts')
const cases = [
  // dir,               relpaths,                                     expected
  ['agents/weather',    ['agent.md'],                                 true],
  ['agents',            ['new-agent/agent.md'],                       true],
  ['agents/groot',      ['mcp/github.json'],                          true],
  ['Agents/Groot',      ['agent.md'],                                 true],
  ['agents/groot',      ['mcp/github.txt'],                           false],
  ['agents/groot',      ['skills/x/SKILL.md'],                        false],
  ['agents/groot',      ['mcp/sub/extra.json'],                       false],
  ['plugins',           ['agent.md'],                                 false],
  ['api',               ['mcp/x.json'],                               false],
  ['',                  ['agents/x/agent.md'],                        false],
]
for (const [dir, rels, want] of cases) {
  assert.equal(m.uploadNeedsRestart(dir, rels), want, dir + ' ' + rels.join(','))
}
console.log('OK', cases.length)
"
```

Expected: 失败，`TypeError: m.uploadNeedsRestart is not a function`。

- [ ] **Step 2: 在 `agentPath.ts` 末尾实现**

签名见 Interfaces。规则：`lowerSegs(dir)[0] !== 'agents'` 时直接返回 `false`；否则对每个 `relpath` 拼出 `dir + '/' + relpath`（`dir` 为空时用 `relpath`），任一满足 `savedNeedsRestart` 即返回 `true`。函数上方写中文注释：决定的是上传成功提示是否说明重启，仅对 `agents` 下的上传判断，判定复用 `savedNeedsRestart`，指向设计文档 §1.4.4、§2.4。

- [ ] **Step 3: 重跑 Step 1 的脚本**

Expected: 输出 `OK 10`，退出码 0。

- [ ] **Step 4: 增加 i18n 文案**

`zh-cn.ts` 的 `files` 组，在 `uploadDirDone` 之后依次加：

```ts
    uploadOk: '已上传',
    uploadOkNeedsRestart: '已上传，重启服务后生效',
    uploadDirDoneNeedsRestart: '已上传 {total} 个文件，重启服务后生效',
```

`en.ts` 同位置加：

```ts
    uploadOk: 'Uploaded',
    uploadOkNeedsRestart: 'Uploaded. Takes effect after the service restarts',
    uploadDirDoneNeedsRestart: 'Uploaded {total} files. Takes effect after the service restarts',
```

- [ ] **Step 5: 改 `FileTree.vue`**

import 增加 `uploadNeedsRestart`。

`onUploadChange` 改为在上传成功后提示（`run` 返回 `boolean`）：

```ts
async function onUploadChange(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = '' // 允许连续上传同一个文件
  if (!file) return
  if (uploading.value) return // 目录上传进行中，不混入单文件上传
  const dir = uploadDir.value
  if (await run(() => filesApi.upload(dir, file))) {
    ElMessage.success(
      t(uploadNeedsRestart(dir, [file.name]) ? 'files.uploadOkNeedsRestart' : 'files.uploadOk')
    )
  }
}
```

`onDirChange` 末尾的完成提示改为：

```ts
    const restart = uploadNeedsRestart(
      dir,
      items.map((f) => f.webkitRelativePath),
    )
    ElMessage.success(
      t(restart ? 'files.uploadDirDoneNeedsRestart' : 'files.uploadDirDone', {
        total: items.length,
      }),
    )
```

其余控制流（占位、逐文件循环、失败即 `return`、`finally` 刷新）不改。

- [ ] **Step 6: 类型检查与前端构建**

Run:

```bash
cd /Users/zhangfengda/workspace/groot/web && npm run build
```

Expected: `vite build` 输出 `✓ built in ...`，`vue-tsc -b` 无报错，退出码 0。

- [ ] **Step 7: 更新 `tests/TEST_CASES.md`**

在「四、手工验证（Web 界面）」中 `| 行菜单按目录用途显示 |` 行之后插入一行（表头为「| 验证项 | 操作步骤与预期 |」）：

```
| 上传成功提示与重启提示 | 单文件上传任意文件到某个目录，提示「已上传」；在 `agents/<name>/` 上传 `agent.md`、或在 `agents/<name>/mcp/` 上传 `.json` 配置，提示「已上传，重启服务后生效」；目录上传到 `plugins/` 等非 `agents` 目录，完成提示为「已上传 N 个文件」；目录上传到 `agents/` 或 `agents/<name>/` 且其中含 `agent.md` 或 `mcp/*.json`，完成提示为「已上传 N 个文件，重启服务后生效」；不含这两类文件时维持「已上传 N 个文件」；英文界面为对应英文文案 |
```

- [ ] **Step 8: 编译后端供页面核对**

Run:

```bash
cd /Users/zhangfengda/workspace/groot && go build -o dist/groot ./cmd/groot
```

Expected: 退出码 0，无输出。

- [ ] **Step 9: 记录完成快照**

```bash
cd /Users/zhangfengda/workspace/groot
snap() { local idx; idx=$(mktemp -u); GIT_INDEX_FILE=$idx git read-tree HEAD && GIT_INDEX_FILE=$idx git add -A && GIT_INDEX_FILE=$idx git write-tree | xargs -I{} git commit-tree {} -p HEAD -m "$1"; rm -f "$idx"; }
snap "task1: upload-restart-hint"
```

把哈希记为 `TASK1`。报告中给出 `git diff BASE TASK1 --stat`。不执行 `git commit`。
