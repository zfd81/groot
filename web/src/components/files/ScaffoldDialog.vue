<!-- 语义化创建对话框：名称输入；skill / mcp 额外提供「所属 Agent」选择，
     候选为 agents/ 下的一级目录，默认选中 groot。 -->
<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { filesApi } from '../../api/files'

type Kind = 'skill' | 'mcp' | 'agent'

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
// 上限随类型变化：skill / mcp 为 64，agent 另受 MaxChildAgentNameLen=31 约束（见 nameValid）。
const NAME_RE = /^[A-Za-z][A-Za-z0-9_-]{0,63}$/
// 与后端 memory.MaxChildAgentNameLen 一致：子 chat_id 为 VARCHAR(64)，固定部分占 33 字符，余量 31。
const MAX_AGENT_NAME_LEN = 31

const name = ref('')
// 默认 Agent 的名字，也是「所属 Agent」的默认选中项
const MAIN_AGENT = 'groot'
const agent = ref(MAIN_AGENT)
const agents = ref<string[]>([])
const submitting = ref(false)
const inputRef = ref<{ focus: () => void } | null>(null)

const hasAgentField = computed(() => props.kind !== 'agent') // Agent 目录不嵌套
// agent 名称除满足 NAME_RE 外，trim 后的字符数（码点）不得超过 31；skill / mcp 沿用 64 字符规则。
const nameTooLong = computed(
  () =>
    props.kind === 'agent' &&
    NAME_RE.test(name.value.trim()) &&
    Array.from(name.value.trim()).length > MAX_AGENT_NAME_LEN
)
const nameValid = computed(() => NAME_RE.test(name.value.trim()) && !nameTooLong.value)
// 仅在「格式合法、只是长度超限」时提示长度限制，与后端 ErrInvalid 的具体原因保持一致。
const nameError = computed(() => {
  if (!name.value) return ''
  if (nameTooLong.value) return t('files.nameTooLong')
  return nameValid.value ? '' : t('files.nameInvalid')
})

// agents/ 下的一级目录即候选 Agent。groot 固定作为首项单独渲染，这里把它从列表中去掉
// （比较不区分大小写）；列表读取失败时只剩 groot 一项。
async function loadAgents() {
  try {
    const resp = await filesApi.list('agents')
    agents.value = resp.entries
      .filter((e) => e.type === 'dir' && e.name.toLowerCase() !== MAIN_AGENT)
      .map((e) => e.name)
  } catch {
    agents.value = []
  }
}

watch(
  () => props.modelValue,
  async (open) => {
    if (!open) return
    name.value = ''
    agent.value = props.defaultAgent || MAIN_AGENT
    if (hasAgentField.value) await loadAgents()
    if (agent.value !== MAIN_AGENT && !agents.value.includes(agent.value)) agent.value = MAIN_AGENT
    await nextTick()
    inputRef.value?.focus()
  }
)

function close() {
  emit('update:modelValue', false)
}

async function submit() {
  if (!nameValid.value || submitting.value) return
  submitting.value = true
  try {
    const n = name.value.trim()
    // skill / mcp 始终带所属 Agent；kind=agent 不带（后端不接受），回传新建的 Agent 名
    const owner = hasAgentField.value ? agent.value : undefined
    const resp = await filesApi.scaffold(props.kind, n, owner)
    emit('created', resp.path, owner ?? n)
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
    </el-form>
    <template #footer>
      <el-button @click="close">{{ t('files.cancel') }}</el-button>
      <el-button type="primary" :disabled="!nameValid" :loading="submitting" @click="submit">
        {{ t('files.create') }}
      </el-button>
    </template>
  </el-dialog>
</template>
