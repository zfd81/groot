<!-- 右侧抽屉容器：工具栏（Skill / MCP / Agent / Plugin 四组新建/上传菜单，对话框见
     ScaffoldDialog / ImportDialog；全屏 / 收起）、路径栏、树/预览切换、宽度拖动。 -->
<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { FullScreen, Refresh, Sort } from '@element-plus/icons-vue'
import PanelIcon from './PanelIcon.vue'
import BoltIcon from './BoltIcon.vue'
import WrenchIcon from './WrenchIcon.vue'
import FileTree from './FileTree.vue'
import FilePreview from './FilePreview.vue'
import FileEditorModal from './FileEditorModal.vue'
import SyncDialog from './SyncDialog.vue'
import ScaffoldDialog from './ScaffoldDialog.vue'
import ImportDialog from './ImportDialog.vue'
import { agentOfPath } from './agentOptions'
import { useFilesStore, clampWidth } from '../../stores/files'

const { t } = useI18n()
const files = useFilesStore()

// —— 宽度拖动 ——
let dragStartX = 0
let dragStartW = 0

function onDragStart(e: MouseEvent) {
  dragStartX = e.clientX
  dragStartW = files.width
  document.addEventListener('mousemove', onDragMove)
  document.addEventListener('mouseup', onDragEnd)
  document.body.style.userSelect = 'none'
}
function onDragMove(e: MouseEvent) {
  files.width = clampWidth(dragStartW + (dragStartX - e.clientX))
}
function onDragEnd() {
  document.removeEventListener('mousemove', onDragMove)
  document.removeEventListener('mouseup', onDragEnd)
  document.body.style.userSelect = ''
}
onBeforeUnmount(onDragEnd)

// —— scaffold 创建 / 上传 ——
type ScaffoldKind = 'skill' | 'mcp' | 'agent' | 'plugin'

// skill / mcp 在所属 Agent 目录内的资源目录名（成功后先展开相关目录再刷新树，便于定位新条目）
const SCAFFOLD_DIR: Record<'skill' | 'mcp', string> = {
  skill: 'skills',
  mcp: 'mcp',
}

// 目录选择依赖 webkitdirectory；不支持的浏览器（主要是移动端）只保留 MCP 上传。
const supportsDir = 'webkitdirectory' in document.createElement('input')

const scaffoldOpen = ref(false)
const scaffoldKind = ref<ScaffoldKind>('skill')
const scaffoldTitle = ref('')
const scaffoldDefaultAgent = ref('')

const importOpen = ref(false)
const importKind = ref<ScaffoldKind>('skill')
const importTitle = ref('')
const importDefaultAgent = ref('')

function newTitleOf(kind: ScaffoldKind): string {
  switch (kind) {
    case 'skill':
      return t('files.newSkill')
    case 'mcp':
      return t('files.newMcp')
    case 'agent':
      return t('files.newAgent')
    case 'plugin':
      return t('files.newPlugin')
  }
}

function uploadTitleOf(kind: ScaffoldKind): string {
  switch (kind) {
    case 'skill':
      return t('files.uploadSkill')
    case 'mcp':
      return t('files.uploadMcp')
    case 'agent':
      return t('files.uploadAgent')
    case 'plugin':
      return t('files.uploadPlugin')
  }
}

// 下拉菜单命令：new = 打开创建对话框，upload = 打开上传对话框。
function onGroupAction(kind: ScaffoldKind, action: string | number | object) {
  if (action === 'new') scaffold(kind, newTitleOf(kind))
  else if (action === 'upload') openImport(kind)
}

// 打开创建对话框；skill / mcp 按当前预览或编辑中的文件所在 Agent 预选「所属 Agent」，
// 不在任何 Agent 内时由对话框默认选中 groot；agent / plugin 不归属 Agent。
function scaffold(kind: ScaffoldKind, title: string) {
  scaffoldKind.value = kind
  scaffoldTitle.value = title
  scaffoldDefaultAgent.value =
    kind === 'agent' || kind === 'plugin' ? '' : agentOfPath(files.previewPath || files.editorPath)
  scaffoldOpen.value = true
}

function openImport(kind: ScaffoldKind) {
  importKind.value = kind
  importTitle.value = uploadTitleOf(kind)
  importDefaultAgent.value =
    kind === 'skill' || kind === 'mcp'
      ? agentOfPath(files.previewPath || files.editorPath)
      : ''
  importOpen.value = true
}

// 展开目录链；已展开的节点不重复追加。
function expand(keys: string[]) {
  for (const k of keys) if (!files.expandedKeys.includes(k)) files.expandedKeys.push(k)
}

// 创建成功：展开新条目所在目录链，刷新树并直接进编辑。
// agent 对 skill / mcp 是所属 Agent（资源在 agents/<agent>/<dir> 下），对 kind=agent 是新建的 Agent 名。
function onScaffolded(path: string, agent: string) {
  const kind = scaffoldKind.value
  files.previewPath = ''
  files.editorPath = path
  if (kind === 'plugin') {
    // 后端返回 plugins/<name>/app/main.py
    const pluginName = path.split('/')[1]
    expand(['plugins', `plugins/${pluginName}`, `plugins/${pluginName}/app`])
    files.refresh()
    // 新建成功的语义用 needsRestart（「重启服务后生效」）；uploadPluginNeedsRestart
    // 的文案是「已上传，重启服务后生效」，描述的是上传而非新建。
    ElMessage.success(t('files.needsRestart'))
    return
  }
  const keys = ['agents', `agents/${agent}`]
  if (kind !== 'agent') keys.push(`agents/${agent}/${SCAFFOLD_DIR[kind]}`)
  expand(keys)
  files.refresh()
  // Agent 与 MCP 配置在服务启动时加载；skill 每次请求实时扫描，创建后即可用
  if (kind !== 'skill') ElMessage.success(t('files.needsRestart'))
}

// 上传成功：不自动打开编辑器，只展开目标目录链并刷新即可定位；
// 提示沿用现有 key（Skill 用 uploadOk，MCP/Agent/Plugin 用「已上传，重启服务后生效」）。
function onImported(_path: string, name: string, agent: string) {
  const kind = importKind.value
  files.previewPath = ''
  switch (kind) {
    case 'skill':
      expand(['agents', `agents/${agent}`, `agents/${agent}/skills`])
      files.refresh()
      ElMessage.success(t('files.uploadOk'))
      break
    case 'mcp':
      expand(['agents', `agents/${agent}`, `agents/${agent}/mcp`])
      files.refresh()
      ElMessage.success(t('files.uploadOkNeedsRestart'))
      break
    case 'agent':
      expand(['agents', `agents/${name}`])
      files.refresh()
      ElMessage.success(t('files.uploadOkNeedsRestart'))
      break
    case 'plugin':
      expand(['plugins', `plugins/${name}`, `plugins/${name}/app`])
      files.refresh()
      ElMessage.success(t('files.uploadPluginNeedsRestart'))
      break
  }
}

// 面板打开后探测 plugins/ 目录是否存在，决定是否渲染 Plugin 入口。
onMounted(() => {
  void files.refreshPluginsAvailable()
})

// —— 配置同步 ——
const syncOpen = ref(false)
const syncScope = ref<string | undefined>(undefined) // undefined = 全量同步
// 同步功能未启用（后端返回 sync_disabled）时隐藏所有同步入口（设计文档 §1.8/§1.9）。
// 会话内记忆即可：服务端模式运行期不变，页面刷新后重新探测。
const syncDisabled = ref(false)

function openSync(scope?: string) {
  syncScope.value = scope
  syncOpen.value = true
}

// pull 会覆盖本地文件：刷新文件树，并关闭已打开的编辑器与预览，
// 避免用户在陈旧内容上保存、把刚拉取的内容覆盖回去（设计文档 §1.7）。
// push 只写数据库、本地文件不变，无需任何刷新，故不监听 @pushed。
function onPulled() {
  files.editorPath = ''
  files.previewPath = ''
  files.refresh()
}
</script>

<template>
  <aside
    class="file-panel"
    :class="{ fullscreen: files.fullscreen }"
    :style="files.fullscreen ? undefined : { width: files.width + 'px' }"
  >
    <div v-if="!files.fullscreen" class="drag-handle" @mousedown="onDragStart"></div>

    <header class="panel-head">
      <span class="panel-title">{{ t('files.title') }}</span>
      <!-- 四组资源入口：点图标展开「新建 / 上传」菜单。原生 title 延迟由浏览器固定，
           改用 el-tooltip 缩短到 200ms，与 SettingsModal 中 Agent 卡片按钮的做法一致。
           Skill / MCP 沿用实心 SVG，Agent / Plugin 用 emoji；右下角 ▾ 提示可展开。 -->
      <el-tooltip :content="t('files.groupSkill')" :show-after="200" placement="bottom">
        <el-dropdown class="head-group" trigger="click" @command="onGroupAction('skill', $event)">
          <button class="head-icon" type="button">
            <el-icon :size="17"><BoltIcon /></el-icon>
            <span class="head-caret" aria-hidden="true">▾</span>
          </button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="new">{{ t('files.newSkill') }}</el-dropdown-item>
              <el-dropdown-item v-if="supportsDir" command="upload">
                {{ t('files.uploadSkill') }}…
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </el-tooltip>
      <el-tooltip :content="t('files.groupMcp')" :show-after="200" placement="bottom">
        <el-dropdown class="head-group" trigger="click" @command="onGroupAction('mcp', $event)">
          <button class="head-icon" type="button">
            <el-icon :size="17"><WrenchIcon /></el-icon>
            <span class="head-caret" aria-hidden="true">▾</span>
          </button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="new">{{ t('files.newMcp') }}</el-dropdown-item>
              <el-dropdown-item command="upload">{{ t('files.uploadMcp') }}…</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </el-tooltip>
      <el-tooltip :content="t('files.groupAgent')" :show-after="200" placement="bottom">
        <el-dropdown class="head-group" trigger="click" @command="onGroupAction('agent', $event)">
          <button class="head-icon" type="button">
            <span class="head-emoji" aria-hidden="true">🤖</span>
            <span class="head-caret" aria-hidden="true">▾</span>
          </button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="new">{{ t('files.newAgent') }}</el-dropdown-item>
              <el-dropdown-item v-if="supportsDir" command="upload">
                {{ t('files.uploadAgent') }}…
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </el-tooltip>
      <el-tooltip
        v-if="files.pluginsAvailable"
        :content="t('files.groupPlugin')"
        :show-after="200"
        placement="bottom"
      >
        <el-dropdown class="head-group" trigger="click" @command="onGroupAction('plugin', $event)">
          <button class="head-icon" type="button">
            <span class="head-emoji" aria-hidden="true">🧩</span>
            <span class="head-caret" aria-hidden="true">▾</span>
          </button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="new">{{ t('files.newPlugin') }}</el-dropdown-item>
              <el-dropdown-item v-if="supportsDir" command="upload">
                {{ t('files.uploadPlugin') }}…
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </el-tooltip>
      <el-tooltip v-if="!syncDisabled" :content="t('files.sync')" :show-after="200" placement="bottom">
        <button class="head-icon" type="button" @click="openSync()">
          <el-icon :size="16"><Sort /></el-icon>
        </button>
      </el-tooltip>
      <span class="head-gap"></span>
      <el-tooltip
        :content="files.fullscreen ? t('files.exitFullscreen') : t('files.fullscreen')"
        :show-after="200"
        placement="bottom"
      >
        <button class="head-icon" type="button" @click="files.fullscreen = !files.fullscreen">
          <el-icon :size="15"><FullScreen /></el-icon>
        </button>
      </el-tooltip>
      <el-tooltip :content="t('files.collapse')" :show-after="200" placement="bottom">
        <button class="head-icon" type="button" @click="files.toggle()">
          <el-icon :size="16"><PanelIcon /></el-icon>
        </button>
      </el-tooltip>
    </header>

    <div class="path-bar">
      <span class="path-text" :title="files.homePath">{{ files.homePath || '~/.groot' }}</span>
      <button class="head-icon" type="button" :title="t('files.refresh')" @click="files.refresh()">
        <el-icon :size="14"><Refresh /></el-icon>
      </button>
    </div>

    <FileTree v-show="!files.previewPath" :sync-disabled="syncDisabled" @sync="openSync" />
    <FilePreview v-if="files.previewPath" :path="files.previewPath" />
    <FileEditorModal />
    <ScaffoldDialog
      v-model="scaffoldOpen"
      :kind="scaffoldKind"
      :title="scaffoldTitle"
      :default-agent="scaffoldDefaultAgent"
      @created="onScaffolded"
    />
    <ImportDialog
      v-model="importOpen"
      :kind="importKind"
      :title="importTitle"
      :default-agent="importDefaultAgent"
      @imported="onImported"
    />
    <SyncDialog v-model="syncOpen" :scope="syncScope" @pulled="onPulled"
      @disabled="syncDisabled = true" />
  </aside>
</template>

<style scoped>
.file-panel {
  flex-shrink: 0;
  height: 100vh;
  display: flex;
  flex-direction: column;
  position: relative;
  border-left: 1px solid rgba(127, 127, 127, 0.15);
  background: var(--el-bg-color);
}
.file-panel.fullscreen {
  flex: 1;
  min-width: 0;
}
.drag-handle {
  position: absolute;
  left: -3px;
  top: 0;
  bottom: 0;
  width: 6px;
  cursor: col-resize;
  z-index: 2;
}
.panel-head {
  flex-shrink: 0;
  height: 56px;
  display: flex;
  align-items: center;
  gap: 2px;
  padding: 0 10px;
  border-bottom: 1px solid rgba(127, 127, 127, 0.15);
}
.panel-title {
  flex-shrink: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
  margin-right: 8px;
}
/* 资源入口与右侧操作按钮不参与压缩，窄宽度下只让标题省略。 */
.head-group {
  flex-shrink: 0;
}
.head-gap {
  flex: 1;
}
.head-icon {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: inherit;
  opacity: 0.65;
  cursor: pointer;
  transition: background 0.15s, opacity 0.15s;
}
/* 右下角 7px ▾：提示点击图标会展开「新建 / 上传」菜单；不参与布局、不拦截点击。 */
.head-caret {
  position: absolute;
  right: 1px;
  bottom: 1px;
  font-size: 7px;
  line-height: 1;
  opacity: 0.5;
  pointer-events: none;
}
/* 技能 / MCP 工具 / Agent / Plugin 四个入口沿用对话区 TranscriptStep 行首的
   ⚡ / 🔧 / 🤖 / 🧩 语义。前两者 emoji 在系统字体下笔画偏细，改为实心 SVG
   （BoltIcon / WrenchIcon，17px）；🤖 / 🧩 保留 emoji，字号按 28px 按钮位取 15px，
   与相邻线性图标视觉等大。 */
.head-emoji {
  font-size: 15px;
  line-height: 1;
}
.head-icon:hover {
  background: rgba(127, 127, 127, 0.12);
  opacity: 0.95;
}
.path-bar {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border-bottom: 1px solid rgba(127, 127, 127, 0.12);
}
.path-text {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 0.78em;
  opacity: 0.6;
  direction: rtl; /* 路径过长时保留结尾（目录名）可见 */
  text-align: left;
}
</style>
