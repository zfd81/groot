// 后端 API 响应类型定义，字段名对齐 groot 服务实际返回。

// 统一错误信封：全部非 2xx 响应的 body 形如
// {"error":{"message","type","param","code"}}；param 与 code 无值时序列化为 null。
export interface ApiErrorBody {
  error: {
    message: string
    type: string
    param: string | null
    code: string | null
  }
}

// OpenAI 内容片段：user 消息的 content 数组元素。
export type ChatContentPart =
  | { type: 'text'; text: string }
  | { type: 'image_url'; image_url: { url: string } }
  | { type: 'input_audio'; input_audio: { data: string; format: string } }
  | { type: 'file'; file: { filename: string; file_data: string } }


export interface SessionSummary {
  session_id: string
  created_at: string
  round_count: number
  last_active_at: string
  // 会话标题：创建时取首轮指令截取，可通过 PATCH /sess/{sid} 重命名；为空时前端以 session_id 前 8 位兜底
  title?: string
  path: string
}

export interface SessionHistoryResp {
  status: string
  total: number
  limit: number
  offset: number
  sessions: SessionSummary[]
}

export interface HistoryMessage {
  round: number
  chat_id: string
  timestamp: string
  instruction: string
  result: string
  status: string
  duration: number
  // 毫秒级耗时与 token 用量；旧版后端可能缺失
  duration_ms?: number
  prompt_tokens?: number
  completion_tokens?: number
  total_tokens?: number
  steps_count: number
  agent_name: string
  parent_chat_id: string
  // 本轮实际使用的顶层模型名；旧版后端可能缺失
  model?: string
  error: { code: string; message: string } | null
}

export interface SessionDetailResp {
  status: string
  session_id: string
  session: Record<string, unknown>
  history: {
    session_id: string
    created_at: string
    messages: HistoryMessage[]
  }
}

export interface ChatStep {
  step_id: string
  type: string
  name: string
  start_time: string
  end_time: string
  status: string
  nesting_level: number
  error: string
}

export interface ChatRecord {
  chat_id: string
  session_id: string
  round: number
  prompt: string
  timestamp: string
  started_at: string
  ended_at: string
  instruction: string
  result: string
  status: string
  duration: string
  duration_ms: number
  caller: string
  steps: ChatStep[]
  agent_name: string
  parent_chat_id: string
  model: string
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  error: { code: string; message: string } | null
}

// 模型默认类型：对话 / ASR / 视觉 / TTS
export type DefaultType = 'chat' | 'asr' | 'vision' | 'tts'

// 各默认类型当前持有者的模型名，未设置时为空串
export interface DefaultModels {
  chat: string
  asr: string
  vision: string
  tts: string
}

export interface ModelInfo {
  name: string
  model: string
  base_url: string
  api_key: string // 脱敏后的展示值
  max_completion_tokens: number
  max_context_tokens: number
  temperature: number
  top_p: number
  frequency_penalty: number
  presence_penalty: number
  seed: number
  stop: string[]
  thinking: boolean
  default_types: DefaultType[] // 持有的默认类型，按 chat、asr、vision、tts 排列
  enabled: boolean
}

// 创建/更新模型的请求体（api_key 为空表示更新时保持原值）
export interface ModelForm {
  name: string
  model: string
  base_url: string
  api_key: string
  max_completion_tokens: number
  max_context_tokens: number
  temperature: number
  top_p: number
  frequency_penalty: number
  presence_penalty: number
  seed: number
  stop: string[]
  thinking: boolean
  enabled: boolean
}

export interface ModelTestResp {
  status: string // healthy | unhealthy
  message: string
}

export interface ModelsResp {
  models: ModelInfo[]
  defaults: DefaultModels
  total: number
}

export interface HealthResp {
  status: string
  version: string
  uptime: string
  checks: {
    llm: { status: string; info: { model: string; error: string } }
    mcp_servers: {
      status: string
      info: Array<{
        name: string
        type: string
        description: string
        isActive: boolean
        tools_count: number
        error: string
      }>
    }
    skills: { status: string; info: { count: number } }
    memory: Record<string, unknown>
    // 运行环境信息（设置-通用面板展示）；旧版后端可能缺失
    environment?: {
      status: string
      info: { home_dir: string; database: string; log_dir: string; pid?: string; process_mode?: string }
    }
  }
}

export interface MeResp {
  authenticated: boolean
  auth_required: boolean
  needs_setup: boolean
  username?: string
}

export interface SkillInfo {
  name: string
  description: string
}

export interface SkillsResp {
  skills: SkillInfo[]
  total: number
}

export interface ToolInfo {
  name: string
  description: string
}

export interface ToolsGroup {
  // MCP 定义中的 type / description；合成分组（_builtin）无这两个字段
  type?: string
  description?: string
  tools: ToolInfo[]
  total: number
}

// /tools 返回 { groupName: {tools, total} }
export type ToolsResp = Record<string, ToolsGroup>

export interface AgentInfo {
  name: string
  description: string
  model: string
  skills: SkillInfo[]
  // 可委派的 Agent 名单：后端已解析，[] 表示不委派
  agents: string[]
}

export interface AgentsResp {
  agents: AgentInfo[]
}

// /web/agents/:name/definition 返回 Agent 定义文件原文
export interface AgentDefinitionResp {
  name: string
  file: string
  content: string
}

// API Key 管理（/web/apikeys）
export interface ApiKeyInfo {
  id: string
  name: string
  tenant_id: string
  permissions: string[]
  expires_at: number
  created_at: number
  expired: boolean
}

export interface ApiKeysResp {
  keys: ApiKeyInfo[]
  total: number
}

export interface ApiKeyCreateResp extends ApiKeyInfo {
  token: string
}

export interface ApiKeyTokenResp {
  token: string
}

// 集群成员（/web/cluster）：address 为 IP:PORT，时间字段为毫秒时间戳
export interface ClusterMemberInfo {
  reg_id: string
  role: string
  address: string
  pid: number
  heartbeat_at: number
  created_at: number
}

export interface ClusterResp {
  members: ClusterMemberInfo[]
  // 处理本次请求的实例的 reg_id；未注册集群时为空串
  self: string
}

export type MonitoringStatus = 'fresh' | 'unavailable'

export interface MonitoringHostMetrics {
  status: MonitoringStatus
  sampled_at: number
  cpu_usage_percent: number | null
  cpu_cores: number | null
  memory_total_bytes: number | null
  memory_used_bytes: number | null
  memory_usage_percent: number | null
  reporter_reg_id: string
}

export interface MonitoringInstanceMetrics {
  status: MonitoringStatus
  sampled_at: number
  process_rss_bytes: number | null
  memory_percent: number | null
  // 处理中对话数；查询失败或计数未知时为 null
  active_chats: number | null
  // 已结束对话数（含成功、失败、取消）；查询失败或计数未知时为 null
  completed_chats: number | null
}

export interface MonitoringInstance {
  reg_id: string
  host_id: string
  address: string
  role: string
  pid: number
  current: boolean
  metrics: MonitoringInstanceMetrics
}

export interface MonitoringHost {
  host_id: string
  hostname: string
  current: boolean
  instance_count: number
  metrics: MonitoringHostMetrics
  instances: MonitoringInstance[]
}

export interface MonitoringOverview {
  self: string
  server_time: number
  hosts: MonitoringHost[]
}

// POST /web/cluster/:reg_id/restart 的 202 响应
export interface RestartResp {
  status: 'accepted'
  reg_id: string
  // 被重启的就是当前为浏览器服务的实例：需等待恢复并重新登录
  self: boolean
}

// 会话搜索（/sess/search）：轮次级命中结果
export interface SearchResultItem {
  session_id: string
  chat_id: string
  round: number
  title: string
  snippet: string
  matched_field: 'instruction' | 'result'
  timestamp: number // 轮次开始时间（毫秒）
}

export interface SearchResp {
  status: string
  results: SearchResultItem[]
}

// 会话日志条目（GET /web/logs/:sid）
export interface SessionLogEntry {
  timestamp: string
  level: string
  message: string
  caller: string
  fields?: Record<string, unknown>
}

export interface SessionLogsResp {
  status: string
  session_id: string
  count: number
  truncated: boolean
  logs: SessionLogEntry[]
}

// 文件面板（/web/files/*）
export interface FileEntry {
  name: string
  type: 'dir' | 'file'
  size: number
  mtime: number // 毫秒时间戳
  readonly: boolean
}

export interface FileListResp {
  status: string
  path: string
  home: string
  entries: FileEntry[]
}

export interface FileContentResp {
  status: string
  path: string
  readonly: boolean
  binary: boolean
  content: string
}

export interface FileScaffoldResp {
  status: string
  path: string
}

export interface FileImportResp {
  status: string
  path: string
}

// 配置同步（/web/sync/*）
export type SyncEntryStatus = 'A' | 'M' | 'D'

export interface SyncDiffEntry {
  path: string
  status: SyncEntryStatus
  remoteDeleted: boolean
  needsRestart: boolean
  remoteUpdatedAt?: number // 毫秒时间戳；远端无记录时后端省略该字段
}

export interface SyncDiffResp {
  status: string
  inSync: boolean
  needsRestart: boolean
  entries: SyncDiffEntry[]
}
