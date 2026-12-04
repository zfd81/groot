// SSE chunk 摊平：把后端输出的 OpenAI `chat.completion.chunk` 转为前端消费的平铺 SseEvent。
// 本模块不得引入任何有副作用的依赖（便于独立类型检查与 Node 直接验证）。
// 格式见 docs/superpowers/specs/2026-10-20-openai-sse-format-design.md。

export interface SseToolCall {
  index?: number
  id: string
  type: string
  function: { name: string; arguments: string }
}

// 解析后的单条 SSE 事件：即 `choices[0].delta` 摊平后再合并顶层 `finish_reason`。
// 错误 chunk（`{"error":{...}}`）被映射为 `{ event: 'error', message, agent_name? }`。
// 用量 chunk（`choices` 为 []、顶层 `usage` 为对象）被映射为 `{ event: 'usage', usage }`。
// 每条事件都带上 chunk 顶层的会话标识：`session_id` 为项目扩展字段，`root_chat_id` 即顶层 `id`
// （本次顶层对话的 chat_id，也是整棵委派树的根）。
// 被委派执行产生的事件在 delta 中带 `agent_name`、`chat_id`、`parent_chat_id`，标明事件来自
// 哪一次执行；顶层执行的事件三者都不带。委派可多层嵌套并行，归属一律按 `chat_id` 判定。
export interface SseEvent {
  role?: string
  content?: string
  reasoning_content?: string
  tool_calls?: SseToolCall[]
  tool_call_id?: string
  tool_name?: string
  finish_reason?: string
  event?: string
  message?: string
  error?: boolean
  agent_name?: string
  // 普通 chunk 的 usage 为 null，仅 usage chunk 携带对象
  usage?: { prompt_tokens: number; completion_tokens: number; total_tokens: number } | null
  session_id?: string
  root_chat_id?: string
  // chunk 顶层 model：顶层事件为顶层执行者实际使用的模型，
  // 被委派执行的事件为其自身模型（消费方只采纳无 chat_id 的事件）。
  model?: string
  // 仅被委派执行的事件携带（取自 delta）：该次执行的 chat_id 与发起方的 chat_id
  chat_id?: string
  parent_chat_id?: string
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null
}

// 将一条已 JSON.parse 的 chunk 摊平为 SseEvent：
// - `error` 为对象 → `{ event: 'error', message, agent_name? }`
// - `choices[0]` 存在 → `{ ...delta, finish_reason? }`
// - `choices` 为空数组且 `usage` 为对象 → `{ event: 'usage', usage }`
// - 其他（含非对象输入）→ null，调用方应忽略
// 所有可识别的事件都带上顶层元信息：`session_id` 原样透出，`root_chat_id` 取顶层 `id`，`model` 取顶层 `model`（被委派执行事件为其自身模型）。
// `chat_id` / `parent_chat_id` 只从 delta 读取，顶层 `id` 不会写入 `chat_id`。
export function flattenChunk(raw: unknown): SseEvent | null {
  if (!isRecord(raw)) return null

  const meta: Pick<SseEvent, 'session_id' | 'root_chat_id' | 'model'> = {}
  if (typeof raw.session_id === 'string') meta.session_id = raw.session_id
  if (typeof raw.id === 'string') meta.root_chat_id = raw.id
  if (typeof raw.model === 'string') meta.model = raw.model

  const err = raw.error
  if (isRecord(err)) {
    const ev: SseEvent = {
      event: 'error',
      message: typeof err.message === 'string' ? err.message : '',
      ...meta,
    }
    if (typeof err.agent_name === 'string') ev.agent_name = err.agent_name
    return ev
  }

  const choices = raw.choices
  if (!Array.isArray(choices)) return null
  if (choices.length === 0) {
    const usage = raw.usage
    if (isRecord(usage)) {
      return { event: 'usage', usage: usage as SseEvent['usage'], ...meta }
    }
    return null
  }
  const first: unknown = choices[0]
  if (!isRecord(first)) return null

  const delta = isRecord(first.delta) ? (first.delta as SseEvent) : {}
  const finish = first.finish_reason
  return {
    ...delta,
    ...(finish != null ? { finish_reason: String(finish) } : {}),
    ...meta,
  }
}
