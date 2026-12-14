<!-- 资源上传对话框：skill / agent / plugin 选择目录，mcp 选择 JSON 文件；
     选择后做本地预校验，通过后一次 multipart 请求提交。服务端仍会完整复验。 -->
<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { filesApi } from '../../api/files'
import { ApiError } from '../../api/client'
import { MAIN_AGENT, loadAgentNames } from './agentOptions'

const props = defineProps<{
  modelValue: boolean
  kind: 'skill' | 'mcp' | 'agent' | 'plugin'
  title: string
  defaultAgent?: string
}>()
const emit = defineEmits<{
  (e: 'update:modelValue', v: boolean): void
  (e: 'imported', path: string, name: string, agent: string): void
}>()

const { t } = useI18n()

// 与后端 scaffoldNameRe / ValidPluginName 保持一致。
const NAME_RE = /^[A-Za-z][A-Za-z0-9_-]{0,63}$/
const PLUGIN_NAME_RE = /^[a-z0-9][a-z0-9_-]*$/
// 与后端 memory.MaxAgentNameLen 一致（按码点计数）。
const MAX_AGENT_NAME_LEN = 31

// 与后端导入限制一致（设计文档 §1.4.7）。
const MAX_FILES = 500
const MAX_FILE_SIZE = 20 * 1024 * 1024
const MAX_TOTAL_SIZE = 64 * 1024 * 1024

interface ImportItem {
  path: string
  file: File
}

const agent = ref(MAIN_AGENT)
const agents = ref<string[]>([])
// File 不应被 Vue 深层代理，整批替换即可。
const selected = shallowRef<ImportItem[]>([])
const skippedCount = ref(0)
const submitting = ref(false)
const pluginMissing = ref(false)
// MCP 的 JSON 解析是异步的：选择文件时解析并把结果存下来，供同步的 validationError 使用。
const mcpError = ref('')
const mcpParsing = ref(false)
let mcpSeq = 0

const dirInput = ref<HTMLInputElement | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)

// Agent 目录不嵌套，Plugin 直接落到 plugins/，只有 Skill / MCP 需要所属 Agent。
const hasAgentField = computed(() => props.kind === 'skill' || props.kind === 'mcp')

const items = computed<ImportItem[]>(() => selected.value)

// 资源名：目录类取所选目录根段，MCP 取文件名去掉 .json。
const name = computed(() => {
  if (props.kind === 'mcp') {
    const p = items.value[0]?.path ?? ''
    return p.replace(/\.json$/, '')
  }
  return items.value[0]?.path.split('/')[0] ?? ''
})

const pickLabel = computed(() =>
  props.kind === 'mcp' ? t('files.selectFile') : t('files.selectDir')
)

// 只读框展示所选来源的完整相对路径：目录列出每个文件的 webkitRelativePath，
// MCP 列出文件名。浏览器不提供本地绝对路径。
const sourcePaths = computed(() => items.value.map((it) => it.path))

// 去根后的相对路径（多段目录选择时用于检查主文件是否存在）。
function relPathOf(path: string): string {
  return path.split('/').slice(1).join('/')
}

// 目录类选择的过滤规则：隐藏段、__pycache__、任一段以 .pyc 结尾的文件；
// Plugin 去根后首段为 models。与后端 importPathExcluded 的判定保持一致。
function isExcluded(path: string): boolean {
  const segs = path.split('/')
  if (segs.some((seg) => seg.startsWith('.') || seg === '__pycache__')) return true
  if (segs.some((seg) => seg.endsWith('.pyc'))) return true
  if (props.kind === 'plugin' && segs[1] === 'models') return true
  return false
}

function pick() {
  if (props.kind === 'mcp') fileInput.value?.click()
  else dirInput.value?.click()
}

function onDirChange(e: Event) {
  const input = e.target as HTMLInputElement
  const picked = Array.from(input.files ?? [])
  input.value = '' // 允许重复选择同一目录
  let skipped = 0
  const next: ImportItem[] = []
  for (const file of picked) {
    const path = file.webkitRelativePath || file.name
    if (isExcluded(path)) {
      skipped++
      continue
    }
    next.push({ path, file })
  }
  selected.value = next
  skippedCount.value = skipped
}

function onFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  const picked = Array.from(input.files ?? [])
  input.value = '' // 允许重复选择同一文件
  selected.value = picked.map((file) => ({
    path: file.webkitRelativePath || file.name,
    file,
  }))
  skippedCount.value = 0
  void parseMcp()
}

// 选择 MCP 文件后在浏览器内解析一次 JSON；结果存入 mcpError，供同步校验使用。
// 序号守卫保证快速重选或关闭对话框时旧响应不会回写。
async function parseMcp() {
  const seq = ++mcpSeq
  mcpError.value = ''
  mcpParsing.value = false
  const list = items.value
  if (props.kind !== 'mcp' || list.length !== 1 || !/\.json$/.test(list[0].path)) return
  mcpParsing.value = true
  try {
    const parsed: unknown = JSON.parse(await list[0].file.text())
    if (seq !== mcpSeq) return
    const parsedName =
      parsed && typeof parsed === 'object' ? (parsed as { name?: unknown }).name : undefined
    if (typeof parsedName !== 'string' || parsedName.trim() === '') {
      mcpError.value = t('files.importMcpNoName')
    }
  } catch {
    if (seq === mcpSeq) mcpError.value = t('files.importMcpInvalid')
  } finally {
    if (seq === mcpSeq) mcpParsing.value = false
  }
}

// 本地预校验：返回翻译后的错误文案，空串表示通过。
// 尚未选择文件时不显示内联错误（按钮由 items.length 控制禁用）；
// 选择后文件全部被过滤掉时内联提示 importEmpty，按钮保持禁用。
const validationError = computed(() => {
  const list = items.value
  if (!list.length) return skippedCount.value > 0 ? t('files.importEmpty') : ''
  if (list.length > MAX_FILES) return t('files.importTooMany')
  if (
    list.some((it) => it.file.size > MAX_FILE_SIZE) ||
    list.reduce((sum, it) => sum + it.file.size, 0) > MAX_TOTAL_SIZE
  ) {
    return t('files.importTooLarge')
  }

  const n = name.value
  if (props.kind === 'plugin') {
    if (!PLUGIN_NAME_RE.test(n) || n === 'healthz') return t('files.importPluginNameInvalid')
  } else if (props.kind === 'agent') {
    // Agent 名称另受 31 字符上限约束，且不能与内置 groot 同名（不区分大小写）。
    if (
      !NAME_RE.test(n) ||
      Array.from(n).length > MAX_AGENT_NAME_LEN ||
      n.toLowerCase() === MAIN_AGENT
    ) {
      return t('files.importNameInvalid')
    }
  } else if (!NAME_RE.test(n)) {
    return t('files.importNameInvalid')
  }

  if (props.kind === 'mcp') {
    if (list.length !== 1 || !/\.json$/.test(list[0].path)) return t('files.importMcpInvalid')
    return mcpError.value
  }

  const rel = new Set(list.map((it) => relPathOf(it.path)))
  if (props.kind === 'skill' && !rel.has('SKILL.md')) return t('files.importSkillNoManifest')
  if (props.kind === 'agent' && !rel.has('agent.md')) return t('files.importAgentNoDefinition')
  if (
    props.kind === 'plugin' &&
    (!rel.has('app/__init__.py') ||
      !rel.has('app/main.py') ||
      !rel.has('requirements.txt'))
  ) {
    return t('files.importPluginMissing')
  }
  return ''
})

const canImport = computed(
  () => items.value.length > 0 && !mcpParsing.value && !validationError.value
)

async function submit() {
  if (submitting.value || pluginMissing.value) return
  // 按钮已按校验状态禁用；这里再查一次，防止解析竞态或状态尚未刷新。
  if (mcpParsing.value) return
  if (!items.value.length) {
    ElMessage.error(t('files.importEmpty'))
    return
  }
  if (validationError.value) {
    ElMessage.error(validationError.value)
    return
  }
  submitting.value = true
  try {
    // apiAgent 仅 skill / mcp 使用：后端对 agent / plugin 的非空 agent 字段返回 400。
    const apiAgent =
      props.kind === 'skill' || props.kind === 'mcp' ? agent.value : ''
    // emitAgent 按回调契约：skill / mcp 为所属 Agent，agent 为资源名，plugin 为空。
    const emitAgent =
      props.kind === 'skill' || props.kind === 'mcp'
        ? agent.value
        : props.kind === 'agent'
          ? name.value
          : ''
    const resp = await filesApi.importResource(props.kind, apiAgent, items.value)
    emit('imported', resp.path, name.value, emitAgent)
    close()
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : String(e))
  } finally {
    submitting.value = false
  }
}

function close() {
  emit('update:modelValue', false)
}

async function loadAgents() {
  agents.value = await loadAgentNames()
}

// 失效进行中的探测结果，避免关闭或切换类型后旧响应回写状态。
let probeSeq = 0

async function probePlugin() {
  const seq = ++probeSeq
  pluginMissing.value = false
  try {
    await filesApi.list('plugins')
  } catch (e) {
    if (seq !== probeSeq) return
    // 只有 404（目录不存在）说明插件功能未初始化；其他错误不阻断导入。
    if (e instanceof ApiError && e.status === 404) pluginMissing.value = true
  }
}

function reset() {
  probeSeq++
  mcpSeq++
  selected.value = []
  skippedCount.value = 0
  submitting.value = false
  pluginMissing.value = false
  mcpError.value = ''
  mcpParsing.value = false
}

watch(
  [() => props.modelValue, () => props.kind],
  async ([open]) => {
    reset()
    if (!open) return
    agent.value = props.defaultAgent || MAIN_AGENT
    if (hasAgentField.value) {
      await loadAgents()
      if (agent.value !== MAIN_AGENT && !agents.value.includes(agent.value)) {
        agent.value = MAIN_AGENT
      }
    }
    if (props.kind === 'plugin') void probePlugin()
  }
)
</script>

<template>
  <el-dialog
    :model-value="modelValue"
    :title="title"
    width="380px"
    align-center
    append-to-body
    @update:model-value="close"
  >
    <el-form label-position="top" @submit.prevent="submit">
      <el-form-item v-if="hasAgentField" :label="t('files.scaffoldAgent')">
        <el-select v-model="agent" style="width: 100%">
          <el-option :label="t('files.mainAgent')" :value="MAIN_AGENT" />
          <el-option v-for="a in agents" :key="a" :label="a" :value="a" />
        </el-select>
      </el-form-item>
      <el-form-item>
        <div class="pick-row">
          <div class="pick-paths" :class="{ empty: !sourcePaths.length }">
            <template v-if="sourcePaths.length">{{ sourcePaths.join('\n') }}</template>
            <template v-else>{{ t('files.importNoSelection') }}</template>
          </div>
          <el-button class="pick-button" @click="pick">{{ pickLabel }}</el-button>
        </div>
        <el-alert
          v-if="validationError"
          class="hint"
          :title="validationError"
          type="error"
          show-icon
          :closable="false"
        />
        <el-alert
          v-if="skippedCount > 0"
          class="hint"
          :title="t('files.runtimeAssetsSkipped')"
          type="warning"
          :closable="false"
        />
        <el-alert
          v-if="pluginMissing"
          class="hint"
          :title="t('files.pluginNotInitialized')"
          type="error"
          :closable="false"
        />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="close">{{ t('files.cancel') }}</el-button>
      <el-button
        type="primary"
        :disabled="submitting || pluginMissing || !canImport"
        :loading="submitting"
        @click="submit"
      >
        {{ submitting ? t('files.importRunning') : t('files.importSelected') }}
      </el-button>
    </template>
    <input ref="dirInput" type="file" webkitdirectory multiple hidden @change="onDirChange" />
    <input
      ref="fileInput"
      type="file"
      accept=".json,application/json"
      hidden
      @change="onFileChange"
    />
  </el-dialog>
</template>

<style scoped>
.pick-row {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  width: 100%;
}
.pick-paths {
  flex: 1;
  min-width: 0;
  box-sizing: border-box;
  min-height: 32px;
  max-height: 96px;
  overflow-y: auto;
  /* 与相邻 el-button 的 32px 高度对齐：32 - 2(border) - 8(padding) = 22px，
     正好等于行高，单行文字垂直居中。 */
  padding: 4px 11px;
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
  background: var(--el-fill-color-blank);
  color: var(--el-text-color-regular);
  font-size: var(--el-font-size-base);
  line-height: 22px;
  white-space: pre-wrap;
  word-break: break-all;
}
.pick-paths.empty {
  color: var(--el-text-color-placeholder);
}
.pick-button {
  flex: none;
}
.hint {
  margin-top: 8px;
}
</style>
