<!-- 语义化创建对话框：名称输入；skill / mcp 额外提供「所属 Agent」选择，
     候选为 agents/ 下的一级目录，默认选中 groot。Plugin 不归属 Agent，
     要求 plugins/ 目录已初始化（groot plugins init）。 -->
<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { filesApi } from '../../api/files'
import { ApiError } from '../../api/client'
import { MAIN_AGENT, loadAgentNames } from './agentOptions'

type Kind = 'skill' | 'mcp' | 'agent' | 'plugin'

const props = defineProps<{
  modelValue: boolean
  kind: Kind
  title: string
  defaultAgent?: string // 打开时预选的 Agent（如当前浏览位置位于某个 Agent 内）
}>()
const emit = defineEmits<{
  (e: 'update:modelValue', v: boolean): void
  (e: 'created', path: string, agent: string): void
}>()

const { t } = useI18n()

// 与后端 scaffoldNameRe 一致：字母开头（不能以数字开头），之后仅字母、数字、下划线、连字符，≤64 字符。
// 上限随类型变化：skill / mcp 为 64，agent 另受 MaxAgentNameLen=31 约束（见 nameValid）。
const NAME_RE = /^[A-Za-z][A-Za-z0-9_-]{0,63}$/
// 与后端 plugin.ValidPluginName 一致：小写字母或数字开头，之后仅小写字母、数字、下划线、连字符。
const PLUGIN_NAME_RE = /^[a-z0-9][a-z0-9_-]*$/
// SDK 保留名称，不能作为插件目录名。
const RESERVED_PLUGIN_NAME = 'healthz'
// 与后端 memory.MaxAgentNameLen 一致。
const MAX_AGENT_NAME_LEN = 31

const name = ref('')
const agent = ref(MAIN_AGENT)
const agents = ref<string[]>([])
const submitting = ref(false)
// plugins/ 目录不存在（404）时为 true：提示先运行 groot plugins init，并禁用创建。
const pluginMissing = ref(false)
const inputRef = ref<{ focus: () => void } | null>(null)

// Agent 目录不嵌套；Plugin 直接落到 plugins/ 下，也不归属 Agent。
const hasAgentField = computed(() => props.kind !== 'agent' && props.kind !== 'plugin')
// agent 名称除满足 NAME_RE 外，trim 后的字符数（码点）不得超过 31；skill / mcp 沿用 64 字符规则。
const nameTooLong = computed(
  () =>
    props.kind === 'agent' &&
    NAME_RE.test(name.value.trim()) &&
    Array.from(name.value.trim()).length > MAX_AGENT_NAME_LEN
)
const nameValid = computed(() => {
  const n = name.value.trim()
  if (props.kind === 'plugin') return PLUGIN_NAME_RE.test(n) && n !== RESERVED_PLUGIN_NAME
  return NAME_RE.test(n) && !nameTooLong.value
})
// Plugin 统一使用插件名规则文案（格式非法与保留名共用）；其余类型仅在
// 「格式合法、只是长度超限」时提示长度限制，与后端 ErrInvalid 的具体原因保持一致。
const nameError = computed(() => {
  if (!name.value) return ''
  if (props.kind === 'plugin') {
    return nameValid.value ? '' : t('files.importPluginNameInvalid')
  }
  if (nameTooLong.value) return t('files.nameTooLong')
  return nameValid.value ? '' : t('files.nameInvalid')
})

// 失效进行中的探测结果，避免关闭或切换类型后旧响应回写状态。
let probeSeq = 0

async function probePlugin() {
  const seq = ++probeSeq
  pluginMissing.value = false
  try {
    await filesApi.list('plugins')
  } catch (e) {
    if (seq !== probeSeq) return
    // 只有 404（目录不存在）说明插件功能未初始化；其他错误交由创建时的服务端校验处理。
    if (e instanceof ApiError && e.status === 404) pluginMissing.value = true
  }
}

watch(
  [() => props.modelValue, () => props.kind],
  async ([open]) => {
    probeSeq++
    pluginMissing.value = false
    name.value = ''
    if (!open) return
    agent.value = props.defaultAgent || MAIN_AGENT
    if (hasAgentField.value) {
      agents.value = await loadAgentNames()
      if (agent.value !== MAIN_AGENT && !agents.value.includes(agent.value)) {
        agent.value = MAIN_AGENT
      }
    } else {
      agents.value = []
    }
    if (props.kind === 'plugin') void probePlugin()
    await nextTick()
    inputRef.value?.focus()
  }
)

function close() {
  emit('update:modelValue', false)
}

async function submit() {
  if (!nameValid.value || submitting.value || pluginMissing.value) return
  submitting.value = true
  try {
    const n = name.value.trim()
    // skill / mcp 始终带所属 Agent；agent / plugin 不带（后端不接受），
    // 回调的第二参数对 agent 是新建的 Agent 名，对 plugin 为空。
    const owner = hasAgentField.value ? agent.value : undefined
    const resp = await filesApi.scaffold(props.kind, n, owner)
    const createdAgent = props.kind === 'plugin' ? '' : (owner ?? n)
    emit('created', resp.path, createdAgent)
    close()
  } catch (e: any) {
    ElMessage.error(e?.message || t('files.opFailed'))
  } finally {
    submitting.value = false
  }
}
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
      <el-form-item :label="t('files.namePrompt')" :error="nameError">
        <el-input ref="inputRef" v-model="name" @keyup.enter="submit" />
      </el-form-item>
      <el-alert
        v-if="pluginMissing"
        class="hint"
        :title="t('files.pluginNotInitialized')"
        type="error"
        show-icon
        :closable="false"
      />
    </el-form>
    <template #footer>
      <el-button @click="close">{{ t('files.cancel') }}</el-button>
      <el-button
        type="primary"
        :disabled="!nameValid || pluginMissing"
        :loading="submitting"
        @click="submit"
      >
        {{ t('files.create') }}
      </el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.hint {
  margin-top: 4px;
}
</style>
