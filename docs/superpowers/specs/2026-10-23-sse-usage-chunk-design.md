# SSE 流 token usage 输出设计文档

## 一、功能设计

### 1.1 功能概述

`POST /chat/completions` 的 SSE 流在结束前输出一条 token 用量事件，形状与 OpenAI Chat Completions 流式接口在 `stream_options.include_usage` 开启时的最后一个 chunk 完全一致：`choices` 为空数组，顶层 `usage` 携带本次对话的 `prompt_tokens`、`completion_tokens`、`total_tokens`。该事件无需客户端通过参数开启，每次对话都会输出；请求中即使携带 `stream_options`，也不改变行为。任何按 OpenAI 规范实现的客户端（官方 SDK、LangChain、LiteLLM 等）无需修改即可从 `chunk.usage` 读到用量。

usage 的口径是**整棵执行树的累加**：顶层执行者的多轮 ReAct 调用，加上本轮中全部被委派执行（含多层嵌套）内部的模型调用。这与数据库中按执行分账的 `memory_chats` 记录互补：数据库记录回答"每次执行各用了多少"，SSE usage 回答"这一次请求总共用了多少"。

### 1.2 能力清单

1. 流式普通 chunk（thinking / message / tool_calls / finish / tool_result）顶层带 `"usage": null`，与 OpenAI 开启 include_usage 后的 wire 形状一致。
2. 对话正常完成或被取消（`/chat/stop`）时，在 `data: [DONE]` 之前输出一条 usage chunk：

   ```json
   data: {"id":"chat_abc","object":"chat.completion.chunk","created":1760947200,"model":"qwen-max","choices":[],"usage":{"prompt_tokens":120,"completion_tokens":45,"total_tokens":165}}

   data: [DONE]
   ```

   其 `id`、`object`、`created` 与本流其他 chunk 相同，`model` 为主模型名。
3. usage 为整棵执行树全部节点（顶层 + 全部被委派执行）的累加；`total_tokens = prompt_tokens + completion_tokens`。
4. 本轮一个 token 都未统计到（上游未返回 usage、或模型创建失败后无调用）时，不输出 usage chunk，直接 `[DONE]`，避免发出全零数据污染客户端统计。
5. 致命错误路径下，只要已消耗 token，仍在 `error` 事件之后、`[DONE]` 之前输出 usage chunk。
6. 每次执行的 token 按执行 ID 记入执行树节点：引擎事件循环以事件的 `AgentName`（即 `chat_id`）定位节点，被委派执行的用量不会记到发起方。
7. 每条 `memory_chats` 记录只写入该次执行自身的 token 与 model；顶层记录的 token 不含被委派执行。整棵树合计只用于 SSE usage 与执行树查询接口，不改写单条记录。
8. 执行树是请求级对象，生命周期与顶层请求相同，不存在跨轮残留；被委派执行在登记节点后即建立归属，无需额外的登记表。

### 1.3 设计细节

#### 1.3.1 SSE 输出（`internal/agent/sse.go`）

`chatChunk` 增加字段：

```go
type chatChunk struct {
	ID      string        `json:"id"`
	Object  string        `json:"object"`
	Created int64         `json:"created"`
	Model   string        `json:"model"`
	Choices []chunkChoice `json:"choices"`
	Usage   *chunkUsage   `json:"usage"` // 普通 chunk 为 nil → 序列化为 null
}

type chunkUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}
```

`Choices` 在 usage chunk 中必须序列化为 `[]` 而非 `null`，因此 `WriteUsage` 构造时使用 `[]chunkChoice{}`（非 nil 空切片）。

新增方法：

```go
// WriteUsage 写出 usage chunk：choices 为空数组，顶层 usage 为本轮累计用量，model 为主模型名。
func (s *SSEWriter) WriteUsage(u TokenUsage) error
```

`WriteError` 不受影响（无 `choices`、无 `usage`）。

#### 1.3.2 进度回调（`internal/agent/engine.go`）

`ProgressCallback` 增加 `WriteUsage func(usage TokenUsage) error`。Executor 把它绑定到 `sse.WriteUsage`，不做 ctx 检查（与 `WriteFinish`/`WriteDone` 同类，收尾事件尽力写出）。

#### 1.3.3 执行树与 token 归属（`internal/agent/execution_tree.go`）

每次顶层请求持有一棵内存中的执行树，节点按 `chat_id` 索引：

```go
type TokenUsage struct {
    Prompt     int
    Completion int
    Total      int // 恒为 Prompt + Completion
}

// AddUsage 累加节点 token 用量；节点已有终态时仍然计入。
func (t *ExecutionTree) AddUsage(chatID string, prompt, completion int)

// TotalUsage 返回整棵树全部节点的 token 合计。
func (t *ExecutionTree) TotalUsage() TokenUsage
```

- 顶层执行者在 Executor 中登记根节点；`call_agent` 在发起委派时登记子节点，`chat_id` 由 `memory.GenerateChatID()` 生成。
- 装配时把 `ExecutionID` 作为 eino Agent 名，事件的 `AgentName` 即产生它的执行的 `chat_id`。引擎事件循环据此把 `ResponseMeta.Usage` 累加到对应节点，同名 Agent 并行执行也不会混淆。
- 引擎退出前调用 `TotalUsage()` 作为 usage chunk 的数值；单条 `ChatRecord` 的分账字段取各自节点的值，由落库函数写入。

#### 1.3.4 引擎收尾（`internal/agent/engine.go`、`executor.go`）

| 路径 | 行为 |
|------|------|
| 正常完成 | `Engine.Run` 退出前取 `tree.TotalUsage()`；`total.Total > 0` 时 `cb.WriteUsage(total)`；然后 `cb.WriteDone()` |
| 取消（ctx 取消或 agentCancelled） | 同上；取消前已消耗的 token 同样上报 |
| 致命错误 `return nil, err`（模型查找、ChatModel 创建、Agent 创建、LLM 连接失败） | `Engine.Run` 返回错误；Executor 写出 `error` 事件后，若已消耗 token 则用 `tree.TotalUsage()` 下发 usage，再写 `[DONE]` |

`RunResult.Tokens` 语义为顶层执行者的 token 用量，不包含被委派执行；usage chunk 则是整棵树的合计。

#### 1.3.5 落库与查询

- 顶层执行结束后，Executor 把整棵执行树交给 `SaveChatTree`，每个节点一条 `memory_chats` 记录，token、model 与 steps 均按节点写入。
- `GET /chat/{sid}/{cid}/executions` 返回整棵树及其 `usage`（SQL 求和）；usage chunk 与该接口的合计一致。

#### 1.3.6 文档与示例

- `README.md` 的 `/chat/completions` SSE 格式章节：
  - 外层字段表含 `usage` 行（普通 chunk 为 `null`，usage chunk 为对象）；`choices` 行说明"普通事件恒为单元素数组；usage 事件为空数组 `[]`"。
  - 事件类型表含 `usage` 事件（`choices` 为 `[]`，顶层 `usage`，位于 `[DONE]` 前，一次对话最多一条）。
  - 客户端解析伪代码含 `choices` 为空时读取 `usage` 的分支。
  - 各示例流末尾均带 usage chunk。
- `examples/python/groot_client.py`、`examples/java/.../GrootClient.java`、`web/src/api/sseChunk.ts` 的 `flattenChunk`：`choices` 为空且顶层含 `usage` 对象时，返回 `{"event": "usage", "usage": {...}}`（Java/TS 同形），事件分类器识别为 `usage`。`choices` 为空且 `usage` 为 null 时维持原样返回 / 忽略的处理，不会崩溃。
- `tests/python/conftest.py` 的 `SSEClient.flatten_chunk` / `_infer_event_type` 增加 `usage` 事件识别；`tests/python/test_sse_events.py` 中"最后一个事件是 finish"的断言调整为"最后一个事件是 usage，其前一个是 finish"。系统测试代码随格式同步修改，运行仍由用户自行决定。
- `tests/TEST_CASES.md` 追加 usage 事件相关用例点。

### 1.4 不做的事

- 不支持 `stream_options.include_usage=false` 关闭 usage 输出。
- 不输出 `prompt_tokens_details` / `completion_tokens_details`：本版按设计只输出 OpenAI 的三个基础字段（eino 的 `schema.TokenUsage` 携带 `PromptTokenDetails.CachedTokens` 与 `CompletionTokensDetails.ReasoningTokens`，后续版本可按需补充）。
- 不改变数据库表结构与 ChatRecord 字段。
- 不做租户级配额限制；配额统计仍基于 `memory_chats` 的分账记录。

## 二、迭代说明

### 2.1 与上一版差异

- 新增：SSE 流在 `[DONE]` 前输出 OpenAI 规范形状的 usage chunk（`choices: []` + 顶层 `usage`），默认开启，无需参数。
- 新增：所有普通 chunk 顶层带 `"usage": null`。
- 新增：`SSEWriter.WriteUsage`、`ProgressCallback.WriteUsage`。
- 调整：`Engine.resolveChatIDForAgent` 优先通过登记表解析子 chatID，修复生产路径上子 Agent token 无法归属（始终记为 0）的问题。
- 调整：`CallAgentTool` 结束时由 `PopAndDelete` 改为 `PopChild`，子聚合在删除的同时归还到本轮合计；引擎 `Run` 入口开启轮次，四处致命错误返回路径也执行 `PopRound` 清理，消除原先该路径的主聚合残留。
- 移除：`Engine.popMainAggregateTokens`。
- 调整：`PopChild` 不再注销 `children[agentName]` 登记，改为把 childChatID 追加到 `roundState.retiredIDs`；`PopRound` 扫描 `children` 与 `retiredIDs` 的并集。原因：子 Agent 最后一个 usage chunk 的 `accumulateUsage` 与 `CallAgentTool` 的 `PopChild` 存在竞争，原先 `PopChild` 删除登记后迟到的累加解析不到 chatID 而被丢弃，单次 LLM 调用的子 Agent 会丢失全部 token。
- 调整：引擎事件循环流式/非流式分支中 `accumulateUsage` 移到 `WriteFinish` 之前，减少子 ChatRecord 丢失末尾 usage chunk 的概率。
- 调整：`PopAndDelete` 不再有生产调用者，保留供测试直接清理单 chatID。
- 调整：`tests/python/test_api_endpoints.py`（TC-001）、`test_sse_flow.py`（TC-Flow-003、TC-Debug-001）、`test_real_llm.py`（TC-REAL-017）的末尾事件断言由 finish 改为 usage（TC-Debug-001 为 usage 或 error）。
- 调整：README `/chat` SSE 章节、三个示例客户端与 `web/src/api/sseChunk.ts` 的 chunk 摊平逻辑、`tests/python/conftest.py` 与 `test_sse_events.py` 的事件识别与末尾断言、`tests/TEST_CASES.md`。
- 原因：客户端需要在流内直接拿到本次请求的 token 用量，且格式须与 OpenAI 一致，不自创规范。

### 2.2 统一 Agent 机制（2026-12-03）

详见 [统一 Agent 机制设计文档](2026-12-03-unified-agent-design.md)。

- **调整**：token 归属由 `TokenAccumulators` 的「主 chatID + Agent 名」登记表改为执行树按 `chat_id` 归属；`OpenRound` / `RegisterChild` / `ChildFor` / `PopChild` / `PopRound` 与 `token_accumulators.go` 已移除。
- **调整**：usage 口径由「主 Agent + 其子 Agent」调整为整棵执行树（含多层委派）；单条 `ChatRecord` 只记该次执行的用量。
- **调整**：对话入口为 `POST /chat/completions`；usage chunk 形状不变。
