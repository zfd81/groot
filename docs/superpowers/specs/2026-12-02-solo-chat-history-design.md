# 直接子 Agent 对话历史设计

| 属性 | 内容 |
|------|------|
| 日期 | 2026-12-02 |
| 状态 | approved（已确认共享上下文与新增 `parent_chat_id`） |

## 一、功能设计

### 1.1 功能概述

会话历史按用户直接发起的请求组织。通过 `/chat/completions` 调用主 Agent 或直接指定子 Agent（Solo）都产生顶层对话：占用独立会话轮次、展示成功问答、参与同一会话的后续模型上下文。

主 Agent 通过 `call_agent` 发起的内部委派是顶层对话的一步执行过程，不额外占用会话轮次，不直接混入普通问答历史或模型上下文。它的独立输入输出、执行步骤、模型与用量仍完整保存，可按明确 `chat_id` 查询。

同一 Session 内的用户直接问答共享给后续请求，不因切换主 Agent 与 Solo 而切断上下文。

### 1.2 能力清单

- 直接 Solo 正常推进 `memory_sessions.round`，显示在 `GET /sess/{sid}` 历史中。
- 主 Agent 与 Solo 共享后续模型上下文；会话搜索包含两者的直接问答。
- 内部委派仍然是独立记录，可经 `GET /chat/{sid}/{cid}` 获取。
- `GET /chat/{sid}` 返回最近顶层对话详情，不被内部委派抢占。
- `parent_chat_id` 直接标识内部记录归属，不靠 Agent 名或 ID 形状猜。
- SQLite/MySQL/PostgreSQL 的既有数据库支持幂等补列与旧内部记录回填，不要求删除数据库。

### 1.3 设计细节

#### 1.3.1 调用语义与保存接口

`agent_name` 仅表示执行者，不表示记录归属：

| 调用方式 | `agent_name` | `parent_chat_id` | 轮次规则 |
|----------|--------------|------------------|----------|
| 主 Agent 顶层请求 | 空字符串 | 空字符串 | 递增 |
| 直接 Solo | 子 Agent 名 | 空字符串 | 递增 |
| 主 Agent 内部 `call_agent` | 子 Agent 名 | 原始父 chat ID | 沿用父轮次 |

`MemoryRepo.SaveChat` 用于顶层保存，`SaveChildChatRecord` 用于内部保存；两者共用事务插入实现。`Manager` 同样分别公开两种保存入口，Executor 只保存顶层记录，CallAgentTool 只保存内部记录。

#### 1.3.2 数据库字段

`memory_chats.parent_chat_id` 使用 `VARCHAR(128) NOT NULL DEFAULT ''`，三方言保持一致。

- 顶层记录写空字符串。
- 内部记录写原始父 chat ID，与不同时长的普通 ID、定时任务 ID、通知任务 ID 均兼容。
- 内部记录的 `chat_id` 继续沿用现有 `GenerateChildChatID`，不改变生成器与 64 字符 ID 上限。
- `ChatRecord`、`chatRow`、`chatSelectCols` 和持久化读写同步增加 `parent_chat_id`。
- `HistoryMessage` 及历史接口返回 `parent_chat_id`，供未来展开内部执行过程使用。

#### 1.3.3 聚合读取

普通历史、最近详情和搜索共享“顶层已完成记录”条件：

```sql
status = 'completed' AND parent_chat_id = ''
```

`GET /sess/{sid}` 与上下文读取按 `started_at ASC, chat_id ASC` 返回实际发生顺序，不受旧数据中重复 round 的干扰。

`GET /chat/{sid}` 在 SQL 内按 `started_at DESC, chat_id DESC LIMIT 1` 取得最新一条，不再加载整个历史后取切片。明确 `chat_id` 的 `GET /chat/{sid}/{cid}` 不限制记录类型，可继续读取内部委派详情。

前端继续从 `/sess/{sid}` 构造消息，不在本地拼接或筛选内部任务。

#### 1.3.4 幂等升级与旧数据

建表后执行一个专门、可重复运行的 `memory_chats.parent_chat_id` 补列步骤：SQLite 查 `PRAGMA table_info(memory_chats)`，MySQL/PostgreSQL 查 `information_schema.columns` 的当前数据库/表；字段不存在时执行三方言的 `ALTER TABLE ADD COLUMN`，已存在则跳过。新表的 DDL 已带字段，所以不会重复添加。该步骤失败将走已有 `db migrate` 启动错误路径，不允许服务在错误假设下继续运行。

旧内部记录的 `parent_chat_id` 初始为空。补列后执行一次回填：
1. 按原父 ID 前缀与同 session 的真实父记录匹配，恢复原父 ID；
2. 对旧式 `p{16 hex}_...` 记录，计算已有父 chat ID 的相同 SHA-256 摘要，真实匹配后恢复原始父 ID；
3. 对前一步已经写入的记录不覆盖，后续启动不再更新；
4. 不对无真实父记录的记录保留假关联，不根据 Agent 名或轮次推断顶层记录是内部记录。

升级不删除记录、不修改表其他列，也不自动重排既有 Solo 的 round。

#### 1.3.5 范围与非目标

- 不实现内部委派的完整历史过程回放。
- 不改变 Agent 下拉框行为，不因 Agent 切换新建会话。
- 普通历史仍只返回成功记录；不在此迭代扩大失败/取消的展示规则。
- 不改变直接 Solo 与主 Agent 的系统提示、工具配置或模型选择。

### 1.4 已考虑方案

**方案 A：显式 `parent_chat_id` 和目标补列（采用）。** 真实关系随写入保存，读写直观，长 ID 也可靠；代价是增加一个字段与专门迁移。

**方案 B：仅依赖 chat ID 前缀。** 无须新字段，但长父 ID 被压缩，独立顶层 ID 也不能排除伪造子 ID 形状，不能保证远端数据不误分类，不采用。

**方案 C：直接删除 `agent_name=''`。** 内部委派会全部混入历史和上下文，不符合会话语义，不采用。

## 二、迭代说明

### 2.1 与上一版差异

- 调整：顶层/内部记录不再由 `agent_name != ''` 推断。
- 新增：`parent_chat_id` 原始父 ID 字段与专门、幂等补列；这是对本项目此前“只建表、不自动改表”约束的经用户确认的定向调整，不恢复通用结构迁移机制。
- 新增：旧内部记录通过真实父 ID 与已存在父记录的 SHA-256 代表匹配回填。
- 修复：直接 Solo 的历史可见、轮次递增、上下文与搜索。
- 保持：内部委派沿用父轮次、独立记录和明确 chat ID 详情。
- 文档：同步建表说明、多 Agent 历史语义、接口字段与测试用例汇总。
