<!-- 懒加载文件树：el-tree lazy 模式，行悬停「⋯」菜单只列出对该条目可用的操作。 -->
<script setup lang="ts">
import { computed, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Lock, MoreFilled } from '@element-plus/icons-vue'
import { ApiError } from '../../api/client'
import { filesApi } from '../../api/files'
import { iconForName } from './fileIcon'
import {
  isAgentDefinitionPath,
  isAgentDirPath,
  isPluginDirPath,
  lowerSegs,
  offersDirUpload,
  offersFileUpload,
  uploadNeedsRestart,
} from './agentPath'
import { useFilesStore } from '../../stores/files'

const { t } = useI18n()
const files = useFilesStore()

// 同步功能未启用时（FilePanel 收到 sync_disabled 后下传）隐藏「同步此项」菜单项
const props = defineProps<{
  syncDisabled?: boolean
}>()

// 行菜单「同步此项」→ 由 FilePanel 打开单资源同步对话框
const emit = defineEmits<{
  sync: [path: string]
}>()

// 树节点数据（el-tree data 项）
interface TreeItem {
  name: string
  path: string
  leaf: boolean
  readonly: boolean
}

const treeProps = { label: 'name', isLeaf: 'leaf' }

// 文件图标按扩展名区分：图片 / Markdown / 配置数据 / 其他
function iconFor(data: TreeItem) {
  return iconForName(data.name, !data.leaf)
}

// el-tree lazy load：level 0 加载 home 根，其余按节点路径加载
async function loadNode(node: any, resolve: (data: TreeItem[]) => void) {
  const dir = node.level === 0 ? '' : (node.data as TreeItem).path
  try {
    const resp = await filesApi.list(dir)
    if (node.level === 0) {
      files.homePath = resp.home
      // 根列表决定头部 Plugin 组是否可见（设计文档 §1.3.1）
      files.pluginsAvailable = resp.entries.some((e) => e.name === 'plugins' && e.type === 'dir')
    }
    resolve(
      resp.entries.map((e) => ({
        name: e.name,
        path: dir ? `${dir}/${e.name}` : e.name,
        leaf: e.type === 'file',
        readonly: e.readonly,
      }))
    )
  } catch {
    ElMessage.error(t('files.loadFailed'))
    resolve([])
    // 允许用户再次展开时重试，而不是留下永久的空目录。
    // resolve([]) 会把节点置为 loaded 且 isLeaf=true（箭头消失），
    // 必须回退 loaded 后重算 leaf 态才能恢复展开箭头。
    node.loaded = false
    node.expanded = false
    node.updateLeafState()
  }
}

function onNodeClick(data: TreeItem) {
  if (data.leaf) files.previewPath = data.path
}

function onExpand(data: TreeItem) {
  if (!files.expandedKeys.includes(data.path)) files.expandedKeys.push(data.path)
}
// 必须连同子树的展开记录一起清掉：default-expanded-keys 是响应式绑定，
// 残留的子孙 key 会被 el-tree 以 autoExpandParent 重新展开，
// 把刚收起的父节点又拉开（表现为只能从最深一层逐层收起）。
function onCollapse(data: TreeItem) {
  dropExpandedUnder(data.path)
}

// 默认 Agent 的名字，与后端 agent.MainAgentName 一致
const MAIN_AGENT = 'groot'

// 既不能删除也不能改名的条目，与后端 webfiles 的规则逐条对应：
//   - home 下的一级目录
//   - agents/groot、agents/groot/agent.md（默认 Agent 的目录与定义文件）
//   - agents/<name>/mcp、agents/<name>/skills（任一 Agent 的资源目录）
// 这些条目由运行时按固定名称查找，改名或删除会让 Agent 或其资源失效。
function isProtected(data: TreeItem): boolean {
  const segs = lowerSegs(data.path)
  if (segs.length === 1) return !data.leaf
  if (segs[0] !== 'agents') return false
  if (segs.length === 2) return segs[1] === MAIN_AGENT
  if (segs.length === 3) {
    if (segs[2] === 'mcp' || segs[2] === 'skills') return true
    return segs[1] === MAIN_AGENT && segs[2] === 'agent.md'
  }
  return false
}

// Agent 定义文件 agents/<name>/agent.md 一律不可改名，也不可删除（含默认 Agent）：
// 行菜单只保留下载，文件仍可编辑。
function isAgentDefinitionFile(data: TreeItem): boolean {
  return isAgentDefinitionPath(data.path)
}

// 路径恰为 agents/<name>（非默认 Agent）的目录：删除它会连同其全部 skill 与 MCP 配置一起删除。
function isDeletableAgentDir(data: TreeItem): boolean {
  return !data.leaf && isAgentDirPath(data.path) && data.name.toLowerCase() !== MAIN_AGENT
}

// —— 行菜单：只列出对该条目可用的操作（设计文档 §1.3.6）——

function canRename(data: TreeItem): boolean {
  return !data.readonly && !isProtected(data) && !isAgentDefinitionFile(data)
}
function canDelete(data: TreeItem): boolean {
  return !data.readonly && !isProtected(data) && !isAgentDefinitionFile(data)
}
function showUploadFile(data: TreeItem): boolean {
  return !data.leaf && offersFileUpload(data.path)
}
function showUploadDir(data: TreeItem): boolean {
  return !data.leaf && dirUploadSupported && offersDirUpload(data.path)
}
function showSync(data: TreeItem): boolean {
  // agents/<name>/agent.md 是 Agent 定义文件，只提供下载；同步从所属 Agent
  // 或 agents 目录整体发起，文件行不显示「同步此项」。
  return !props.syncDisabled && !isAgentDefinitionFile(data) && isSyncable(data.path)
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

function parentDir(p: string): string {
  const i = p.lastIndexOf('/')
  return i < 0 ? '' : p.slice(0, i)
}

// —— 配置同步入口 ——

// 与后端 sync.SyncableResourceRoots 对应；不在白名单内的路径不显示同步入口。
// plugins 只允许在根目录发起（插件代码整体同步），plugins/<name> 不提供单插件入口。
const SYNCABLE_ROOTS = ['agents']

// 与后端 sync.isDirectSkillFile（internal/sync/resource.go）一致：
// skill 目录内的单个文件不允许单独同步，必须操作整个 skill 目录。
//   agents/{agent}/skills/{skill}/{file}   → 段数 >= 5、首段为 agents 且第 3 段为 skills
function isDirectSkillFile(path: string): boolean {
  const parts = path.split('/')
  return parts.length >= 5 && parts[0] === 'agents' && parts[2] === 'skills'
}

// 与后端 sync.ValidateSyncPath 保持一致，避免用户点了同步却收到 400。
// 这里刻意不做大小写归一化：后端白名单是字面匹配，放宽会让大小写变体的目录
// 出现一个点了必然返回 400 的「同步此项」入口。
function isSyncable(path: string): boolean {
  const inWhitelist =
    path === 'plugins' ||
    SYNCABLE_ROOTS.some((root) => path === root || path.startsWith(root + '/'))
  return inWhitelist && !isDirectSkillFile(path)
}

// —— 行操作 ——

// 文件/目录名：以字母数字开头，不含路径分隔符，且不以点/空格结尾（与后端 validFileName 一致）
const NAME_RE = /^[\p{L}\p{N}](?:[\p{L}\p{N} ()._-]{0,62}[\p{L}\p{N})_-])?$/u

async function promptName(
  title: string,
  message = t('files.namePrompt'),
  defaultValue = ''
): Promise<string | null> {
  try {
    const { value } = await ElMessageBox.prompt(message, title, {
      inputValue: defaultValue,
      inputPattern: NAME_RE,
      inputErrorMessage: t('files.fileNameInvalid'),
    })
    return value?.trim() || null
  } catch {
    return null // 用户取消
  }
}

async function run(op: () => Promise<unknown>): Promise<boolean> {
  try {
    await op()
    files.refresh()
    return true
  } catch (e: any) {
    ElMessage.error(e?.message || t('files.opFailed'))
    return false
  }
}

// 节点路径变更/删除后，清掉它及其子树的展开记录
function dropExpandedUnder(path: string) {
  files.expandedKeys = files.expandedKeys.filter(
    (k) => k !== path && !k.startsWith(path + '/')
  )
}

async function onCommand(cmd: string, data: TreeItem) {
  switch (cmd) {
    case 'rename': {
      const name = await promptName(t('files.rename'), t('files.renamePrompt'), data.name)
      if (!name) return
      const to = parentDir(data.path) ? `${parentDir(data.path)}/${name}` : name
      if (await run(() => filesApi.rename(data.path, to))) {
        dropExpandedUnder(data.path)
        // Agent 的集合与插件代码都在启动时加载：改名后需重启服务才以新名字生效
        if (!data.leaf && (isAgentDirPath(data.path) || isPluginDirPath(data.path))) {
          ElMessage.success(t('files.needsRestart'))
        }
      }
      break
    }
    case 'delete': {
      try {
        // 删除整个 Agent 或插件目录都是递归删除，用单独的文案说明后果
        const message =
          !data.leaf && isPluginDirPath(data.path)
            ? t('files.deletePluginConfirm', { name: data.name })
            : isDeletableAgentDir(data)
              ? t('files.deleteAgentConfirm', { name: data.name })
              : t('files.deleteConfirm', { name: data.name })
        await ElMessageBox.confirm(message, t('files.del'), { type: 'warning' })
      } catch {
        return
      }
      if (await run(() => filesApi.remove(data.path))) dropExpandedUnder(data.path)
      break
    }
    case 'download': {
      const a = document.createElement('a')
      a.href = filesApi.downloadUrl(data.path)
      a.download = data.name
      a.click()
      break
    }
    case 'uploadFile': {
      uploadDir.value = data.path
      uploadInput.value?.click()
      break
    }
    case 'uploadDir': {
      uploadDir.value = data.path
      dirInput.value?.click()
      break
    }
    case 'sync': {
      emit('sync', data.path)
      break
    }
  }
}

// 上传：隐藏 input，change 后提交
const uploadInput = ref<HTMLInputElement | null>(null)
const uploadDir = ref('')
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

const dirInput = ref<HTMLInputElement | null>(null)

// 目录上传单批上限（设计文档 §1.4.5）。服务端逐文件受理、看不到整批，
// 这是前端兜底，防止误选巨大目录把浏览器与服务端拖住。
const MAX_DIR_FILES = 500

// 目录上传进度，非空时树区域显示 v-loading 遮罩
const uploading = ref(false)
const progress = ref({ done: 0, total: 0 })
const progressText = computed(() =>
  t('files.uploadDirProgress', { done: progress.value.done, total: progress.value.total }),
)

// 浏览器不支持目录选择（主要是移动端）时隐藏「上传目录」菜单项
const dirUploadSupported = 'webkitdirectory' in HTMLInputElement.prototype

// 目录上传编排：占位建目标根目录（探测冲突）→ 逐文件上传。
// 首个失败立即中断：已传部分保留（不自动清理，删一半比留一半更难解释），
// 401 时若不中断，剩余每个文件都会再触发一次未登录跳转与错误弹窗。
// 不套 run()——它每个文件刷一次树、弹一条错，批量场景由这里统一收尾。
async function onDirChange(e: Event) {
  const input = e.target as HTMLInputElement
  const picked = Array.from(input.files ?? [])
  input.value = '' // 允许连续选择同一目录
  if (!picked.length) return
  // 重入守卫：v-loading 遮罩是树容器内随内容滚动的绝对定位子元素，
  // 树高于视口时向下滚动会让遮罩滚出视口、下方行菜单裸露可点，
  // 不拦的话第二个编排会与进行中的批次互踩 uploading/progress/uploadDir。
  if (uploading.value) return

  // 相对路径任一段以 "." 开头的文件（.DS_Store、.git/ 内容）一律跳过，
  // 与后端列表接口过滤隐藏项的行为一致；后端也会拒绝这类段，前端过滤
  // 是为了不让它们计入进度与失败统计。
  const items = picked.filter((f) => {
    const rel = f.webkitRelativePath
    return rel !== '' && !rel.split('/').some((seg) => seg.startsWith('.'))
  })
  if (!items.length) {
    ElMessage.warning(t('files.uploadDirEmpty'))
    return
  }
  if (items.length > MAX_DIR_FILES) {
    ElMessage.error(t('files.uploadDirTooMany', { count: items.length, limit: MAX_DIR_FILES }))
    return
  }

  const dir = uploadDir.value
  // webkitRelativePath 首段即所选目录名，占位建出它以探测同名冲突
  const rootName = items[0].webkitRelativePath.split('/')[0]
  uploading.value = true
  progress.value = { done: 0, total: items.length }
  try {
    try {
      await filesApi.uploadPrepare(dir, rootName)
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        ElMessage.error(t('files.uploadDirExists', { name: rootName }))
      } else {
        ElMessage.error(err instanceof ApiError ? err.message : t('files.opFailed'))
      }
      return
    }
    for (const f of items) {
      try {
        await filesApi.upload(dir, f, f.webkitRelativePath)
      } catch (err) {
        const msg = err instanceof ApiError ? err.message : t('files.opFailed')
        ElMessage.error(
          t('files.uploadDirFailed', {
            path: f.webkitRelativePath,
            done: progress.value.done,
            total: items.length,
            reason: msg,
          }),
        )
        return
      }
      progress.value.done++
    }
    const restart = uploadNeedsRestart(
      dir,
      items.map((f) => f.webkitRelativePath),
    )
    ElMessage.success(
      t(restart ? 'files.uploadDirDoneNeedsRestart' : 'files.uploadDirDone', {
        total: items.length,
      }),
    )
  } finally {
    uploading.value = false
    files.refresh() // 无论成败都刷新一次，让已传部分立即可见
  }
}
</script>

<template>
  <div class="file-tree" v-loading="uploading" :element-loading-text="progressText">
    <el-tree
      :key="files.treeVersion"
      lazy
      :load="loadNode"
      :props="treeProps"
      node-key="path"
      :default-expanded-keys="files.expandedKeys"
      :expand-on-click-node="true"
      @node-click="onNodeClick"
      @node-expand="onExpand"
      @node-collapse="onCollapse"
    >
      <template #default="{ data }">
        <div class="tree-row">
          <el-icon :size="15" class="tree-icon">
            <component :is="iconFor(data)" />
          </el-icon>
          <span class="tree-name">{{ data.name }}</span>
          <el-icon v-if="data.readonly" :size="12" class="tree-lock" :title="t('files.readonlyTag')">
            <Lock />
          </el-icon>
          <el-dropdown
            v-if="hasMenu(data)"
            trigger="click"
            class="tree-more"
            @command="(cmd: string) => onCommand(cmd, data)"
          >
            <el-icon :size="14" @click.stop><MoreFilled /></el-icon>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item v-if="canRename(data)" command="rename">
                  {{ t('files.rename') }}
                </el-dropdown-item>
                <el-dropdown-item v-if="data.leaf" command="download">
                  {{ t('files.download') }}
                </el-dropdown-item>
                <el-dropdown-item v-if="showUploadFile(data)" command="uploadFile">
                  {{ t('files.uploadFile') }}
                </el-dropdown-item>
                <el-dropdown-item v-if="showUploadDir(data)" command="uploadDir">
                  {{ t('files.uploadDir') }}
                </el-dropdown-item>
                <el-dropdown-item v-if="showSync(data)" command="sync">
                  {{ t('files.syncScopeOne') }}
                </el-dropdown-item>
                <el-dropdown-item v-if="canDelete(data)" command="delete" divided>
                  {{ t('files.del') }}
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </template>
    </el-tree>
    <input ref="uploadInput" type="file" hidden @change="onUploadChange" />
    <input ref="dirInput" type="file" webkitdirectory multiple hidden @change="onDirChange" />
  </div>
</template>

<style scoped>
.file-tree {
  flex: 1;
  overflow: auto;
  padding: 4px 6px;
}
.tree-row {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 6px;
  padding-right: 4px;
}
.tree-icon {
  flex-shrink: 0;
  opacity: 0.75;
}
.tree-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.tree-lock {
  flex-shrink: 0;
  opacity: 0.5;
}
/* ⋯ 按钮：默认隐藏，悬停行时浮现 */
.tree-more {
  flex-shrink: 0;
  opacity: 0;
  transition: opacity 0.15s;
  margin-right: 8px;
}
.tree-row:hover .tree-more {
  opacity: 0.7;
}
</style>
