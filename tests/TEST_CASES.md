# Groot 测试用例汇总

> 本文档记录项目所有测试用例点，便于整体测试和回归验证。

---

## 一、单元测试（Go）

位于 `internal/` 各包目录下的 `*_test.go` 文件。

### 1.1 集群管理测试

位于 `internal/cluster/` 目录。成员注册已入库：多实例共享数据库中的
`cluster_members` 表（reg_id/role/host/port/pid/heartbeat_at），不再使用注册文件。

**选举逻辑** (`election_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestDetermineRole_NoAliveMembers | 无存活成员时成为 leader |
| TestDetermineRole_SelfIsSmallest | 注册编号最小 → leader |
| TestDetermineRole_SelfIsNotSmallest | 注册编号非最小 → follower |
| TestDetermineRole_StaleMembersExcluded | 超时成员被排除后，自身最小 → leader |
| TestDetermineRole_AllStale | 全部超时 → leader |
| TestDetermineRole_SelfStaleOthersAlive | 自身超时但其他存活 → 存活最小者选为 leader |

**成员存储** (`internal/repo/memberdb/member_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestRegisterAndGet | 注册成员后往返查询一致 |
| TestRegister_Idempotent | 重复注册幂等 |
| TestHeartbeat_NotFound | 心跳更新不存在的成员报错 |
| TestUpdateRole | 角色变更（leader/follower）持久化 |
| TestRemoveExpired | 清理超时成员记录 |
| TestListAll | 列出全部成员 |

**Cluster 集成** (`cluster_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestCluster_SingleInstance_BecomesLeader | 单实例加入成为 leader |
| TestCluster_TwoInstances_OneLeaderOneFollower | 双实例恰好一 leader 一 follower |
| TestCluster_Leave_RemovesRecord | 优雅退出删除注册记录 |
| TestCluster_Callbacks_OnBecomeLeader | 成为 leader 时触发回调 |
| TestCluster_Callbacks_OnLoseLeader | 注册记录丢失时触发失去 leader 回调 |
| TestCluster_FollowerPromotion_AfterLeaderLeaves | Leader 退出后 follower 提升 |
| TestCluster_MultipleInstances_SingleLeader | 多实例共享数据库，恰好 1 个 leader |
| TestCluster_Heartbeat_RecordLost_Reregisters | 注册记录丢失后重新注册（新 ID） |

**心跳路径** (`heartbeat_test.go`，手动驱动 `heartbeat()`，计数包装 MemberRepo)

| 测试用例 | 说明 |
|---------|------|
| TestLeaderHeartbeat_SkipsUpdateRoleWhenUnchanged | 表中角色已是 leader 时多轮心跳不调用 UpdateRole，heartbeat_at 持续刷新 |
| TestLeaderHeartbeat_RepairsRoleWhenDrifted | 表中角色与内存不一致时恰好写回一次，修复后不再写 |
| TestHeartbeat_RecordLost_ReregistersWithoutUpdateRole | 记录丢失走重注册路径，不调用 UpdateRole，单实例重选为 leader |
| TestFollowerPromotion_WritesRoleOnce | follower 提升为 leader 仅写一次角色，之后作为 leader 心跳不再写 |

**集群消息存储** (`internal/repo/clustermsgdb/cluster_message_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestInsertAndListPending_Broadcast | 广播消息所有实例可见，字段往返一致 |
| TestListPending_PointToPointOnlyTarget | 点对点消息只有目标实例可见 |
| TestListPending_ExcludesExpired | 过期消息不返回 |
| TestListPending_ExcludesConsumedBySelfOnly | 已消费的只对本实例隐藏，其他实例仍可见 |
| TestListPending_OrderByPriorityThenCreated | 按优先级、创建时间排序 |
| TestListPending_Limit | 单次返回条数受 limit 限制 |
| TestListPending_NonPositiveLimitReturnsEmpty | limit 为 0 或负数时返回空结果 |
| TestRecordConsumption_DuplicateFails | 同一实例重复记录同一消息报错 |
| TestListConsumers | 列出某条消息的全部消费记录 |
| TestDeleteBefore | 删除过期消息及孤立消费记录并返回计数 |

**集群消息服务** (`internal/cluster/message_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestSendMessage_PersistsWithDefaults | 发送落库，默认优先级 5 / TTL 1h / 来源实例 |
| TestSendMessage_NilPayloadStoredAsEmptyObject | nil payload 存为 `{}` |
| TestSendMessage_Validation | type/module 必填、expires 不能为过去、payload ≤ 64KB |
| TestSendMessage_RetriesOnceThenSucceeds | 首次写入失败立即重试一次成功 |
| TestSendMessage_FailsAfterSecondError | 两次失败后返回错误，不做第三次 |
| TestFromRepoMessage_InvalidJSONReturnsError | payload 非法 JSON 报错，空 payload 转为空 map |
| TestRegisterHandler_LookupAndOverwrite | 处理器注册与同名覆盖 |
| TestPoll_DeliversToHandlerAndRecordsSuccess | 轮询路由到处理器并记录 success |
| TestPoll_DoesNotRedeliverConsumedMessage | 已消费消息不重复投递 |
| TestPoll_HandlerErrorRecordedAsFailedNoRetry | 处理失败记录 failed 与错误信息，不重试 |
| TestPoll_HandlerPanicRecordedAsFailed | 处理器 panic 被捕获并记录 failed |
| TestPoll_UnknownModuleRecordedAsFailed | 未注册模块记录 failed |
| TestPoll_BroadcastReachesEveryInstance | 广播消息每个实例各处理一次 |
| TestPoll_PointToPointReachesOnlyTarget | 点对点消息只有目标实例处理 |
| TestPoll_SkipsWhenInstanceIDEmpty | 未注册集群的实例不消费 |
| TestPoll_RespectsPriorityOrder | 高优先级先处理 |
| TestCleanup_RemovesMessagesOlderThan30Days | 清理 30 天前消息 |
| TestNewMessageCleanupTask_RunsCleanup | gocron 任务包装可执行清理 |
| TestCluster_TriggerPoll_DeliversMessage | Cluster 挂接后 triggerPoll 投递消息 |
| TestCluster_TriggerPoll_SkipsWhilePreviousRoundInProgress | 上一轮未结束时跳过本轮 |
| TestCluster_TriggerPoll_NoServiceIsNoop | 未挂接消息服务时不报错 |

**数据库迁移** (`internal/db/migrate_test.go`，幂等用例在 `internal/db/db_test.go`) 追加：

| 测试函数 | 测试内容 |
|---------|---------|
| TestMigrate_CreatesClusterMessageTables | 建 cluster_messages / cluster_message_consumers 两表及索引，重复执行幂等 |
| TestMigrate_FreshDBHasStatusColumnWithActiveDefault | 新建库 `shared_resources` 即带 `status` 列，不指定该列插入时默认为 `active` |
| TestMigrate_Idempotent | 已建表的库重复 Migrate 不报错、不改变结构 |
| TestDDLStatements_MemoryChatsRelationColumnsAndIndex | 三方言建表语句自带 `memory_chats.parent_chat_id`、`root_chat_id` 两列，主键只有一处且为 `PRIMARY KEY (session_id, chat_id)`，索引 `idx_mc_root` 建在 `(session_id, root_chat_id)` 上 |
| TestMigrate_FreshDBHasMemoryChatsRelationColumnsAndIndex | 新建库的 `memory_chats` 带两列，`idx_mc_root` 的索引列依次为 `session_id`、`root_chat_id` |
| TestMigrate_MemoryChatsPrimaryKeyIsSessionAndChat | 新建库中两个会话可写入相同的 `chat_id`；同一会话再次写入相同的 `chat_id` 违反主键约束 |
| TestMigrate_LeavesExistingTableStructureUntouched | 已存在的表缺列时，重复 Migrate 不补列 |
| TestMigrate_LeavesExistingRowsUntouched | 已有记录的 `parent_chat_id` 为空时，重复 Migrate 不回填 |

> 建表策略为「只新建」：`Migrate` 仅执行各方言的 `CREATE TABLE IF NOT EXISTS` / `CREATE INDEX IF NOT EXISTS`，不含任何 `ALTER TABLE`、`DROP INDEX` 或列/索引存在性探测。结构变更由使用者手工删除历史库后重启生效。原针对历史库的加列与删索引测试（`TestMigrate_AddsStatusColumnToLegacySharedResources`、`TestMigrate_StatusColumnIsIdempotent`、`TestMigrate_DropsLegacyUKSessionRound`、`TestMigrate_NoLegacyIndexIsNoop`）已删除。针对 `parent_chat_id` / `root_chat_id` 补列与回填的测试（`parent_chat_migration_test.go`、`root_chat_migration_test.go`、`example_parent_chat_integration_test.go`）同样已删除。

**进程生命周期与实例重启** (`internal/lifecycle/`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestDetectRole | 环境变量 / 默认 → Worker / Supervisor |
| TestRole_ProcessMode | 角色到 supervised / supervisor 字符串 |
| TestController_FirstReasonWins | 第一个停止原因生效，后续忽略 |
| TestController_RestartReason | RequestRestart → ReasonRestart |
| TestController_NotStoppingInitially | 初始无停止原因 |
| TestController_RequestStopNoneIsIgnored | RequestStop(ReasonNone) 被忽略，不消耗 Once |
| TestReason_ExitCode | signal / supervisor_closed → 0，restart → 3 |
| TestReason_String | 原因字符串 |
| TestWatchStdin_TriggersOnEOF | 写端关闭触发回调，写入数据不触发 |
| TestWatchStdin_TriggersOnReadError | 读错误（非 EOF）同样触发回调 |
| TestSupervisor_RestartsOnExitRestart | 子进程 exit 3 后被重新拉起 |
| TestSupervisor_ExitOKStopsLoop | exit 0 后监督循环结束 |
| TestSupervisor_GivesUpAfterMaxFastFails | 连续快速失败达上限放弃并返回 1 |
| TestSupervisor_LongRunResetsFastFailCounter | 存活超过窗口后计数归零 |
| TestSupervisor_CancelClosesPipeAndChildExits | 取消后关闭管道，子进程优雅退出，不再拉起 |
| TestSupervisor_KillsHungChildAfterStopTimeout | 超时后强制 Kill，视为异常 |
| TestSupervisor_SetsSupervisedEnv | 子进程能看到 GROOT_SUPERVISED=1 |
| TestSupervisor_SpawnFailureCountsAsFastFail | 可执行文件不存在按快速失败退避后放弃 |
| TestNewSupervisor_PartialBackoffDefaults | 部分填充的 Backoff 按字段补默认值；空 Delays 时加最小节流 |
| TestBackoff_Delay | 默认退避序列 1/2/4/8/16/30 |
| TestExitCodeOf | Wait 错误到退出码 |
| TestClusterHandler_FreshMessageTriggersRestart | 先返回成功，延迟后触发重启 |
| TestClusterHandler_IgnoresMessageOlderThanStart | 早于进程启动的指令被忽略 |
| TestClusterHandler_DuplicateTriggersOnce | 重复指令只触发一次 |
| TestClusterHandler_UnknownTypeIsError | 未知类型报错 |
| TestClusterHandler_NilLoggerDoesNotPanic | nil logger 兜底 |

**集群 API：Self 字段与重启端点** (`internal/api/handler/cluster_test.go`) 追加：

| 测试函数 | 测试内容 |
|---------|---------|
| TestClusterHandler_SelfField | 响应含本机 reg_id，未注册时为空串 |
| TestRestart_UnknownMember404 | 未知 reg_id → 404 member_not_found，不发消息 |
| TestRestart_OtherMemberSendsPointToPoint | 202；消息类型 / 模块 / 目标 / 优先级 / Payload / 有效期正确 |
| TestRestart_SelfSupported202 | 本机重启同样走消息投递，self=true |
| TestRestart_SenderError500 | 发送失败 → 500，不泄漏底层错误 |
| TestRestart_NoSender500 | 未挂接消息服务 → 500 |
| TestRestart_NilRepo404 | 未启用集群 → 404 |
| TestRestart_RepoError500 | 成员查询出错 → 500，不泄漏底层错误，不发消息 |
| TestRestart_NoWebUserIDYieldsEmptyRequestedBy | 未注入 web_user_id 时 requested_by 为空串 |

**健康检查与 status 命令** 追加：

| 测试函数 | 测试内容 |
|---------|---------|
| TestEnvironmentInfo（`internal/api/handler/health_test.go`） | environment 含 pid / process_mode |
| TestPrintStatusOutput_ProcessInfo（`internal/cmd/status_test.go`） | status 输出进程模式与 PID |
| TestProcessModeLabel（`internal/cmd/status_test.go`） | 模式字符串到中文说明，未知值原样返回 |

---

### 1.2 Web 界面测试

**用户存储** (`internal/repo/userdb/user_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestUserRepo_CreateAndGet | 创建用户后按用户名/ID 查询往返一致，新用户 last_login_at 为 nil |
| TestUserRepo_DuplicateUsername | 用户名唯一约束：重复插入报错 |
| TestUserRepo_NotFound | 查询/更新不存在的用户返回 ErrNotFound |
| TestUserRepo_Count | 用户数量统计 0 → 1 |
| TestUserRepo_UpdatePassword | 更新密码哈希并刷新 updated_at |
| TestUserRepo_UpdateLastLogin | 最后登录时间 NULL → 值 |
| TestUserRepo_DeleteAll | 删除全部用户并返回条数 |

**登录会话存储** (`internal/api/websession/store_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestStore_CreateValidate | 创建令牌后校验通过并返回所属用户 ID |
| TestStore_Expiry | 超过 TTL 的令牌校验失败 |
| TestStore_SlidingRenewal | 滑动续期：活跃访问刷新过期时间；不活跃超 TTL 失效 |
| TestStore_TTL | 会话 TTL 配置生效 |
| TestStore_Delete | 删除令牌后校验失败 |
| TestStore_DeleteOtherByUser | 踢出该用户其他会话，保留指定令牌，不影响他人 |
| TestStore_FailureLockout | 同 IP 连续 5 次失败后锁定；窗口滑过解锁；成功清零 |
| TestStore_IsLockedPrunesEmptyKey | 过期失败记录清理，防伪造来源撑爆内存 |
| TestStore_CreateSweepsExpired | Create 惰性清扫过期会话 |
| TestStore_GlobalBackstop | 全局兜底锁定：多来源合计失败过多一律拒绝 |

**认证端点** (`internal/api/handler/webauth_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestWebSetup_Success | 空表创建用户：ID 为 14 位时间编号、密码 bcrypt 可校验 |
| TestWebSetup_AlreadyInitialized | 表非空时创建返回 409 |
| TestWebSetup_InvalidInput | 密码不足 8 位 / 用户名为空返回 400 |
| TestWebLogin_Success | 密码正确返回 200、下发 HttpOnly Cookie、更新最后登录时间 |
| TestWebLogin_WrongPassword | 密码错误 / 用户不存在均返回 401 |
| TestWebLogin_Lockout | 连续失败达阈值返回 429 |
| TestWebLogin_SecureCookie | X-Forwarded-Proto: https 时 Cookie 置 Secure，否则不置 |
| TestWebMe | `/web/me` 三态：needs_setup / 未登录 / 已登录（含 username） |
| TestWebLogout | 登出后令牌失效 |
| TestWebChangePassword | 修改密码全分支：无会话 401、原密码错 401、新密码短 400、成功后其他会话被踢且新旧密码切换生效 |

**Web 会话中间件** (`internal/api/middleware/websession_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestWebSession_NoCookie | 无 Cookie 返回 401 |
| TestWebSession_InvalidToken | 无效令牌返回 401 |
| TestWebSession_ValidToken | 有效令牌放行并注入 caller=web 与 web_user_id |

**认证中间件双凭证（JWT + Cookie）** (`internal/api/middleware/auth_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestAuth_ValidCookie | 有效 Cookie 通过认证（caller=web，等同 all 权限） |
| TestAuth_MissingToken | 无凭证返回 401 |
| TestAuth_InvalidCookieFallsBack | 无效 Cookie 回退到 API Key（JWT）校验 |
| TestAuth_ValidToken | 有效 JWT API Key 放行 |
| TestAuth_InvalidToken | 签名无效的 JWT 返回 401 |
| TestAuth_RevokedToken | 已删除（吊销）Key 的 JWT 返回 401 |
| TestAuth_PermissionDenied | 权限点不足返回 403 |
| TestAuth_AllPermission | all 权限通行全部端点 |
| TestAuth_EmptyPermissionsDenied | 空权限列表一律拒绝 |

**API Key 管理端点** (`internal/api/handler/apikeys_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestAPIKeys_CreateAndVerify | 创建 Key：id 为 14 位时间编号、token 可验签 |
| TestAPIKeys_CreateValidation | 名称/权限/expires_in 校验（400 分支） |
| TestAPIKeys_CreateDuplicateName | 重名返回 409 |
| TestAPIKeys_CreateSameSecondRetry | 主键同秒冲突 +1 秒重试 |
| TestAPIKeys_ListAndExpired | 列表返回与 expired 计算 |
| TestAPIKeys_DeleteNotFound | 删除不存在的 id 返回 404 |
| TestAPIKeys_CreateTrimsName | 名称 TrimSpace 处理 |
| TestAPIKeys_CreateMalformedJSON | 请求体非法 JSON 返回 400 |
| TestAPIKeys_TokenAndDelete | token 确定性重取与删除即吊销 |

**用户重置命令** (`internal/cmd/user_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestParseUserFlags | 参数解析：reset / -y / 未知子命令与 flag 报错 |
| TestRunUserReset_Confirm | 输入 y 确认后删除 |
| TestRunUserReset_Cancel | 输入 n 取消不删除 |
| TestRunUserReset_Yes | -y 跳过确认直接删除 |
| TestRunUserReset_Empty | 用户表为空时不执行删除 |

**静态托管** (`internal/api/webui_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestWebUI_ServeIndex | `/ui/` 返回 index.html |
| TestWebUI_ServeAsset | 资源文件返回正确 Content-Type |
| TestWebUI_HistoryFallback | 前端路由路径回退到 index（SPA history 模式） |
| TestWebUI_NotBuilt | 前端未构建时返回提示页 |
| TestWebUI_MissingAsset404 | 缺失的资源文件返回 404 |
| TestWebUI_AssetCacheHeader | 资源文件缓存响应头 |
| TestWebUI_NoPathTraversal | 路径穿越载荷（`..`、`%2f` 编码、前缀混淆）均不泄漏文件 |

### 1.3 会话日志查看测试

**logger 会话标识** (`internal/logger/context_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestWith_SessionIDInJSONOutput | With 派生的日志含 session_id 字段，原 logger 不含 |
| TestCaller_PointsToCallSite | caller 字段指向真实调用方而非 logger 包内部（AddCallerSkip） |
| TestFromContext_ReturnsStoredLogger | FromContext 取回 NewContext 放入的 logger |
| TestFromContext_FallbackToDefault | ctx 中无 logger 时回退 SetDefault 的默认 logger |
| TestFromContext_NeverNil | 任何情况下不返回 nil |
| TestFromContext_NilContext | nil context 防御分支返回非 nil |

**执行链路注入** (`internal/agent/executor_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestExecutor_ExecuteLogsCarrySessionID | Execute 产出的每行日志都携带 session_id（真实 sqlite + file logger；执行者不存在且会话不存在，落库失败触发错误日志），且 task.Error 回写为 agent_unavailable |

**日志读取** (`internal/logger/reader_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestReadSessionLogs_MatchAndSkip | 按 session_id 过滤、坏 JSON 行跳过、非标准字段进 Fields |
| TestReadSessionLogs_MultiDayOrderAndMissingFiles | 跨天从旧到新排序、缺失文件跳过不报错 |
| TestReadSessionLogs_Truncate | 超过 limit 时保留最新 N 条并标记 truncated |
| TestReadSessionLogs_OversizedLineSkipped | 超过 1MB 的行只丢自身，不影响后续行扫描 |
| TestReadSessionLogs_EmptyCases | 空目录/空 sessionID/空配置均返回空列表 |

**查询端点** (`internal/api/handler/logs_test.go`)

| 测试函数 | 测试内容 |
|---------|---------|
| TestLogsHandler_Normal | 正常查询返回 status/session_id/count/truncated/logs，跨会话隔离 |
| TestLogsHandler_EmptySid | sid 缺失返回 400 invalid_request |
| TestLogsHandler_NoLogs | 会话无日志返回 200 且 logs 为 `[]` 非 null |
| TestLogsHandler_Truncated | 1001 条截断为最新 1000 条，truncated 为 true |

**系统测试覆盖点（Python，用户运行）**：`GET /web/logs/:sid` 正常返回、空会话返回 count 0、未登录 401。

---

### 1.4 文件面板测试

位于 `internal/webfiles/`（resolver_test.go / service_test.go / scaffold_test.go）
与 `internal/api/handler/files_test.go`。

覆盖点：

- 路径清洗：".." 穿越折叠、反斜杠归一、NUL 拒绝、段级校验（冒号/尾点/尾空格）
- 符号链接：逃逸链接 404、内部链接正常、指向只读/隐藏文件的别名被拦截
- 隐藏规则：根目录 groot.db*（大小写不敏感）列表过滤 + 直接访问 404
- 只读规则：根目录 bootstrap.yaml/config.yaml/env.yaml（大小写不敏感）写/改名/删除 403（后两者为老部署迁移遗留文件）
- 上传矩阵：home 内除根以外的已存在目录均可上传（含 `agents/<name>/skills/`、`agents/<name>/mcp/` 及其子目录），home 根拒绝；目标文件仍受只读与隐藏规则约束
- 读取：文本内容、二进制探测、2MB 超限、读目录 400
- 保存/改名/删除/目录占位（Mkdir）/上传目标的成功与错误码矩阵（404/403/409/413/400）
- Scaffold：skill/mcp/agent 模板生成、重名 409、非法名称/类型 400、名称规则（字母开头、拒绝数字开头与 Unicode 字母）；skill/mcp 的 `agent` 参数省略时生成到 `agents/groot/` 下，指定时生成到 `agents/<agent>/` 下（Agent 不存在或不是目录 404、agent 名非法 400）；agent 类型生成 `agents/<name>/`（含 `agent.md`、`mcp/`、`skills/`），名称为 `groot`（任意大小写）或超过 31 字符 400，携带 `agent` 参数 400
- 删除与改名的保护规则：`agents`、`agents/groot`、`agents/groot/agent.md`、任一 Agent 的 `mcp/` 与 `skills/` 目录禁止删除与改名；`agent.md` 一律禁止改名；非 groot 的 Agent 目录整体递归删除、可改名（新名字须是合法 Agent 名）；含 `SKILL.md` 常规文件的技能目录（`agents/<agent>/skills/<skill>`）整体递归删除，不含 `SKILL.md` 的非空目录仍拒绝（技能目录细节见 1.20.12）；Agent 目录是符号链接时只移除链接；`agents` 或其祖先是符号链接、别名时不递归删除；其余非空目录仍拒绝（用例见 1.20）
- Handler：错误码映射、认证路由位置、上传 multipart、下载 Content-Disposition

---

### 1.5 语音输入、语音合成与配置表测试

位于 `internal/db/migrate_test.go`、`internal/repo/settingdb/setting_test.go`、`internal/repo/repofactory/factory_test.go`、
`internal/setting/settings_test.go`、`internal/llm/transcription_test.go`、`internal/llm/speech_test.go`、
`internal/api/handler/transcription_test.go`、`internal/api/handler/speech_test.go` 与 `internal/api/handler/setting_test.go`。

覆盖点：

- 建表：settings 表可读写、复合主键 (scope, scope_id, name) 生效、三方言 DDL 字符串检查
- 配置表仓库：写入回读、主键冲突覆盖、未找到返回 ErrNotFound、非法输入表驱动（name 为空 / 未知作用域 / global 带 scope_id / user 缺 scope_id）、多条 Upsert 原子性、按作用域批量查询与排序、删除幂等；工厂装配 Setting 仓库
- 配置对象：表为空回落代码默认值且 modelSet 为假、voice.model 行存在（含空串）时 modelSet 为真、部分键覆盖、布尔解析（含 parseBool 回落表）、SetVoice 回写、SetVoiceModel 只写 voice.model、YAML 分类透传、仓库为 nil 时读用默认值 / 写返回 ErrNoSettingStore、仓库错误透传
- 转录客户端：multipart 字段与文件名、`/v1` 补齐表驱动、language 为空不下发、上游错误透传原文与 upstreamMessage 表驱动、空 / 空白文本判错、200 非 JSON 判错、ctx 取消
- 转录 handler：成功响应含 text 与 model、缺 file、未配置默认语音模型、模型不存在、模型解析顺序（表单 model → 请求头 X-Model-Name → 默认语音模型）、显式指定失效模型不回落、不读取配置表 voice.model、扩展名白名单与无扩展名、上游 502 透传、空文本 400、按 MB 换算的大小上限
- 设置 handler：无 voice.model 行且有默认语音模型时返回该模型并写入配置表，之后取消默认语音模型仍返回该模型；无默认语音模型时返回空串且不写入，之后设置默认语音模型再读取返回该模型；voice.model 行为空串时不自动填充；保存时 model 为空直接保存（含所选模型已禁用时清空）、模型不存在或已禁用拒绝且消息含模型名、非法 JSON、model 裁剪空白
- 合成客户端：请求打到 `/v1/audio/speech` 且携带 Bearer 与 JSON Content-Type、JSON 字段（含 language / instructions）原样下发、上游请求体不含 speaker / instruct、voice / language / instructions / response_format 为空时不下发、`/v1` 补齐、上游未给 Content-Type 时按 response_format 推断（表驱动，空格式回落 audio/mpeg）、上游错误透传原文且为 ErrUpstream、ctx 取消、speechContentType 六种格式映射
- 合成 handler：成功响应原样转发上游字节且带 Content-Type 与 X-Model-Name、voice / response_format 透传、language / instructions 裁剪空白后透传且为空时不下发（`TestSpeechHandler_PassesLanguageInstructions` / `TestSpeechHandler_OmitsEmptyLanguageInstructions`）、对外接口旧字段 speaker / instruct 被忽略且不下发（`TestSpeechHandler_IgnoresLegacyFields`）、voice / language / instructions 长度上限 64 / 16 / 500（表驱动：恰好 N 通过，N+1 返回 400 invalid_request 且 message 为「<字段> 超过 N 字符上限」、不请求上游）、非法 JSON、input 空白、input 超过 4096 字符、不支持的 response_format、未配置默认 TTS 模型、显式指定模型不要求持有 tts 默认、模型解析顺序（请求体 model → 请求头 X-Model-Name → 默认 TTS 模型）、显式指定不存在的模型不回落、上游 502 透传
- speech 配置：表为空回落默认值（voice / instructions 均为空串）、speech.voice / speech.instructions 两行存在时读出、只有部分行时其余回落空串、表中遗留的 speech.instruct / speech.speaker / speech.language 行不读取且 SetSpeech 不触碰、SetSpeech 两字段整体回写后回读（清空的字段写入空串而非保留旧值）、仓库为 nil 时读用默认值 / 写返回 ErrNoSettingStore、仓库错误透传；设置 handler：GET 默认返回 `{"voice":"","instructions":""}`、PUT 两字段回读裁剪空白且未传字段清空、带已废弃 speaker / language / instruct 字段的 PUT 返回 200 且 GET 不含这些键、voice / instructions 长度上限 64 / 500（`TestSettingHandler_PutSpeechFieldLimits` 表驱动：恰好 N 通过，N+1 返回 400 invalid_request 且不写入）、非法 JSON 400 invalid_request

---

### 1.6 运行时配置迁移测试

位于 `internal/ratelimit/limiter_test.go`、`internal/setting/runtime_test.go` 与
`internal/api/handler/setting_test.go`。

覆盖点：

- 限流器：重建后新调用方按新上限、已建桶保留旧容量（取与还落在同一桶）、开关在线关停与恢复、全局桶重建、重建与请求并发（-race）、关停期间在途请求归还不泄漏名额、全局参数未变时桶实例不换、参数归零后全局桶为空、重建与清理协程并发
- 配置对象（限流）：五项边界表驱动（0 表示不限制、负数与超上限拒绝）、表内缺键保持 YAML、脏数据回落、rows 含五键且不含 cleanup_interval、NaN 拒绝且表内 "NaN" 退回基准值、限流五键经假仓库往返
- 设置 handler：限流保存后限流器 Config 即刻更新且 CleanupInterval 保持、越界 400 且限流器不变、回读含限流分区、缺 rate_limit 分区 400（消息含 rate_limit）、限流保存后 GET 回读 7/3/true
- 运行时配置接口不再包含已移除的调度分区：GET 响应不含 schedule 分区；旧客户端 PUT 多传 `schedule` 字段被忽略且仍 200；表内遗留的 `schedule.enabled` 行不被整体保存改写（`TestSetRuntime_DoesNotWriteSchedule`、`TestSettingHandler_RuntimePayloadHasNoSchedule`）

---

### 1.8 认证配置面板测试

位于 `internal/setting/auth_test.go` 与 `internal/api/handler/auth_setting_test.go`。

覆盖点（`/web/settings/auth` 三接口）：

- `GET /web/settings/auth`：密钥脱敏返回（`secret_masked` 为 `****` 加尾 4 位，响应不含明文）、`header_name_default` 恒为 `X-API-Key`、密钥未设置时 `secret_masked` 为空串且 `secret_set` 为 false
- `PUT /web/settings/auth`：合法请求头名保存后回读生效值；非法值（不匹配 `^[A-Za-z0-9-]{1,64}$`）返回 400 `invalid_request` 且不写表；空串（含纯空白）删除配置行、回读恢复默认 `X-API-Key`
- `POST /web/settings/auth/secret`：重新生成后 `secret_masked` 与旧值不同、`secret_set` 为 true，响应与 GET 同构且不含新密钥明文
- 配置对象层：`SetAuthHeaderName` 的空串恢复默认与格式校验（非法返回包装 `ErrInvalidSetting` 的错误）、`RegenerateAuthSecret` 无条件生成新密钥并写表、无仓库时写操作返回 `ErrNoSettingStore`

---

### 1.9 模型默认类型测试

位于 `internal/repo/model_test.go`、`internal/db/migrate_test.go`、`internal/repo/modeldb/model_test.go`、`internal/llm/service_test.go`、`internal/api/handler/models_test.go`。

覆盖点：

- 类型定义：chat=1、asr=2、vision=4、tts=8；字符串标识互转，`voice` 等非法标识解析失败；`Has` 按位判断
- 建表语句：三方言 models 表含 `default_flags INTEGER NOT NULL DEFAULT 0`，不含 `is_default`
- 仓库层：无默认时 `GetDefault` 按类型返回 ErrNotFound；`SetDefault` 置位并清除原持有者（每类型唯一）；一模型多默认（chat+vision=5）；各类型互不影响；`ClearDefault` 只清目标位、未持有时无操作；目标不存在返回 ErrNotFound 且事务回滚；`Create` 原样写入、`Update` 不改 default_flags
- 业务层：首个模型只获得对话默认；非首个模型忽略传入的默认类型；`Resolve` 名称优先、按类型回落、无默认错误按类型区分信息（ASR / 视觉 / TTS）且可识别为 ErrNoDefaultModel；持有 ASR 默认的模型不可删除、不可禁用；禁用模型不可设为默认；取消对话默认返回 ErrChatDefaultRequired；取消未持有的默认直接成功；不存在模型返回 ErrModelNotFound
- 模型接口：`type` 省略按 chat；非法 `type` 返回 400 invalid_request；列表 `default_types` 按 chat、asr、vision、tts 排序、非默认模型为 `[]`；`defaults` 四字段（chat / asr / vision / tts）未设置为空串；取消对话默认返回 400 default_chat_required；取消 ASR / TTS 默认后可删除

---

### 1.10 base_url 规整测试

位于 `internal/llm/chatmodel_test.go`。

覆盖点：

- `openAIBaseURL` 表驱动：去掉末尾 `/`，缺 `/v1` 时补齐，已带 `/v1`（含 `/api/v1`）原样使用
- 对话：base_url 为 `host`、`host/`、`host/v1`、`host/v1/` 时请求均落到 `/v1/chat/completions`
- 连接测试：base_url 带或不带 `/v1` 均探测 `/v1/models`

---

### 1.11 会话租户与用户隔离测试

位于 `internal/db/migrate_test.go`、`internal/repo/apikeydb/apikey_test.go`、`internal/repo/memorydb/memory_test.go`、`internal/repo/memorydb/search_test.go`、`internal/memory/manager_test.go`、`internal/api/middleware/identity_test.go`、`internal/api/middleware/auth_test.go`、`internal/api/handler/owner_test.go`、`internal/api/handler/chat_test.go`、`internal/api/handler/status_test.go`、`internal/api/handler/detail_test.go`、`internal/api/handler/session_test.go`、`internal/api/handler/search_test.go`、`internal/api/handler/apikeys_test.go`。

覆盖点：

- 建表语句（`TestDDLStatements_TenantColumnsOrder`、`TestMigrate_FreshDBHasTenantColumns`）：三方言 `api_keys` 含 `tenant_id` 列（位于 `name` 与 `permissions` 之间）、`memory_sessions` 含 `tenant_id` 列（位于 `session_id` 与 `user_id` 之间）及 `idx_ms_tenant_user` 联合索引；新库建表即带租户列与索引
- 仓库层（`TestAPIKey_TenantRoundTrip`、`TestSession_TenantRoundTrip`、`TestListSessions_OwnerFilter`、`TestSearchChats_OwnerFilter`）：API Key 的 `TenantID`、会话的 `TenantID`/`UserID` 写入后原样读回；`ListSessions`/`SearchChats` 传 `SessionOwner` 时按 (tenant_id, user_id) 等值过滤（空串是合法匹配值），传 nil 时不过滤
- 业务层（`TestOwnsSession`、`TestListSessions_ByOwner`、`TestGetChatRecord_RejectsForeignChat`）：`OwnsSession` 仅在会话存在且归属完全匹配时为 true（租户或用户任一不符为 false）；`ListSessions` 按归属过滤并统计 total；`GetChatRecord` 对属于其他 sid 的 cid 视为未找到
- 标识校验（`TestValidIdentifier`）：去首尾空白后长度 1..64 且仅含字母、数字、下划线、短横线；空串、纯空白、含空格、含 `/`、65 字符均不合法
- 鉴权中间件（`TestAuth_InjectsTenantAndUserID`、`TestAuth_InvalidUserIDBecomesEmpty`、`TestAuth_WebCookieHasNoTenant`）：API Key 通过后注入 Key 所属租户与去空白的请求头 `user`；非法请求头 `user` 归一为空串且不拒绝请求；Web Cookie 凭证为 web 调用方，不注入 tenant_id/user_id
- 归属前置检查（`TestRequireOwner`、`TestOwnsOrAdmin`）：web 调用方放行且 owner 为 nil；租户为空 → 403 `forbidden`"API Key 未绑定租户"；用户为空 → 400 `invalid_request`"缺少或非法的 user"；完整身份返回 owner；`ownsOrAdmin` 对 nil owner 仅看存在性，对非 nil owner 要求租户与用户同时匹配
- `POST /chat`（`TestChatHandler_MissingUserIDReturns400`、`TestChatHandler_EmptyTenantReturns403`）：缺请求头 `user` → 400；Key 未绑定租户 → 403
- `GET /chat/status/{sid}`（`TestStatus_ForeignRunningSessionLooksIdle`、`TestStatus_OwnerSeesRunningSession`、`TestStatus_MissingUserID400`、`TestStatus_MissingTenant403`）：他人正在运行的会话返回 200 `idle`、`round_count=0`；本人会话正常返回 running；缺用户 400、缺租户 403
- `GET /chat/{sid}`、`GET /chat/{sid}/{cid}`（`TestDetail_ForeignSessionIs404`、`TestDetail_ForeignUserIs404`、`TestDetail_ForeignChatIs404`、`TestDetail_OwnerOK`、`TestDetail_MissingTenantIs403`、`TestGetLatest_ForeignSessionIs404`、`TestGetLatest_OwnerOK`、`TestGetLatest_WebAdminOK`）：租户不符或用户不符 → 404 `session_not_found`；cid 属于其他 sid → 404；本人正常；缺租户 403；Web 管理员可查任意会话
- `GET /sess/{sid}`（`TestGetSession_ForeignTenantIs404`、`TestGetSession_ForeignUserIs404`、`TestGetSession_OwnerOK`、`TestGetSession_WebAdminBypasses`、`TestGetSession_WebAdminMissingIs404`、`TestGetSession_MissingUserID400`、`TestGetSession_MissingTenant403`）：租户/用户不符 → 404；本人正常；Web 管理员跳过归属校验但不存在仍 404；缺用户 400、缺租户 403
- `GET /sess/history`（`TestListSessions_FilteredByOwner`、`TestListSessions_WebAdminSeesAll`、`TestListSessions_MissingUserID400`）：只返回本归属会话且 total 按归属统计；Web 管理员看到全部；缺用户 400
- `GET /sess/search`（`TestSearchSessions_ForeignTenantEmpty`、`TestSearchSessions_MissingUserID400`、`TestSearchSessions_WebAdminSeesAll`）：其他租户的同名用户搜索结果为空；缺用户 400；Web 管理员搜索全部
- API Key 创建（`TestAPIKeys_CreateRequiresTenant`、`TestAPIKeys_TenantPersistedAndListed`）：`tenant_id` 缺失、纯空白、含非法字符 → 400 `invalid_tenant`；合法租户去空白后入库并在创建响应中回显

---

### 1.12 对话中止与会话删除测试

位于 `internal/agent/runtime_state_test.go`、`internal/agent/canceller_test.go`、`internal/agent/cluster_handler_test.go`、`internal/api/handler/stop_test.go`、`internal/api/handler/session_test.go`、`internal/api/handler/chat_test.go`、`internal/api/handler/apikeys_test.go`、`internal/api/middleware/auth_test.go`。

覆盖点：

- 运行时取消（`TestRuntimeState_Cancel`、`TestRuntimeState_CancelEmptyChatIDMatchesAny`、`TestRuntimeState_ParentCancelPropagates`、`TestRuntimeState_Wait`、`TestRuntimeState_Delete`、`TestRuntimeState_Delete_Nonexistent`、`TestRuntimeState_DeleteCancelsContext`）：`Cancel` 命中时关闭子 ctx 并把状态置为 `cancelled`、cid 不匹配与无活跃对话返回 false、空 cid 匹配该会话任意活跃对话；父 ctx 取消传播到子 ctx；`Wait` 无活跃对话立即返回 true、有活跃对话等待 `Delete` 后返回 true、超时返回 false；`Delete` 关闭 `done` 并取消 ctx，删除不存在的会话无操作
- 跨节点取消发送方（`TestClusterCanceller_LocalHitDoesNotBroadcast`、`TestClusterCanceller_MissBroadcasts`、`TestClusterCanceller_ChatIDMismatchBroadcasts`、`TestClusterCanceller_NilSenderDoesNotBroadcast`、`TestClusterCanceller_NoOthersAliveDoesNotBroadcast`、`TestClusterCanceller_OthersAliveBroadcasts`、`TestClusterCanceller_SendError`、`TestCancelResult_String`）：本地命中返回 `CancelLocal` 且不发消息；本地未命中（含 cid 不匹配）且集群中有其他存活节点时发送一条 `chat.cancel` 广播并返回 `CancelBroadcast`；`send` 为 nil、存活探测为 nil 或返回 false 时返回 `CancelNotRunning` 且 err 为 nil、不发消息；`send` 失败返回 `CancelNotRunning` 与非 nil err
- 存活探测（`TestOthersAliveProbe`，`internal/api/alive_test.go`）：成员列表仅本机 → false；本机 + 心跳 1 秒前的其他成员 → true；本机 + 心跳 10 秒前的其他成员 → false；空列表 → false；`ListAll` 出错 → false
- 跨节点取消接收方（`TestClusterHandler_CancelsLocal`、`TestClusterHandler_MissIsNotError`、`TestClusterHandler_ChatIDMismatchIsNotError`、`TestClusterHandler_EmptyChatIDMatchesAny`、`TestClusterHandler_BadPayload`、`TestClusterHandler_NilLoggerDefaultsToNop`）：`chat` 模块处理器解析 `chat.cancel` 载荷并调用本地 `Cancel`，命中时关闭执行 ctx 且状态为 `cancelled`；未命中、cid 不匹配均不返回错误；chat_id 为空按会话取消任意活跃对话；载荷非法返回 error；logger 为 nil 时使用空日志器
- `POST /chat/{sid}/{cid}/stop`（`TestStop_LocalHit200`、`TestStop_MissBroadcast202`、`TestStop_MissNoBroadcast409`、`TestStop_ForeignIs404`、`TestStop_MissingSession404`、`TestStop_MissingUser400`、`TestStop_EmptyTenant403`、`TestStop_WebAdminBypasses`、`TestStop_MissingParams400`）：本地命中 → 200 `success` 且执行 ctx 关闭；本地未命中且已广播 → 202 `accepted`；本地未命中且无法广播 → 409 `chat_not_running`；归属不符 / 会话不存在 → 404 `session_not_found`；缺用户 400、缺租户 403；Web 管理员放行；`sid` 或 `cid` 为空 → 400
- `DELETE /sess/{sid}`（`TestDeleteSession_OwnerOK`、`TestDeleteSession_ForeignIs404`、`TestDeleteSession_MissingIs404`、`TestDeleteSession_WebAdminDeletesScheduledSession`、`TestDeleteSession_RunningCancelledThenDeleted`、`TestDeleteSession_RunningWaitTimeout409`、`TestDeleteSession_ConcurrentChatBlockedByPlaceholder`、`TestDeleteSession_PlaceholderRaceReturns409`、`TestDeleteSession_OthersAliveBroadcastsWhenIdle`、`TestDeleteSession_NoOthersAliveDoesNotBroadcast`、`TestDeleteSession_MissingUser400`、`TestDeleteSession_MissingSid400`）：本人删除 → 200 且会话与对话记录全部清空；归属不符 / 不存在 → 404；Web 管理员可删除归属为空的历史遗留会话；运行中会话先取消再删除；等待超时 → 409 `chat_still_running` 且数据未删；占位期间并发 `POST /chat` 续聊收到 409；占位被抢先 → 409 且数据未删；本地无活跃对话且集群中有其他存活节点时广播 `chat.cancel`，没有其他存活节点时不广播也不等待宽限期；缺用户 400、`sid` 为空 400
- `/chat` 处理器清理（`TestChatHandler_RegisterStateCleanedOnCreateSessionFailure`）：`Register` 之后创建会话失败返回 500 时运行时状态被删除（`RunningCount` 为 0），后续 `Wait` 立即返回
- 权限点（`TestGetRequiredPermission_StopAndDelete`、`TestAPIKeys_CreateWithDeletePermission`）：`/chat/{sid}/{cid}/stop` POST 映射到 `chat`，`/sess/{sid}` DELETE 映射到 `delete`，`/sess/{sid}` GET 仍为 `session`；`delete` 在 `ValidPermissions` 内，可用于创建 API Key

---

### 1.13 会话标题测试

位于 `internal/db/migrate_test.go`、`internal/repo/memorydb/memory_test.go`、`internal/repo/memorydb/search_test.go`、`internal/memory/title_test.go`、`internal/memory/manager_test.go`、`internal/api/handler/chat_test.go`、`internal/api/handler/session_test.go`。

覆盖点：

- 建表语句（`TestDDLStatements_TitleColumnOrder`、`TestMigrate_FreshDBHasTenantColumns`）：三方言 `memory_sessions` 含 `title` 列，位于 `user_id` 与 `prompt` 之间；新库建表即带 `title` 列
- 仓库层（`TestSession_TitleRoundTrip`、`TestListSessions_TitleFromColumn`、`TestListSessions_TitleEmptyWhenCreatedEmpty`、`TestSearchChats_MatchInstructionAndResult`、`TestUpdateTitle`）：`CreateSession` 写入的 `Title` 由 `GetSession`、`ListSessions` 原样读回；列表与搜索结果的 `Title` 来自会话表 `title` 列，与首轮对话 instruction 无关，无对话的会话标题为创建会话时写入的值；`UpdateTitle` 命中返回 nil 且 `updated_at` 不变，标题与原值相同仍返回 nil，会话不存在返回 `ErrNotFound`
- 截取函数（`TestTruncateTitle`）：去首尾空白；恰好 100 字符不截；101 字符截到 100；多字节字符按 Unicode 字符计数（100 个中文不截、101 个截到 100）；空串返回空串
- 业务层（`TestCreateSession_TitleAndRename`）：`CreateSession` 传入的标题由 `GetSessionInfo` 读到；`RenameSession` 后读到新标题；重命名不存在的会话返回 `ErrNotFound`
- `POST /chat`（`TestChatHandler_NewSessionGetsTruncatedTitle`）：以 101 字符指令新建会话后，`GetSessionInfo` 的 `Title` 为前 100 个字符
- `PATCH /sess/{sid}`（`TestRenameSession_OK`、`TestRenameSession_RoundZeroSession`、`TestRenameSession_Validation400`、`TestRenameSession_MaxLengthOK`、`TestRenameSession_ForeignIs404`、`TestRenameSession_MissingIs404`、`TestRenameSession_WebAdminOK`、`TestRenameSession_MissingUser400`、`TestRenameSession_MissingSid400`、`TestRenameSession_DoesNotTouchUpdatedAt`）：本人重命名 → 200 `{"status":"success","session_id":...,"title":...}` 且 `GetSession` 读到新标题；无对话的会话可重命名且 `/sess/history` 立即显示新标题；`title` 为空 / 纯空白 / 超过 100 字符 / 缺失 → 400 "标题不能为空，且长度不能超过 100 个字符"，`title` 非字符串 → 400 "请求参数错误"，失败时原标题不变；恰好 100 个中文字符 → 200 且完整保存；归属不符 / 不存在 → 404 `session_not_found`；Web 管理员放行；缺用户 400、`sid` 为空 400；重命名后 `updated_at` 与列表排序不变
- `GET /sess/{sid}`（`TestGetSession_IncludesTitle`）：响应的 `session` 对象含 `title`，值为会话表当前标题

---

### 1.14 图片解析测试

位于 `internal/llm/image_test.go`、`internal/api/handler/image_test.go`、`internal/api/middleware/auth_test.go`。

覆盖点：

- 解析客户端（`internal/llm/image_test.go`）：`/v1` 补齐；Bearer 鉴权；三段拼接的请求体可被 `json.Unmarshal` 还原；`Content-Length` 与实际一致；大 Base64 透传；`max_completion_tokens` 为 0 时不下发；`usage` 缺失与补齐；上游错误透传；非法 JSON；空内容；ctx 取消
- 解析 handler（`internal/api/handler/image_test.go`）：六步校验顺序；只收 image；Base64 换行；非法字符；文本改名；`octet-stream` 扩展名兜底；ICO 嗅探；体积上限；模型解析三态；`X-Model-Name`；默认与自定义指令；上游 502；调用方取消 499 `cancelled`（与上游故障分开）；usage 有无
- 权限映射（`internal/api/middleware/auth_test.go`）：`/image/understanding` POST 为 `chat`、GET 为 `all`

---

### 1.15 对话历史开关测试

位于 `internal/api/handler/chat_req_test.go`、`internal/api/handler/chat_test.go`。

覆盖点：

- `no_history` 解析（`TestParseChatRequest_NoHistory`）：缺省、显式 `false` 均为关闭；显式 `true` 为开启
- `no_history` 语义（`TestChatHandler_NoHistorySkipsOnlyServerHistory`）：带 `session_id` 续接时，开启后本轮仍归入该会话、轮次照常累加（预置 2 轮后续接为第 3 轮）、会话与留档保留，但 `HistoryMessages` 为空；关闭时服务端历史照常带入；调用方在 `messages` 中自带的历史两种情况下都保留

---

### 1.16 Python 插件宿主测试

位于 `internal/plugin/*_test.go`：`config_test.go`、`discover_test.go`、`assets_test.go`、`venv_test.go`、`supervisor_test.go`、`proxy_test.go`、`manager_test.go`、`create_test.go`。

覆盖点：

- 全局配置（`config_test.go`）：缺失文件用默认值；显式超时与权限；未知字段/非法时长报错；`ValidPermission` 集合；未知权限值原样保留由发现阶段回退；插件日志配置（`TestLoadGlobalConfig_Logging`、`TestLoadGlobalConfig_LoggingInvalidLevel`、`TestLoadGlobalConfig_LoggingInvalidPluginLevel`、`TestLoadGlobalConfig_LoggingDefaults`、`TestLoadGlobalConfig_LoggingNilPluginsMap`）覆盖级别规范化（`DEBUG`→`debug`、`warning`→`warn`）、非法默认级别与非法单插件级别回退默认配置、缺省时 `logging.level` 为空且 `logging.plugins` 为非 nil 空 map、显式空 `plugins` 保持非 nil
- 目录发现（`discover_test.go`）：有效插件；权限来自配置；缺少 `app/__init__.py` / `app/main.py` / `requirements.txt`；忽略 `.` / `_` 开头目录；`-`/`_` 换算重名；非法权限回退 `all`；非法命名；符号链接目录按目标识别；断链记为无效；`healthz` 为保留名称
- 嵌入资源（`assets_test.go`）：`EnsureLayout` 创建与幂等、模板内容（基础依赖含 `python-multipart`）；`ExtractSDK` 解压与重复调用；SDK 根目录权限 0755；模板 `main.py` 契约；解压结果不含 `__pycache__` / `.pyc`
- 虚拟环境（`venv_test.go`）：解释器已存在跳过；正常创建；`.venv` 损坏或解释器为目录；`--py` 指定后不回退（`TestEnsureVenv_ExplicitPythonNoFallback`）；版本查询失败、版本输出无法解析（各自独立用例，走默认探测路径）；`.venv` 路径是文件（在存在性检查阶段即报错）；无可用解释器与版本过低；候选回落；venv 创建失败；Windows `py -3` 候选；创建后解释器缺失；基础依赖安装成功/失败尾行；PipPath 平台差异；外部命令均带超时；Windows 删除目录提示用 `rmdir /s /q`
- 子进程监督（`supervisor_test.go`）：就绪进入 `running`；握手令牌与插件清单；SDK 版本不一致；就绪超时；退避重启；健康运行后退避档位重置；连续快速失败后放弃；`stop` 关闭 stdin 并通过进程对象发送终止信号；不响应时升级 Kill；崩溃进程的 stderr 完整进入日志；超长日志行（含 >1MB）截断后管道继续读取；`readLines` 截断语义
- 插件日志（`supervisor_test.go`、`manager_test.go`、`internal/logger/logger_test.go`）：`TestChildEnv_PluginLogging` 验证默认级别、按插件覆盖（JSON）与格式变量各出现一次且父进程同名变量被丢弃；`TestSupervisor_ForwardsPluginLog` 验证 `debug`/`warning`/`critical` 级别映射、`plugin`/`plugin_logger`/`plugin_fields`/`plugin_pid` 字段，非法 JSON 与普通 stdout 行按原文 info 转发；`TestSupervisor_OversizedPluginLogFallsBackToRaw` 验证超长结构化行按原文 info 转发；`TestSupervisor_EmptyPluginLogFallsBackToRaw` 验证 `null` 与 `{}` 等无有效内容的载荷按原文 info 转发；`TestManager_PluginLogLevelPropagation` 验证默认级别与单插件覆盖经监督器传入子进程环境；`TestLogger_LogPluginBypassesHostLevel` 验证宿主 error 级别下插件 debug 仍以 debug 旁路写出并带 `plugin` 字段
- 反向代理（`proxy_test.go`）：方法/路径/查询/请求体转发；剥离伪造 `X-Groot-*`；逐跳头双向剔除（含 `Connection` 列出的额外头）；Web 用户回退；未就绪 503；上游错误 502；响应头超时 504；20MB 流式转发；multipart 流式；未知长度响应逐块透传；`Content-Length: 0` 流式体转为 `NoBody`；请求体上限 413；客户端取消（无正文与带正文）；302 不跟随重定向且原样透传
- Manager 编排（`manager_test.go`）：启动前发现与权限解析；启动前状态；无效插件聚合；健康状态；无插件不拉起进程；`Stop`；SDK 安装失败（root 下 skip）；`permission` 中未识别插件名记录警告；状态 JSON 空数组；plugins 目录缺失或路径不是目录时的停用原因
- 插件创建（`create_test.go`）：`ValidateNewPluginName` 覆盖合法名、空名、大写、前导 `-`/`_`、点、空格、斜杠、中文、保留名、精确重名、归一化（`-`/`_`）重名、无效目录占名；`CreatePlugin` 生成内容与内嵌模板逐字节一致（磁盘 `_template` 被篡改也不影响）、返回绝对路径、复核可被发现、普通文件占名报已存在、失败后无临时目录残留
- 请求体上限中间件（`internal/api/middleware/bodylimit_test.go`）：已知长度超限 413；未超限通过；恰好等于上限通过；分块超限 `ErrBodyTooLarge`；非流式超限 413；handler 未读完流式请求体时不污染 keep-alive 连接（真实 TCP 连接）
---

### 1.17 Python 插件初始化命令测试

位于 `internal/cmd/plugins_test.go`，对应实现 `internal/cmd/plugins.go`（命令执行器注入假实现）。

- `TestParsePluginsInitFlags`：`--py` 解析与缺值报错；未知 flag / 多余参数报错
- `TestRunPluginsInit_CreatesLayoutVenvAndInstallsDeps`：创建布局、虚拟环境并安装基础依赖
- `TestRunPluginsInit_CreatesHomeWhenMissing`：`{GROOT_HOME}` 缺失时一并创建
- `TestRunPluginsInit_Idempotent`：重复执行只补齐缺失项，不覆盖已有内容
- `TestRunPluginsInit_DepsFailureReturnsNil`：基础依赖安装失败仍成功退出并打印手动命令
- `TestRunPluginsInit_PythonMissingReturnsError`：无可用解释器时返回错误
- `TestRunPluginsInit_BrokenVenvReturnsError`：`.venv` 损坏时返回错误
- `TestRunPluginsInit_UsesExplicitPython`：`--py` 指定解释器时不回退自动探测
- `TestRunPluginsInit_DepsFailureWritesManualCommands`：基础依赖安装失败时打印手动安装命令
- `TestRunPluginsInit_SuccessOutputHasNoSubPluginHint`：成功路径输出不含插件业务依赖提示（无 `<插件名>`、无 `install -r`），仍含解释器与收尾状态

`internal/cmd/init_test.go` 的 `TestRunInit_NoPluginsLayout` 断言 `groot init` 不再创建 `plugins/`。

---

### 1.17.1 Python 插件创建命令测试

位于 `internal/cmd/plugins_create_test.go`，对应实现 `internal/cmd/plugins_create.go`。

覆盖点：

- `TestRunPluginsCreate_InteractiveReprompts`：交互模式校验失败重新提示，输入合法名后创建骨架并提示 `.venv` 缺失
- `TestRunPluginsCreate_CancelsOnEmptyInput` / `TestRunPluginsCreate_CancelsOnEOF` / `TestRunPluginsCreate_CancelsOnWhitespaceInput`：空行、EOF、纯空白输入均视为取消且不创建目录
- `TestRunPluginsCreate_ArgsModeSkipsPrompt`：参数模式不读取 stdin、不输出交互提示
- `TestRunPluginsCreate_InvalidArgReturnsError`：参数模式非法插件名返回命名规则错误
- `TestRunPluginsCreate_MissingPluginsDir`：`plugins` 目录缺失时报错并提示 `groot plugins init`，且不自动创建目录
- `TestRunPluginsCreate_PluginsPathIsFile`：`plugins` 路径是普通文件时报「不是目录」
- `TestRunPluginsCreate_LongLineReturnsReadError`：超长输入行返回读取错误而非当作取消
- `TestRunPluginsCreate_VenvPresentNoWarning`：`.venv` 存在时不输出缺失告警
- `TestParsePluginsCreateFlags_Name`：解析位置参数插件名
- `TestParsePluginsCreateFlags_EmptyName`：空字符串位置参数报「插件名不能为空」
- `TestParsePluginsCreateFlags_UnknownFlag` / `TestParsePluginsCreateFlags_TooManyArgs`：未知 flag、多余参数报错

---

### 1.18 Python 插件环境进入命令测试

位于 `internal/cmd/plugins_shell_test.go`，对应实现 `internal/cmd/plugins_shell.go`（交互终端检测、shell 执行与初始化均注入假实现）。

覆盖点：

- `TestPluginsShellEnv_SetsVirtualEnvAndPrependsPath`：设置 `VIRTUAL_ENV`，把虚拟环境 `bin` 前置到 `PATH`，并替换父环境已有的 `VIRTUAL_ENV` / `PATH` 条目
- `TestPluginsShellEnv_MissingPath`：父环境没有 `PATH` 时只写入虚拟环境 `bin`
- `TestPluginsShellEnv_WindowsSeparatorAndCase`：Windows 用 `;` 分隔，`Path` 键名不区分大小写
- `TestPluginsShellEnv_PreservesEntryWithoutEquals`：不含 `=` 的环境变量条目（如 `WEIRD`）原样保留
- `TestPluginsShell_Unix`：取 `SHELL`，未设置时回退 `/bin/sh`
- `TestPluginsShell_Windows`：取 `COMSPEC`，未设置时回退 `cmd.exe`
- `TestPromptYes`：`y` / `Y` / `yes`（含空格与大小写）确认，`n`、空行（含空行后跟其它输入）、EOF 均不确认，并输出提示文本
- `TestPluginsShellLaunch_ZshShim`：zsh 使用临时 `ZDOTDIR` 垫片，`.zshrc` 加载用户配置并激活共享虚拟环境，设置 `setopt MONITOR`、`setopt IGNORE_EOF`（Ctrl+D 不退出）、`preexec`/`precmd` 钩子与 `TRAPINT() { (( __groot_running )) || exit 130 }`（提示符处 Ctrl+C 退出、运行命令时不退出）且位于用户配置之后，`.zshenv` 加载用户 `.zshenv`，`Cleanup` 删除临时目录
- `TestPluginsShellLaunch_ZshShimUsesOriginalZDOTDIR`：父环境已有 `ZDOTDIR` 时以其为源，并在垫片中还原 `ZDOTDIR`
- `TestPluginsShellLaunch_BashRcfile`：bash 使用 `--rcfile` 垫片，先加载 `~/.bashrc`，再激活共享虚拟环境，设置 `set -o ignoreeof` 与 `trap 'exit 130' INT`
- `TestPluginsShellLaunch_OtherShellEnvOnly`：其它 shell 只做环境变量激活（无参数、环境不变、无 Cleanup）
- `TestPluginsShellLaunch_WindowsEnvOnly`：Windows 只做环境变量激活
- `TestPluginsShellLaunch_QuotesSingleQuoteInPath`：路径含单引号时按 `'\''` 转义
- `TestRunPluginsShell_NonInteractiveReturnsError`：非交互终端直接报错（含 `交互终端` 与 `groot plugins init`），不执行 shell、不触发初始化
- `TestRunPluginsShell_EntersActivatedVenv`：进入 `$SHELL`，工作目录为 `plugins`，环境含 `VIRTUAL_ENV` 与前置的 `PATH`，标准流接到注入的 reader/writer，并输出进入提示（虚拟环境路径、工作目录、`exit`）
- `TestRunShellCommand_SignalExitReturnsOne`：shell 被信号终止时返回退出码 1（而不是负数）
- `TestRunPluginsShell_PropagatesExitCode`：shell 退出码原样返回
- `TestRunPluginsShell_RunFailureReturnsError`：shell 启动失败返回错误与退出码 1
- `TestRunPluginsShell_MissingVenvDeclined`：虚拟环境缺失且拒绝初始化时提示 `共享虚拟环境不存在` / `[y/N]`，退出码 1 并提示 `groot plugins init`
- `TestRunPluginsShell_MissingVenvInitialized`：确认初始化后以同一 `home` 与输出 writer 调用初始化，成功后进入 shell
- `TestRunPluginsShell_InitFailureReturnsError`：初始化失败返回错误且不进入 shell
- `TestRunPluginsShell_BrokenVenvInterpreterIsDir`：解释器为目录时报错（含 `缺少解释器` 与 `rm -rf`），不触发初始化
- `TestRunPluginsShell_InitSucceedsButInterpreterStillMissing`：初始化成功但解释器仍缺失时报错，不进入 shell

---

### 1.19 MCP 请求头传递测试

位于 `internal/mcp/manager_headers_test.go`，通过进程内 MCP 服务端（`server.NewStreamableHTTPServer` / `server.NewSSEServer`）走完整生产路径：`Manager.Load` → `mcpp.GetTools` → eino `tool.InvokableTool.InvokableRun`。

| 测试函数 | 测试内容 |
|---------|---------|
| TestManager_LoadStreamableHTTP_SendsHeadersOnToolCall | `streamable_http` 配置的 `headers` 在工具调用时到达服务端；`whoami` 工具返回请求头值 `smoke` |
| TestManager_LoadSSE_SendsHeadersOnToolCall | `sse` 配置的 `headers` 在工具调用时到达服务端；同时覆盖 SSE 连接在 `Load` 返回后仍然存活（`context.WithoutCancel`） |
| TestStartSSEClient_TimesOutWithoutHeaders | SSE 连接在接受 TCP 后不发送响应头时，30 秒（测试用 200ms）超时并返回错误，客户端被关闭 |

---

### 1.19.1 MCP 工具白名单与缺失工具校验测试

位于 `internal/mcp/manager_test.go`（单元）与 `internal/mcp/manager_e2e_test.go`（端到端），健康检查侧位于 `internal/api/handler/health_test.go`。端到端用例通过 `TestMain` 以子进程方式启动 `mcp-go` 服务端（`server.ServeStdio`），或使用进程内 `server.NewSSEServer` / `server.NewStreamableHTTPServer`，走完整生产路径：`Manager.Load` → 工具发现与白名单过滤 → `tool.InvokableTool.InvokableRun`。

| 测试函数 | 测试内容 |
|---------|---------|
| TestMissingConfiguredTools | 缺失名计算：未配置 `tools`、全部存在、保持配置顺序、重复名称去重、大小写与前后空格精确匹配、Server 无工具时全部缺失 |
| TestManager_RegisterRecordsMissingTools | 注册时记录配置了但未发现的工具名；`tools_count` 只含放行项 |
| TestManager_RegisterClearsMissingTools | 同一 MCP 重新注册后清除上一轮缺失记录 |
| TestManager_RegisterDiscoveryErrorSkipsMissingTools | 工具发现失败时不写入缺失记录，避免误报 |
| TestManager_UnregisterClearsMissingTools | 注销时删除缺失记录 |
| TestManager_Load_StdioAllowlistAndMissing | stdio 端到端：不配置 / 子集 / 空数组 / 拼错与大小写与重复项 / 全部缺失；放行工具可真实调用，未放行工具不在工具集 |
| TestManager_Load_InactiveAndDiscoveryFailure | `isActive:false` 不注册、无工具、无健康条目；命令不存在时只记录 `error`，不误报缺失、不注册工具 |
| TestManager_LoadAll_DuplicateToolNamesLaterWins | 不同 MCP 暴露同名工具时后加载者生效，未冲突的工具保留 |
| TestManager_Unregister_ReleasesResources | 注销后工具、客户端与缺失记录全部清除 |
| TestManager_Load_RemoteTransportsAllowlist | `sse` 与 `streamable_http` 同样受白名单约束、记录缺失名，放行工具可真实调用 |
| TestMCPHealthInfos | `/web/health` 的 MCP 条目在缺失非空时输出 `missing_tools`，并保持 `error` 与 `tools_count` 字段的既有语义 |

---

### 1.20 统一 Agent 机制测试

设计文档 `docs/superpowers/specs/2026-12-03-unified-agent-design.md`。所有 Agent（含默认 Agent `groot`）位于 `agents/<name>/`，由同一个注册表加载、同一个装配函数构建、同一个 `call_agent` 工具互相委派，并以同一种记录落库。

#### 1.20.1 eino 前提验证（`internal/agent/eino_premise_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestEinoPremise_EventAgentNameIsConfiguredName | 事件的 `AgentName` 等于装配时配置的名字 |
| TestEinoPremise_TwoLevelNestingForwardsEvents | 两层嵌套时内层事件逐层透出到顶层 |
| TestEinoPremise_ParallelSameConfigDistinctNames | 同一配置并行运行两次，事件按各自的名字区分 |

#### 1.20.2 定义解析（`internal/agent/agent_definition_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestParseAgentDefinition_ThreeStatesOfAgents | `agents` 省略、列表、空列表三种状态可区分 |
| TestParseAgentDefinition_RequiresFrontmatterAndDescription | 非 groot 缺 frontmatter 或缺 `description` 报错 |
| TestParseAgentDefinition_ScalarAgentsIsError | `agents` 写成标量报错 |
| TestParseAgentDefinition_NullAgentsMeansNoDelegation | `agents` 写了键但值留空（空值、`~`、`null`）按不委派处理，`groot` 同样 |
| TestParseAgentDefinition_CRLFAndEmptyBody | CRLF 换行与空正文可解析 |
| TestParseMainAgentDefinition_NoFrontmatter | groot 没有 frontmatter 时整个文件为正文 |
| TestParseMainAgentDefinition_BrokenFrontmatterKeepsWholeFile | groot 的 frontmatter 非法时整个文件为正文并返回错误原因 |
| TestParseMainAgentDefinition_ValidFrontmatterWithoutDescription | groot 的 frontmatter 合法但无 `description` 可用 |

#### 1.20.3 注册表（`internal/agent/agent_registry_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestBuildAgentRegistry_CreatesGrootWhenMissing | `agents/groot/` 缺失时创建目录、空 `agent.md`、`mcp/`、`skills/` |
| TestBuildAgentRegistry_KeepsExistingGrootDefinition | 已有的 groot 定义不被改动 |
| TestBuildAgentRegistry_GrootResourceFailureLoadsEmpty | groot 的 MCP 或 skill 构建失败时以空工具集加载 |
| TestBuildAgentRegistry_GrootBrokenFrontmatterLogsError | groot 的 frontmatter 非法时整个文件作为正文，启动时记一次 ERROR，之后取用不再记 |
| TestBuildAgentRegistry_GrootUnreadableDefinitionLoadsEmpty | groot 的 `agent.md` 读取失败时以空定义加载并记 ERROR |
| TestBuildAgentRegistry_NonPositiveConcurrencyDefaultsToFive | 并发上限非正时取 5 |
| TestScan_SkipsInvalidDirs | 名称超长、缺 `agent.md`、解析失败、缺 `description` 的目录被跳过 |
| TestScan_SkipsAgentWithBrokenResources | 资源构建失败的非 groot Agent 被跳过 |
| TestScan_SkipsGrootCaseVariant | `Groot` 等大小写变体目录被跳过 |
| TestScan_SymlinkedDirIsRegistered | 指向目录的符号链接被注册为 Agent |
| TestScan_GrootCaseVariantRejectedByName | 大小写变体的拒绝只看名称，不依赖文件系统是否区分大小写 |
| TestGet_EmptyAndGrootReturnMain | 空名与 `groot` 都返回默认 Agent |
| TestNames_GrootFirstThenSorted | 名单 groot 在首位，其余按名称排序 |
| TestDefinition_EditAfterStartupIsNotPickedUp | 启动后改写 `agent.md`（含 groot）：`Get`、可委派范围与委派清单中的 `description` 都取启动时加载的内容，不产生日志 |
| TestDefinition_DeletedAfterStartupStaysAvailable | 启动后删除 `agent.md` 或整个目录（含 groot）：该 Agent 仍在名单中、可被委派，定义取启动时加载的内容，不产生日志 |
| TestDefinition_BrokenEditAfterStartupLogsNothing | 启动后把 `agent.md` 改成无法解析的内容：定义不变，不产生日志 |
| TestDelegates_OmittedMeansAllButSelfAndGroot | `agents` 省略时可委派给除自身与 groot 外的全部 Agent |
| TestDelegates_ListAndEmptyList | 列表只含指定项，空列表不委派 |
| TestDelegates_InvalidItemsLoggedOnceAtStartup | `agents` 中的自身、groot、未注册的名字被忽略，每项在启动时记一次 ERROR（重复项不记），多次取用可委派名单不再记 |
| TestDelegates_IgnoresEmptyItem | 空字符串项被忽略 |
| TestDelegates_ExcludesChain | 调用链上的 Agent 不在可委派名单内（`agents` 省略与显式列表两种情况） |
| TestDelegates_GrootOmittedGetsAllOthers | groot 省略 `agents` 时可委派给全部其他 Agent |
| TestSlot_YieldResumeRefCount | 名额让出与重取的引用计数 |
| TestSlot_ResumeCancelledThenReleaseIsNoop | 重取被取消后释放不重复归还 |
| TestSlot_ReleaseWhileYieldedDoesNotReturnTwice | 让出期间释放不重复归还 |
| TestSlot_OverlappingResumesWaitForOneSlot | 并行重取只等待一个名额 |
| TestSlot_ReleaseWhileResumeWaiting | 重取等待期间释放 |
| TestSlot_YieldDuringWaitingResume | 重取等待期间再次让出 |
| TestSlot_WaitingResumeTakesOverAfterFirstCancelled | 第一个重取被取消后由等待者接手 |
| TestAcquire_CancelledContextReturnsError | ctx 已取消时取名额返回错误 |
| TestSetMaxConcurrency_ReleaseGoesToOriginalSemaphore | 并发上限变更后，旧名额归还到原信号量 |
| TestResolveModel_EmptyNameUsesDefaultChatModel | 模型名为空时取系统默认对话模型 |
| TestSetModelResolverForTest_ReplacesResolver | 测试用模型解析器可替换 |
| TestClose_ReleasesEntries | 关闭时释放全部条目的 MCP 连接 |

#### 1.20.4 装配（`internal/agent/agent_build_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestModelName_Priority | 顶层：请求模型 > 定义模型 > 默认；被委派：定义模型 > 发起方模型 |
| TestBuild_TopLevelUsesRequestModelOverDefinition | 顶层执行请求模型优先于 `agent.md` 的 `model` |
| TestBuild_DelegatedUsesDefinitionOverCaller | 被委派执行 `agent.md` 的 `model` 优先于发起方模型 |
| TestBuild_SystemPromptOrder | 系统提示词按正文、请求 prompt、委派说明的顺序拼接，空段跳过 |
| TestBuild_DisableToolsMountsNothing | `DisableTools` 时不挂工具、skill 中间件与 `call_agent` |
| TestBuild_NoCallAgentWithoutDelegates | 可委派名单为空时不挂 `call_agent` |
| TestBuild_NoCallAgentAtMaxDepth | 调用链达到 `max_depth` 时不挂 `call_agent` |
| TestBuild_CallAgentEnumIsDelegatesOnly | `agent_name` 参数枚举只含本次可委派名单 |
| TestBuild_UsesLoadedDefinitionAfterFilesRemoved | 启动后删除 `agent.md` 或被委派对象的目录：装配仍按启动时加载的定义完成（提示词、模型、可委派对象） |
| TestBuild_ModelResolveFailureReturnsError | 模型解析失败返回错误 |
| TestBuild_AgentNameIsExecutionID | eino Agent 名为本次执行的 `chat_id` |
| TestDeriveReactRuntime | 推理参数（迭代、超时、重试）的派生 |

#### 1.20.5 委派（`internal/agent/delegation_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestDelegation_ThreeLevels | 三层委派逐层执行并返回 |
| TestDelegation_UnknownAgent | 未注册名称、空名与纯空白名返回工具结果，步骤错误码 `delegation_unknown_agent` |
| TestDelegation_DeniedAgent | 不在可委派名单内返回工具结果，错误码 `delegation_denied` |
| TestDelegation_TaskTooLong | task 超长返回工具结果，错误码 `delegation_task_too_long` |
| TestDelegation_BuildFailure | 被委派 Agent 构建失败返回工具结果，错误码 `delegation_unavailable` |
| TestDelegation_RunFailure | 被委派 Agent 执行失败返回工具结果，错误码 `delegation_failed` |
| TestDelegation_Timeout | 超时返回工具结果，错误码 `delegation_failed` |
| TestDelegation_TimeoutStartsAfterSlotAcquired | 超时自取得名额后开始计时 |
| TestDelegation_InvalidJSONReturnsError | 入参非法 JSON 返回 error |
| TestDelegation_CallerCancelledReleasesSlots | 发起方取消后名额全部归还 |
| TestDelegation_CallerCancelledWhileWaitingForSlot | 等待名额期间发起方取消返回 error |
| TestDelegation_ResultTruncatedByRunes | 结果按字符截断且为合法 UTF-8 |
| TestDelegation_CalleeReceivesOnlyTask | 被委派 Agent 只收到 task，看不到发起方历史 |
| TestDelegation_SlotYieldedWhileWaiting | 等待下游委派期间让出名额 |
| TestDelegation_ParallelSameAgent | 并行委派同一个 Agent，两次执行的 `chat_id` 互不相同；全部被委派节点的 `chat_id` 均为统一格式（匹配 `^\d{17}_[0-9a-z]{4}$`） |
| TestDelegation_StagedFailureKeyedByToolCallID | 失败按工具调用 ID 暂存到发起方节点 |

#### 1.20.6 执行树（`internal/agent/execution_tree_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestExecutionTree_RecordsParentAndRootLinks | 每个节点带 `parent_chat_id` 与 `root_chat_id` |
| TestExecutionTree_RootAgentNameEmptyForGroot | groot 的顶层记录 `agent_name` 为空字符串 |
| TestExecutionTree_RootAgentNameKeptForOtherAgent | 其他 Agent 的顶层记录保留 Agent 名 |
| TestExecutionTree_UnfinishedNodesBecomeCancelled | 没有终态的节点落为 `cancelled` |
| TestExecutionTree_FailedDefaultsToExecutionError | 失败节点默认错误码 `execution_error` |
| TestExecutionTree_UsagePerNodeAndTotal | token 用量按节点记录并可求整棵树合计 |
| TestExecutionTree_StagedFailureMarksStepFailed | 暂存的委派失败使对应步骤记为 `failed` |
| TestExecutionTree_FinishStepWithoutFailureCompletes | 没有暂存失败的步骤记为 `completed` |
| TestExecutionTree_FinishStepKeepsFailedStep | 已失败的步骤不被改回 |
| TestExecutionTree_ContentPerNode | 正文按节点分别累积 |
| TestExecutionTree_UnknownChatIDIsNoop | 未知 `chat_id` 的写入被忽略 |
| TestExecutionTree_ConcurrentWrites | 并发写入安全 |

#### 1.20.7 事件循环与 SSE（`internal/agent/engine_test.go`、`aggregator_test.go`、`runtime_state_test.go`、`sse_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestEngine_TwoLevelAttribution | 两层委派时 token 与步骤记到各自的执行上 |
| TestEngine_ParallelSameAgentAttribution | 同名 Agent 并行执行的归属互不混淆 |
| TestEngine_RootContentExcludesDelegated | 根节点正文不含被委派执行的输出 |
| TestEngine_StagedFailureMarksStepAndToolResult | 被拦下的委派：步骤 `failed`，`tool_result` 的 `error` 为 true |
| TestEngine_UsageChunkIsTreeTotal | 流式末尾的 usage 是整棵树的合计 |
| TestEngine_UnknownEventNameIsSkipped | 找不到节点的事件被跳过 |
| TestEngine_NodeRunErrorAbortsRound | 事件带错误时本轮终止，Engine 不下发 usage 与 `[DONE]`，由 Executor 统一写出 |
| TestBuildMessageList_ServerThenCallerThenUser | 消息顺序：服务端历史、调用方历史、最后一条 user 提问 |
| TestActionForRunError | 连接错误按连接失败终止，其余（MCP/NodeRunError/未识别）一律按 Agent 失败终止 |
| TestAggregator_IgnoresDelegatedContent | 聚合器不收集被委派执行的正文 |
| TestRuntimeState_RemoveSubAgentRemovesOne | 同名并行时一次只移除一个正在运行的被委派 Agent |
| TestSSEWriter_DelegatedChunkCarriesIDs | 被委派执行的 chunk 在 `delta` 中带 `agent_name`、`chat_id`、`parent_chat_id` |
| TestSSEWriter_TopLevelChunkHasNoIDs | 顶层执行的 chunk 不带这三个字段 |
| TestSSEWriter_DelegatedChunkModelFallsBackToTopLevel | 被委派节点没有模型名时 `chunk.model` 取顶层模型 |
| TestSSEWriter_SetModelConcurrent | 并发设置模型安全 |

#### 1.20.8 Executor（`internal/agent/executor_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestExecutor_GrootAndOtherAgentSamePath | groot 与其他 Agent 作为顶层执行者走同一条路径 |
| TestExecutor_UnknownAgentPersistsAgentUnavailable | 执行者不存在时落 `failed` 记录，错误码 `agent_unavailable` |
| TestExecutor_DefinitionEditedAfterStartupIsNotPickedUp | 启动后改写 `agent.md`：顶层执行与被委派执行仍按启动时加载的定义运行（提示词、模型、可委派名单、委派清单中的 `description`） |
| TestExecutor_AgentRemovedAfterStartupStillExecutes | 启动后删除 `agent.md` 或整个 Agent 目录：该 Agent 仍可作为顶层执行者，也仍可被委派 |
| TestExecutor_BuildFailurePersistsExecutionError | 装配失败落 `failed` 记录，错误码 `execution_error` |
| TestExecutor_RunFailurePersistsExecutionError | 执行失败落 `failed` 记录，错误码 `execution_error` |
| TestExecutor_RunFailureAfterUsageWritesUsageBeforeDone | 已消耗 token 后出错：error chunk 与 `[DONE]` 之间写出 usage chunk |
| TestExecutor_PersistsTreeWithRootChatID | 整棵执行树一次落库，各记录带 `root_chat_id` |
| TestExecutor_HistoryContainsOnlyTopLevel | 会话历史只追加顶层记录 |
| TestExecutor_HistoryReachesModelInOrder | 历史按顺序进入模型输入 |
| TestExecutor_TopLevelModelPriority | 顶层模型优先级：请求 > 定义 > 默认 |
| TestExecutor_CancelMidDelegationPersistsCancelledNodes | 委派中途取消，未结束的节点落为 `cancelled` |
| TestExecutor_DisableToolsMountsNothing | 请求级工具开关关闭时不挂任何工具 |
| TestExecutor_EmptyRootContentFallback | 根节点正文为空时记录 `completed`，结果为固定文案「任务执行完成，但未获得明确结果」 |
| TestExecutor_RequestPromptAppendedToSystemPrompt | 请求 prompt 追加到系统提示词 |
| TestExecutor_DelegationDepthFromRuntimeConfig | 委派层数上限取自运行时配置 |
| TestDelegationLimits | `max_depth` 与 `exec_timeout` 配置值原样使用；零值、负值、无法解析时取默认（3、5m） |
| TestExecutor_NilEventWriterDoesNotPanic | 事件输出为空时不崩溃 |
| TestExecutor_ExecuteLogsCarrySessionID | 执行日志带会话 ID |
| TestExecutor_CancelledBeforeExecuteWritesDoneOnce | 执行前已取消：`[DONE]` 只写一次 |
| TestExecutor_DeadlineExceededIsCancelled | 上层超时与取消同样记为 `cancelled` |
| TestExecutor_UnknownAgentCancelledWritesDoneOnce | 执行者不存在且已取消：`[DONE]` 只写一次 |
| TestExecutor_CancelRacingRunErrorWritesUsageAndDoneOnce | 取消与执行错误并发：usage 与 `[DONE]` 各写一次 |
| TestExecutor_MissingSkillsDirStillExecutes | Agent 的 `skills/` 目录不存在时执行照常完成，skill 列表为空 |
| TestExecutor_ZeroStartTimeUsesExecutionStart | 任务的 `StartTime` 为零值时，落库的 `started_at` 落在执行前后两个时刻之间，`duration_ms` 为真实耗时 |

#### 1.20.9 数据库与记忆（`internal/db`、`internal/repo/memorydb`、`internal/memory`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestSaveChatTree_RootAndChildrenOneRound | 整棵树一个事务写入，被委派记录沿用顶层记录的轮次 |
| TestSaveChatTree_ChildWithoutParentRejected | 缺少父记录的被委派记录被拒绝 |
| TestSaveChatTree_ConflictRollsBackAll | 主键冲突时整棵树回滚 |
| TestSaveChatTree_SessionNotFound | 会话不存在返回错误 |
| TestSaveChat_RootChatIDIsOwnChatID | 单条顶层记录的 `root_chat_id` 等于自身 `chat_id` |
| TestListExecutions_OrderAndSum | 按 `root_chat_id` 查出整棵树（`started_at ASC, chat_id ASC`），token 合计在 SQL 中求和 |
| TestLoadHistory_ExcludesChildrenOfTree | 历史只读取顶层已完成记录 |
| TestManager_SaveChatTreeAndListExecutions | Manager 层落库整棵树并查询 |
| TestManager_GetHistory_Model | `GetHistory` 的消息携带该轮 `model`；旧记录为空串 |
| TestManager_ListExecutionsWrongSession | 会话不匹配时查不到委派树 |
| TestMemoryRepo_SameChatIDInTwoSessions | 两个会话各有一棵 `chat_id` 完全相同的委派树：`GetChat`、`ListExecutions`、`SumExecutionTokens` 各自只返回本会话的数据；第三个会话按同一 `chat_id` 读取返回 `ErrNotFound`；删除其中一个会话后另一个会话的委派树完整 |
| TestManager_SameChatIDInTwoSessions | Manager 层两个会话存在相同 `chat_id` 时，`GetChatRecord` 与 `ListExecutions` 各自返回本会话的记录与 token 合计；第三个会话 `GetChatRecord` 返回错误，`ListExecutions` 返回非 nil 的空列表与零合计 |
| TestGenerateChatID_Format | `GenerateChatID()` 返回 22 个字符，匹配 `^\d{17}_[0-9a-z]{4}$`（`internal/memory/idgen_test.go`，下同） |
| TestChatIDGenerator_TimePartIsLocalMillisecond | 时间部分为生成时刻的本地时区毫秒时间戳（`YYYYMMDDHHMMSSmmm`），后接 `_` |
| TestChatIDGenerator_SameMillisecondIncrements | 同一毫秒内连续生成三个，后缀依次加一（对 `36^4` 取模） |
| TestChatIDGenerator_SuffixWrapsAround | 后缀到 `zzzz` 后回绕为 `0000`，长度仍为 22 个字符 |
| TestChatIDGenerator_ClockRollbackKeepsLastMillisecond | 系统时钟回退时，时间部分沿用上次记录的毫秒，后缀接着上一个继续递增 |
| TestChatIDGenerator_MillisecondAdvanceUpdatesTimePart | 同一个生成器先后在相邻两个毫秒各生成一个，两个 ID 的时间部分分别是各自的毫秒，且都符合格式 |
| TestGenerateChatID_ConcurrentNoDuplicates | 64 个协程各生成 2000 个，全部符合格式且互不重复 |

#### 1.20.10 接口（`internal/api/handler`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestAgents_ListsGrootFirstWithDelegates | `/web/agents` groot 在首位，每项带解析后的 `agents` |
| TestAgents_ReturnsConfiguredModel | `/web/agents` 返回各 Agent 定义的 `model`；未配置时为空字符串 |
| TestAgents_EmptyDelegatesIsEmptyArray | 不委派的 Agent 的 `agents` 为空数组而不是 null |
| TestAgentsHandler_NilRegistryReturnsEmptyList | 注册表为空时返回空列表 |
| TestAgentsDefinition_ReadsAgentMd | 定义查看接口读取 `agents/<name>/agent.md` |
| TestAgentsDefinition_UnknownReturns404 | 未注册名称返回 404 |
| TestAgentsHandler_DefinitionFileMissing | 定义查看接口实时读盘：已注册 Agent（含 groot）的定义文件被删除后返回 404，不泄漏磁盘路径 |
| TestAgentsHandler_ListUsesLoadedDefinitions | `/web/agents` 取启动时加载的定义：启动后改写、删除 `agent.md` 或删除 Agent 目录，列表内容不变 |
| TestChat_UnknownAgentReturns400 | `agent_name` 未命中注册表返回 400 `unknown_agent` |
| TestChat_AgentNameGrootEqualsOmitted | `agent_name: groot` 等价于省略 |
| TestChat_ModelOmittedPassesEmptyModelName | 未指定模型时把空值交给装配 |
| TestChat_ModelSpecifiedIsValidatedAndPassed | 指定模型时校验可用性并下传 |
| TestChat_ModelSpecifiedUnknownReturns400 | 指定的模型不存在返回 400 |
| TestChat_DefinitionModelUnavailableReturns400 | `agent.md` 的 `model` 不可用返回 400 |
| TestChat_NonStreamModelIsResolvedModel | 非流式响应的 `model` 是实际解析出的模型 |
| TestExecutions_ReturnsTreeAndUsage | `GET /chat/{sid}/{cid}/executions` 返回委派树与 token 合计 |
| TestExecutions_ChildChatIDReturns404 | 以被委派记录的 `chat_id` 查询返回 404 |
| TestExecutions_UnknownChatReturns404 | `chat_id` 不存在返回 404 |
| TestExecutions_OwnershipEnforced | 归属校验与单条详情相同 |
| TestExecutions_LegacyRecordWithoutRootID | `root_chat_id` 为空的既有记录只返回自身 |
| TestFilesHandler_DeleteAgent | 非 groot 的 Agent 目录整体递归删除返回 200；groot 的目录、定义文件与任一 Agent 的资源目录返回 403 |
| TestSettingHandler_MaxDepthRoundTrip | `subagent.max_depth` 保存后读回一致 |
| TestSettingHandler_MaxDepthOmittedKeepsCurrent | 请求未带 `max_depth` 时保持当前值 |
| TestSettingHandler_MaxDepthOutOfRangeRejected | `max_depth` 超出 1..10 被拒绝 |
| TestSkills_DefaultsToGroot | `/web/skills` 未带 `X-Agent-Name` 时取 groot |
| TestSkillsHandler_MissingSkillsDirReturnsEmptyList | Agent 的 `skills/` 目录不存在时 skills 列表返回 200 与空数组 |
| TestTools_BuiltinGroupFollowsDelegates | `/web/tools` 的 `_builtin` 分组随可委派名单出现或消失 |
| TestToolsHandler_EmptyRegistryHidesCallAgent | 没有可委派对象时 `/web/tools` 不含 `_builtin` |
| TestParseChatRequest_ToolOptOut | `tools: []`（含空白）或 `tool_choice: "none"` 置 `DisableTools`；缺省、非空 `tools`、`tool_choice: "auto"`、`tools: null`、`tool_choice: null/{}` 不置位 |

#### 1.20.11 初始化、设置、文件同步与 skill 目录扫描（`internal/cmd`、`internal/setting`、`internal/sync`、`internal/filesystem`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestRunInit_CreatesUnifiedLayout | `groot init` 创建 `agents/groot/`（空 `agent.md`、`mcp/`、`skills/`）、`logs/`、`bootstrap.yaml` |
| TestRunInit_DoesNotOverwriteExistingAgentMd | 已有的 `agents/groot/agent.md` 不被覆盖 |
| TestRunInit_LeavesLegacyLayoutUntouched | home 根下已有的 `GROOT.md`、`skills/`、`mcp/`、`subagents/` 不被改动 |
| TestRunInit_NextStepsPointToGrootAgentMd | 「下一步」提示指向 `agents/groot/agent.md` |
| TestRunPluginsInit_HomeCreatedHintNamesUnifiedLayout | `groot plugins init` 的提示使用同样的目录名 |
| TestDefaultSubAgent_MaxDepth | `max_depth` 默认值 3 |
| TestRuntimeValidate_MaxDepthRange | `max_depth` 合法区间 1..10 |
| TestSubAgentFrom_MaxDepth | 运行时配置到委派设置的转换带 `max_depth` |
| TestResolveLocalPaths_ExpandsAgents | 类别目录 `agents` 展开为 `agents/<name>` |
| TestResolveLocalPaths_AgentSubdirsNotExpanded | Agent 目录内的 `skills`、`mcp` 作为整体返回，不展开一级子项 |
| TestResolveLocalPaths_DefaultAllWithoutAgentsDir | `agents` 目录不存在时结果为空 |
| TestValidateSyncPath_AgentsRootOnly | 同步白名单根只有 `agents` |
| TestValidateSyncPath_SkillFileInsideAgentRejected | `agents/<agent>/skills/<skill>/` 下的单个文件不可单独操作 |
| TestBuildWebDiff_ModifiedAgentDefinitionNeedsRestart | `agent.md` 内容修改需要重启，同批的 skill 变更不标记 |
| TestBuildWebDiff_SkillOnlyChangesNeedNoRestart | 差异只有 skill 变更时整体不提示重启 |
| TestPull_RemovesEmptyParentDirsButKeepsWhitelistRoot | pull 删除 skill 后清理变空的 skill 目录，默认 Agent 的 `skills/` 与白名单根保留 |
| TestPull_KeepsAgentDirsWhenLastSkillDeleted | Agent 的 `agent.md` 存在时，pull 删掉最后一个 skill 与 MCP 配置后 `skills/`、`mcp/` 目录保留 |
| TestPull_RemovesWholeDeletedAgentDir | 非默认 Agent 被整体删除后，pull 清理它的目录（`agent.md` 先删或后删都成立） |
| TestPull_KeepsGrootDirsWhenEmptied | 默认 Agent 的目录及其 `mcp/`、`skills/` 被掏空后仍保留 |
| TestSymlinkBackend_GlobInfo_MissingDirIsEmpty | 被扫描的目录不存在时返回空结果而不是错误 |
| TestSymlinkBackend_GlobInfo_NotADirStillFails | 被扫描的路径是普通文件时照常报错 |
| TestSymlinkBackend_GlobInfo_ListsExistingDir | 目录存在时列出匹配的条目 |

#### 1.20.12 文件面板（`internal/webfiles`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestScaffold_SkillAndMcpDefaultToGroot | skill / mcp 未指定 Agent 时创建到 `agents/groot/` 下 |
| TestScaffold_SkillForNamedAgent | 指定 Agent 时创建到 `agents/<agent>/` 下 |
| TestScaffold_UnknownAgentNotFound | 指定的 Agent 目录不存在返回 `ErrNotFound` |
| TestScaffold_AgentParamGrootCaseVariant | `agent` 参数写成 groot 的大小写变体时归一到 `groot` |
| TestScaffold_AgentUnderAgentsDir | 新建 Agent 生成 `agents/<name>/`（`agent.md`、`mcp/`、`skills/`） |
| TestScaffold_AgentNameGrootCaseVariantInvalid | Agent 名为 groot 的任意大小写返回 `ErrInvalid` |
| TestScaffold_AgentNameTooLongInvalid | Agent 名超过 31 字符返回 `ErrInvalid` |
| TestScaffold_NameLimits | agent 名称 31 字符可建、32 字符拒绝（含 skill/mcp 的名称规则） |
| TestDelete_AgentDirRecursive | 非 groot 的 Agent 目录整体递归删除 |
| TestDelete_GrootForbidden | `agents/groot` 禁止删除 |
| TestDelete_GrootCaseVariantForbidden | groot 的大小写变体同样禁止删除 |
| TestDelete_GrootAgentMdForbidden | `agents/groot/agent.md` 禁止删除 |
| TestDelete_AgentsRootForbidden | `agents` 禁止删除 |
| TestDelete_AgentMcpAndSkillsDirForbidden | 任一 Agent 的 `mcp/`、`skills/` 目录禁止删除 |
| TestDelete_NonGrootAgentMdAllowed | 非 groot 的 `agent.md` 可以删除 |
| TestDelete_OtherNonEmptyDirStillRejected | 其余非空目录仍拒绝删除 |
| TestDelete_SkillDirRecursive | 含 `SKILL.md` 的技能目录一次整体递归删除，目录及其内容全部移除 |
| TestDelete_SkillWithoutManifestNotRecursive | 无 `SKILL.md` 的非空技能目录仍返回 `ErrNotEmpty` |
| TestDelete_SkillManifestDirNotRecursive | `SKILL.md` 是目录而非常规文件时仍不递归删除，同级内容保留 |
| TestDelete_SkillManifestSymlinkNotRecursive | `SKILL.md` 是指向常规文件的符号链接时不算技能清单，非空目录返回 `ErrNotEmpty` |
| TestDelete_SkillViaAliasNotRecursive | 经目录别名访问技能目录时不递归删除，真实技能内容保留 |
| TestDelete_NestedSkillManifestNotRecursive | 只有四段技能目录获得递归删除；更深一层含 `SKILL.md` 的目录返回 `ErrNotEmpty` |
| TestFilesHandler_DeleteSkillRecursive（`internal/api/handler/files_test.go`） | 含 `SKILL.md` 的技能目录经 DELETE 接口一次删除成功 |
| TestDelete_AgentSymlinkRemovesLinkOnly | Agent 目录是符号链接时只移除链接 |
| TestDelete_AgentsRootSymlinkForbidden | `agents` 是符号链接时同样禁止删除 |
| TestDelete_ProtectedViaDirSymlinkAliasForbidden | 经目录符号链接别名访问受保护条目被拒绝 |
| TestDelete_AgentsSymlinkToHomeDoesNotDeleteTopLevelDirs | `agents` 链接到 home 时不会删除一级目录 |
| TestDelete_AgentsSymlinkToOtherDirNotRecursive | `agents` 链接到其他目录时不递归删除 |
| TestDelete_TopLevelDirViaHomeAliasForbidden | 经 home 别名访问一级目录被拒绝 |
| TestDelete_AgentViaAliasNotRecursiveButDirectIs | 经别名访问的 Agent 目录不递归删除，直接路径可以 |
| TestRename_GrootForbidden | `agents/groot` 禁止改名 |
| TestRename_AgentMdForbidden | `agent.md` 一律禁止改名 |
| TestRename_AgentMcpAndSkillsDirForbidden | 任一 Agent 的 `mcp/`、`skills/` 目录禁止改名 |
| TestRename_AgentsRootForbidden | `agents` 禁止改名 |
| TestRename_NonGrootAgentAllowed | 非 groot 的 Agent 目录可以改名 |
| TestRename_AgentToGrootCaseVariantInvalid | 改名为 groot 的任意大小写返回 `ErrInvalid` |
| TestRename_AgentNameTooLongInvalid | 改名后的 Agent 名超过 31 字符返回 `ErrInvalid` |
| TestDelete_ReadOnlyViaHomeAliasRejected | 经指向 home 的别名删除只读文件返回 `ErrReadOnly` |
| TestRename_ReadOnlySourceViaHomeAliasRejected | 经别名把只读文件改名返回 `ErrReadOnly` |
| TestRename_ReadOnlyTargetViaHomeAliasRejected | 经别名把普通文件改名为只读文件名返回 `ErrReadOnly` |
| TestDeleteRename_OrdinaryFileStillWorks | 普通文件的改名与删除照常成功（直接访问与经别名访问） |
| TestImport_Skill | Skill 目录导入到 `agents/<agent>/skills/<名称>/`，文件落点与返回路径正确 |
| TestImport_MCP | MCP 单文件导入到 `agents/<agent>/mcp/<名称>.json` |
| TestImport_Agent | Agent 目录导入到 `agents/<名称>/`，并补齐 `mcp/`、`skills/` |
| TestImport_Plugin | Plugin 目录导入到 `plugins/<名称>/`，必需文件齐全 |
| TestImport_ExistingTargetConflicts | 导入目标已存在时返回 `ErrExists`，不写入内容 |
| TestImport_SecondCallConflicts | 连续两次导入同一资源，第二次返回冲突 |
| TestImport_CreatesMCPParent | `agents/<agent>/mcp` 不存在时按需创建 |
| TestImport_SkillFrontmatter | 缺 `SKILL.md`、frontmatter 未闭合/YAML 非法/`name` 为空分别拒绝 |
| TestImport_MCPValidation | `type` 非法、活动配置缺 `command`/`baseUrl` 拒绝；非活动配置允许空 `command` |
| TestPlanImport_Errors | 未知类型、空文件集、重复路径、非法段、跨根段、缺必需文件、Plugin 保留名、MCP 非 `.json`/多文件、运行时标识冲突（409）分别拒绝 |
| TestPlanImport_PluginNameNormalizedConflict | 插件名 `-`/`_` 归一化后的重名被拒绝 |
| TestPlanImport_RuntimeIdentifierFromContent | 资源名与内容声明的 `name` 不同且不冲突时成功，落点由资源名决定 |
| TestPlanImport_InvalidExistingIdentifiersIgnored | 已有文件中解析失败的标识不参与重名比较 |
| TestPlanImport_ReadFailure | 读取待导入文件失败按 400 处理 |
| TestPlanImport_Valid | 合法导入计划包含正确的资源名、落点与文件集合 |
| TestImport_FailureLeavesNoTargetOrStaging | 校验或发布失败后不留下暂存目录与目标位置 |
| TestImport_PathIsBothFileAndDir | 同一批路径既是文件又是另一路径的目录前缀时返回 400，目标不存在且无暂存 |
| TestImport_StaleStagingCleaned | 超过 24 小时的 `.groot-import-*` 暂存目录被清理，新暂存目录不受影响 |
| TestResolver_CanUploadFile | 单文件上传允许 mcp、skill 目录、插件目录与普通目录；系统目录与 Agent 结构性目录拒绝 |
| TestResolver_CanUploadDir | 目录上传只允许 `plugins/<name>` 及其子目录 |
| TestResolver_Hidden_PluginInfrastructure | `.sdk`、`.venv`、`_template` 及内部路径按隐藏处理 |
| TestService_List_HidesPluginInfrastructure | 插件基础设施目录不出现在列表中 |
| TestDelete_PluginDirRecursive | 插件目录整体递归删除成功 |
| TestRename_Plugin | 插件目录可改名为合法插件名；非法名与重名拒绝；仅 `-`/`_` 互换允许 |
| TestDelete_AnyAgentDefinitionForbidden | 任一 Agent 的 `agent.md` 禁止删除（含非默认 Agent） |
| TestScaffold_Plugin | Plugin 模板文件齐全，返回 `plugins/<名称>/app/main.py` |
| TestScaffold_PluginRequiresInit | `plugins/` 不存在时新建 Plugin 返回 `ErrPluginsNotInitialized` |
| TestFilesHandler_Import | multipart 字段名解码、成功响应与错误信封映射 |
| TestFilesHandler_DeletePlugin | 删除插件目录的处理器行为 |
| TestFilesHandler_DeletePluginRemovesPermission | 删除插件目录时移除 `plugin.yaml` 的权限键 |
| TestFilesHandler_RenamePluginMigratesPermission | 插件改名时迁移权限键并保留注释 |
| TestFilesHandler_RenamePluginMigratesPermissionNormalizedPaths | 尾随 `/`、`./`、反斜杠等非规范请求路径仍正确迁移权限键 |
| TestFilesHandler_RenamePluginMigratesPermissionCaseVariant | 首段大小写变体（`Plugins/...`）迁移权限键；区分大小写的文件系统跳过 |
| TestFilesHandler_DeletePluginRemovesPermissionNormalizedPaths | 非规范请求路径删除插件目录后仍移除权限键 |
| TestFilesHandler_RenamePluginMalformedPermissionConfig | 权限配置损坏时改名成功且不阻断 |
| TestFilesHandler_ScaffoldPlugin | 新建 Plugin 的处理器响应 |
| TestListAgentDirs_IgnoresDotDirs | `agents/` 下 `.` 开头的目录不会被当作 Agent 加载 |
| TestValidateSyncPath_Plugins | 同步白名单接受 `plugins` 与非排除子路径 |
| TestValidateSyncPath_Rejected | 非白名单根（`env.yaml`、`logs`、`memory`、`cluster`）、`..` 逃逸与空路径被拒；插件基础设施由 `TestValidateSyncPath_Plugins` 覆盖，`models/`、`__pycache__` 等排除项在 diff/ignore 层覆盖 |
| TestResolveLocalPaths_PluginsCategory | `plugins` 作为类别目录展开为直接子项 |
| TestIsIgnoredPath_PluginExclusions | 插件排除项不参与差异比较 |
| TestWalkLocalFiles_SkipsPluginExclusions | 扫描本地文件时跳过插件排除项 |
| TestNeedsRestart_Plugins | `plugins` 下任何变更标记为重启生效 |
| TestResolveSyncPaths_ExplicitPluginsMissing | 本地无 `plugins` 时显式同步范围返回错误 |
| TestResolveSyncPaths_FullSyncSkipsPluginsWhenMissing | 本地无 `plugins` 时全量同步跳过插件资源 |
| TestPush_FullSyncWithoutPluginsKeepsRemoteRecords | 本地无 `plugins` 时推送不删除数据库中的插件记录 |
| TestMigratePermission_RenamesKeyAndKeepsComments | 插件改名迁移权限键并保留 `plugin.yaml` 注释 |
| TestMigratePermission_MissingFileOrKey | 权限配置文件或键缺失时跳过迁移 |
| TestMigratePermission_MalformedConfig | 权限配置损坏时跳过并记日志，不阻断改名 |
| TestMigratePermission_ExistingNewKeyWins | 新名称已有权限键时以已有键为准 |
| TestRemovePermission | 删除插件时移除权限键 |
| TestValidPluginName | 插件名规则：小写字母或数字开头，仅小写字母、数字、下划线、连字符，拒绝 `healthz` |
| TestValidateNewPluginName | 新建插件检查格式、保留名与重名 |
| TestPluginNameConflicts_ExceptSource | 重名检查排除当前插件自身，允许只改变 `-`/`_` 的改名 |

#### 1.20.13 Skill 工具（`internal/agent/skill_middleware_test.go`）

| 用例 | 覆盖点 |
|------|--------|
| TestBuildSkillMiddleware_NilBackend | backend 为 nil 时不构建中间件 |
| TestBuildSkillMiddleware_EmptySkills | 无 Skill 时描述不出现 pdf/xlsx，未知名称返回可纠正结果 |
| TestBuildSkillMiddleware_ListsSkills | 工具描述列出真实 Skill、参数枚举为名单、已知 Skill 返回正文 |
| TestPortableSkillDir | 便携化规则：空目录、相对路径原样、家目录写作 `~`、Groot 工作目录写作 `$GROOT_HOME`、同前缀兄弟目录与父目录不误判、归不进去的绝对路径返回空串 |
| TestSkillToolContent_KnownSkill | 已知 Skill 的结果为启动行 + `~` 开头的 Base directory + 空行 + 正文，不含宿主机绝对路径 |
| TestSkillToolContent_OmitsBaseDir | 目录为空或无法便携化（含未知 Skill）时省略 Base directory 行，正文完整 |
| TestBuildSkillMiddleware_BaseDirectoryIsPortable | 端到端调用 skill 工具，结果不含宿主机绝对路径且带 `~/...` 目录 |
| TestBuildSkillMiddleware_DescriptionMentionsPortableRoots | 工具描述说明 `~` 与 `$GROOT_HOME` 前缀 |

#### 1.20.14 工具结果宿主机路径脱敏（`internal/agent/hostpath_mask_test.go`、`engine_test.go`）

| 用例 | 覆盖点 |
|------|--------|
| TestReplacePathRoot | 边界替换：家目录与 Groot 工作目录前缀、恰好是根、多次出现、引号/换行/反斜杠边界、同前缀兄弟用户与 `.bak` 路径不误伤、空根/斜杠根/相对根不处理、无命中保持原样、http(s) 链接内多次出现不拆断链接 |
| TestMaskHostPaths | `GROOT_HOME` 未设置时落在家目录规则（`~/.groot/...`）；`GROOT_HOME` 在家目录外时写作 `$GROOT_HOME/...`；`file://` 链接仍脱敏；无路径文本、http(s) 链接内同名子串与同前缀兄弟路径保持原样 |
| TestMaskHostPaths_NoAbsoluteRootLeft | 脱敏后的文本不再包含家目录与 Groot 工作目录的绝对前缀 |
| TestEngine_ToolResultMasksHostPaths | 工具结果在写出前统一脱敏，事件内容不含 `/Users/...` 或 `GROOT_HOME` 绝对路径 |
| TestEngine_ErrorEnvelopeMasksHostPaths | 错误信封的 `message` 同步脱敏，步骤错误信息呈现为 `~` 形式且 `isError` 保持不变 |

### 1.21 实例对话计数与按需实时监控自动化测试

实现与测试位于 `internal/monitoring/`、`internal/api/handler/monitoring_local_test.go`、`internal/api/monitoring_integration_test.go`、`internal/api/router_test.go`、`internal/agent/`、`internal/api/handler/chat_test.go`、`internal/api/handler/session_test.go`、`internal/db/migrate_test.go` 与 `internal/repo/repofactory/factory_test.go`。以下为现有自动化测试的覆盖清单，不等同于真实多主机、浏览器或其他操作系统已实测。

| 测试范围 | 覆盖点 |
|---------|-------|
| 对话计数 | `TestRuntimeState_ActiveChatCountExcludesDeletePlaceholder` 验证处理中排除删除占位而 `RunningCount` 保留；`TestRuntimeState_CompletedChatCountStartsAtZeroAndAccumulatesAtomically` 验证并发不丢失和新进程计数为零；`TestExecutor_ExecuteMarksEveryTerminalStatusExactlyOnce` 验证成功、失败、取消、未知执行者、真实执行后的保存失败恰好 +1，nil runtime 不触碰共享计数；`TestChatHandler_ActiveChatCountAroundExecution` 等验证执行前注册、清理归零、并发冲突和校验失败不计数；`TestDeleteSession_PlaceholderDoesNotAffectChatCounters` 在真实 SQLite 删除边界观察占位存续期间的处理中/已结束/运行数及删除后的清理。 |
| CPU 与系统采样 | `TestCPUPercentBetween` 覆盖首次无基线、计数差值、回退、除零、NaN/Inf 和越界，未知不写成 0；主机采样覆盖逻辑核心数、物理内存、独立字段失败与非法计数器；进程采样只读取指定工作进程 PID 的 RSS。`TestGopsutilSamplerRealSmoke`、`TestGopsutilSamplerRealUnknownProcess` 仅在当前运行平台实测。 |
| Darwin 进程读取 | `TestDarwinProcessReaderChecksResultAndPreservesZero`、`TestCheckedProcPidInfoResolvesLibcOnce`、`TestDarwinProcessReaderHonorsCanceledContext` 等覆盖受检查的 `proc_pidinfo` 返回、合法零 RSS、libc 解析缓存与取消；`TestDarwinProcessReaderMatchesGopsutilForCurrentProcess` 与真实 gopsutil 对照；失败注入不冒充跨平台真实失败系统调用。 |
| 本机按需快照 | `TestLocalSnapshot_FirstCPUUnknownAndAllFieldsPresent` 验证字段、身份、计数和首轮 CPU null；`TestLocalSnapshot_SecondCPUAndZeroCounts` 用固定计数验证第二次 25% 与合法零值；部分失败保留其他字段且不伪造 0；并发调用单飞、500ms 短缓存、取消等待者不取消共享采样、失败结果不缓存、内部超时保留采样门直至不配合的 OS 读取返回、取消计数读取不破坏 CPU 基线。`TestLocalSnapshot_RejectsInvalidIdentityBeforeSamplingAndDoesNotCache` 验证空身份、129 字节及多字节超限身份在主机/进程 OS 读取前失败、错误不含原值/密钥且连续两次不命中失败缓存。没有 Collector 循环；并发重试配置由测试夹具互斥保护。 |
| HMAC 与密钥轮换 | `TestSignAndVerifyLocalRequest` 使用独立计算的签名覆盖固定请求串、当前/上一密钥、±30 秒边界、错误身份/路径/时间戳/签名/空密钥；`TestRotatingSecretProvider_PreviousExpiresAfter60Seconds` 验证最近一个旧密钥不足 60 秒、60 秒到期、稳定读取不续期、有有效缓存时读配置失败仍返回密钥且 err=nil、无缓存错误透传、空配置不擦除可用缓存；并发轮换由 `-race` 覆盖。 |
| 远端 HTTP 客户端 | `TestHTTPRemoteClient_ValidResponseSignedAndNoCookies` 验证签名、路径与无 Cookie；表驱动拒绝错误身份、空/超长主机身份、负计数、负/超 int64 字节、非法百分比、非 200、非 JSON、尾随数据、超过 64 KiB；null 与零计数合法；不跟随重定向；拒绝 scheme/路径/Query/用户信息/端口混入，接受合法 IPv6/DNS；请求超时和密钥错误只返回目标查询错误；`TestHTTPRemoteClient_UsesDirectNoProxyTransport` 验证内部传输使用显式无代理 transport 与有界拨号/响应头超时。`TestLocalProducerToHTTPRemoteClient_HostIdentityByteBoundaries` 使用真实 LocalSampler、实际 HTTP 端点与 HTTPRemoteClient，验证 ASCII/多字节恰好 128 字节的 `host_id`/`hostname` 被接受，129 字节由本机生产者提前拒绝且不采样。 |
| 聚合与部分失败 | `TestOverview_SelfSamplePrioritizedBeforeBlockedRemotes` 验证当前实例优先调度，慢远端占满 worker 时本机仍会采样；Overview 测试覆盖本机直采不发 HTTP、成员只读一次、成员读取错误为全局错误、本机失败只影响自身、最多 8 并行、远端 1.5 秒及整轮 2 秒（含成员读取）、故障不级联取消、排队取消仍保留成员；同机最新样本和 regID 决胜、失败成员进入待确认组且不继承主机总量、计数与占内存比例、当前主机/主机名/RSS 排序、空数组、父 context 取消返回部分结果、无 stale 状态、失败日志限频及脱敏。本机无效主机身份复用同一错误隔离路径：该成员不可用并进入待确认组，其他健康成员继续成功；不截断身份，也不以其他主机身份替代。 |
| API、路由与真实 Hertz 传输 | Handler 测试覆盖 HMAC-only local、Cookie/API Key 不足、错误/空密钥、采样错误统一信封及 overview 成功/self/空快照/全局 500；`TestMonitoringOverview_Unauthorized_Returns401` 验证 overview 登录保护。`TestMonitoringRoutes_LocalAndOverviewEndToEnd` 使用 OS TCP listener 验证 local HMAC 与 overview Cookie 边界；`TestMonitoringOverview_QueriesRemoteInstanceOverHTTP` 验证真实签名远端快照和本机直采；`TestMonitoringOverview_HangingPeerUnavailableWithinTwoSeconds` 验证挂起节点不可用、健康节点不受影响。测试服务器以 unsigned local 的 401 作 HTTP readiness，并通过 Hertz `SetCustomSignalWaiter` 传递真实 Run 错误、受控结束 Spin。 |
| 无指标表/仓储 | `TestDDLStatements_NoInstanceMetrics` 验证三方言 DDL 不含 `instance_metrics`；`TestMigrate_FreshDBHasNoInstanceMetricsTable` 在真实 SQLite 新库验证无该表；`TestNewRepos_NoMetricRepository` 验证工厂不再装配指标仓储。既有用户表不做 drop/migration。 |
| Darwin 实机指标交叉验证 | `TestRealLocalSnapshotIntegration` 组合真实 LocalSampler，验证首轮 CPU null、后续合法百分比、身份与计数、时间推进且无指标仓储/采集器；`real_system_validation_test.go` 对照 `sysctl`、稳定辅助进程的 `ps`、`vm_stat` 和 `top`，并验证受控负载下 CPU 区间响应；`darwin_memory_reference_test.go` 用直接 Mach `host_statistics` 前后快照核对 free/active/inactive/wired 页字段、页大小和 Used/Available 公式；`real_rss_growth_validation_test.go` 让辅助进程真实触碰 64MiB 后再分配 128MiB，RSS 前后均与 `ps` 一致且增量在目标 ±8MiB。CPU/动态内存是区间验证，不声称跨进程同刻精确等值。 |

#### 1.21.1 可执行前端轮询、空值、表格、警告、工具栏与布局测试（26 项）

`web/src/components/monitoring/monitoring.test.ts` 是保留在仓库中的 TypeScript 可执行测试源码，不引入新的测试框架。使用现有 esbuild 加 `--loader:.vue=text --packages=external` 打包后用 Node 执行；`web` 的 `npm run build` 另做 Vue/TypeScript 类型检查，类型检查本身不等于以下 26 项已运行。

| 序号 | 测试源码中的用例 | 验证点 |
|----|------------------|-------|
| 1 | start loads immediately, then polls once per interval | 打开立即加载，之后每 3 秒轮询 |
| 2 | an in-flight load prevents overlapping polls and schedules from settlement | 在途请求不叠加，完成后才安排下一轮 |
| 3 | refresh reuses the in-flight request and stopped refresh starts no load | 手动刷新复用在途请求，关闭后不发起请求 |
| 4 | hidden documents pause and visibility restores immediate refresh and polling | 页面隐藏暂停，恢复可见立即刷新并恢复轮询 |
| 5 | repeated start is idempotent and dispose prevents restart and late snapshots | 重复 start 幂等，dispose 阻止重启和迟到快照 |
| 6 | a failed refresh leaves the last successful snapshot unchanged | 刷新失败保留上次成功快照 |
| 7 | late response from a stopped controller cannot overwrite a reopened snapshot | 关闭前的迟到响应不覆盖重新打开后的快照 |
| 8 | a rejected auto refresh does not escape and retries on schedule | 自动刷新拒绝不产生未处理异常，并按计划重试 |
| 9 | a stale rejection after close cannot escape as an unhandled rejection | 关闭后的迟到拒绝不会泄漏为未处理异常 |
| 10 | hide/show serializes requests, discards stale data, then refreshes immediately | 隐藏/显示串行化请求、丢弃旧结果并立即刷新 |
| 11 | old settlement cannot clear a newer physical request lock or reapply stale data | 旧请求结束不能清除新请求锁或重放旧数据 |
| 12 | stale rejection followed by visible refresh preserves existing snapshot | 旧拒绝后可见性刷新仍保留现有快照 |
| 13 | nullable formatting preserves zero and returns null for missing metrics | NULL 显示未知且合法的 0 不丢失 |
| 14 | NULL RSS instance availability depends only on status and preserves sample presentation | 仅 unavailable 隐藏样本；不再有 fresh/stale 过期提示 |
| 15 | instanceSamplePresentation shows numeric zero and positive chat counts as visible strings | 处理中/已结束的 0 与正数显示为数字文本 |
| 16 | unavailable instances show — for chat counts regardless of backend values | 查询失败实例的计数显示 `—` |
| 17 | workspace controls render exactly one real icon with the panel in its required position | 实际编译并 SSR 渲染 ChatView、PanelIcon 与 FilePanel，验证日志 → 监控 → 工作空间顺序、展开时顶部仅日志 → 监控且全页仅一个工作空间入口 |
| 18 | monitoring dialog height follows only the viewport and scrolls overflowing content | 高度仅随视口变化，桌面上下 50px、窄屏上下 16px；主体可收缩并纵向滚动 |
| 19 | MonitoringModal uses a 3000ms polling interval | 弹窗控制器周期为 3000ms |
| 20 | MonitoringModal column headers match the required chat-count table | 表头为实例/角色/PID/RSS/占总内存/处理中/已结束/状态 |
| 21 | MonitoringModal renders chat count cells and no stale-warning branch | 正常/查询失败计数单元格和无 stale 警告分支 |
| 22 | monitoring auto-refresh copy reflects a 3 second cadence in zh-cn and en | 中英文自动刷新说明均为 3 秒 |
| 23 | monitoring i18n exposes active/completed chat labels with dialogue-specific help | 中英文标签与只统计顶层对话的帮助文案 |
| 24 | monitoring status i18n maps fresh to normal and unavailable to query failed | 状态显示正常/查询失败 |
| 25 | MonitoringModal SSR renders chat count columns with normal and query failed statuses | 真实 SFC 编译与 SSR 验证列顺序、角色/PID、数值计数、正常/查询失败和无 stale |
| 26 | MonitoringModal SSR surfaces the refresh-failure warning and last-success time while keeping the previous snapshot | 真实 SSR 验证 `role=alert` 警告、上次成功时间与保留快照；正常状态无警告 |


#### 1.21.2 Agent 卡片模型展示测试（7 项）

设计文档 `docs/superpowers/specs/2026-12-10-agent-card-model-display-design.md`。`web/src/components/settings/agentModel.test.ts` 沿用现有可执行 TypeScript 测试方式，不引入新测试框架；通过现有 esbuild 加 `--loader:.vue=text` 打包后使用 Node 执行，`npm --prefix web run build` 负责 Vue 与 TypeScript 类型检查。

| 测试源码中的用例 | 验证点 |
|-----------------|-------|
| configured model takes precedence over the default model | Agent 显式配置的模型优先于默认对话模型 |
| default model is used when the agent model is empty | Agent 未配置模型时显示默认对话模型 |
| localized not-configured text is used when both models are empty | Agent 模型与默认对话模型均为空时显示本地化“未配置”文案 |
| explicit agent model does not use the default model source | Agent 显式配置模型时不显示“默认”来源标签 |
| empty agent model with a default model uses the default model source | Agent 未配置模型且存在默认对话模型时显示“默认”来源标签 |
| empty agent model without a default model does not use the default model source | Agent 模型与默认对话模型均为空时不显示“默认”来源标签 |
| agent card uses the shared model text with ellipsis and no repeated name row | 卡片原重复名称位置显示模型；文本与 `title` 共用回落逻辑；长名称单行省略，模型文本优先收缩、灰色“默认”标签保持可见；不再显示重复的 Agent 名称 |

---

### 1.22 Agent 运行时错误处理测试

设计文档 `docs/superpowers/specs/agent-error-handling-design.md`。

#### 1.22.1 工具错误信封（`internal/toolerr/toolerr_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestNew_JSONRoundTrip | 信封类型固定为 `groot_tool_error`，code/message/detail 经 JSON 往返一致 |
| TestNew_TruncatesDetail | detail 超过 4096 字符时按 rune 截断并追加「…（已截断）」标注，中文不被切坏 |
| TestParse_RejectsForeignJSON | 普通 JSON、缺少 type/code 的 JSON 均不识别为信封 |

#### 1.22.2 请求级熔断与配置（`internal/mcp/breaker_test.go`、`internal/mcp/config_test.go`、`internal/mcp/manager_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestRequestState_BreakerLifecycle | 连续失败达到阈值后打开，打开后 `IsOpen` 为真 |
| TestRequestState_SuccessResetsConsecutive | 一次成功清零连续失败计数 |
| TestRequestState_ZeroThresholdNeverOpens | 阈值为 0 时不熔断 |
| TestRequestState_ScopedByContextAndMCP | 熔断状态按请求上下文与 MCP 名隔离 |
| TestRequestState_NilSafe | 无状态与 nil 接收者安全 |
| TestMCPConfig_Defaults | `timeout_seconds` 缺省 60、`error_policy` 缺省 `report`、`max_consecutive_failures` 缺省 2 |
| TestMCPConfig_ExplicitZeroDisablesBreaker | 显式 0 关闭熔断，区别于缺省 2 |
| TestMCPConfig_Validate | 非法超时、策略与负阈值被拒绝 |
| TestManager_InvalidErrorPolicyIsolation | 非法 `error_policy` 只记录该 MCP 的发现错误，不影响其他 MCP |

#### 1.22.3 MCP 工具适配层（`internal/mcp/tool_test.go`、`manager_e2e_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestMCPTool_Success | 成功调用原样返回结果 JSON |
| TestMCPTool_IsErrorEnvelope | `result.IsError` 映射为 `tool_execution_error` 信封，不计入熔断 |
| TestMCPTool_TransportError | 其他传输错误映射为 `tool_unavailable` |
| TestMCPTool_Timeout | 单次调用超时返回 `tool_timeout`，不拖死请求 |
| TestMCPTool_RequestCanceled | 请求已取消时返回 ctx error，不产生信封 |
| TestMCPTool_ToolNotFound | 协议错误表明工具不存在时返回 `tool_not_found` 并附可用工具清单，不计入熔断 |
| TestMCPTool_MalformedArguments | 入参不是合法 JSON 时返回 `tool_arguments_invalid` 信封，不访问 Server，不计入熔断（阈值 1 时熔断仍关闭） |
| TestMCPTool_InvalidParamsArguments | Server 以 `mcp.ErrInvalidParams` 拒绝参数时同样返回 `tool_arguments_invalid`，不计入熔断 |
| TestMCPTool_BreakerOpensAndShortCircuits | 达到阈值后后续调用直接返回 `tool_unavailable`，不再访问 Server |
| TestMCPTool_AbortPolicy | `error_policy=abort` 时返回 `*AbortError`（携带 code 与工具名；测试断言 code），不产生结果 |
| TestMCPTool_LogsStructuredFields | 失败日志级别 ERROR，字段含 `session_id`、`chat_id`（空串）、`mcp_name`、`tool_name`、`code`、`duration_ms`；会话 logger 由 ctx 注入 |
| TestIsToolNotFound | `ErrMethodNotFound`、含 not found/unknown tool 的 `ErrInvalidParams` 判为工具不存在；单独 `ErrInvalidParams` 不算 |
| TestManager_AllowlistFiltersAvailableTools | 配置白名单时，`tool_not_found` 提示携带的可用工具清单只含放行的工具 |
| TestManager_Load_StdioInvokeThroughOwnAdapter | stdio 端到端：自有适配层可真实调用工具 |

#### 1.22.4 终止分类与引擎（`internal/agent/run_error_test.go`、`engine_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestClassifyTermination | 类型判定优先：取消、abort、单步超时、最大步数、Agent/模型不可用、上下文超限、LLM 不可用、其余兜底 `execution_error` |
| TestClassifyTermination_Cancelled | 请求 ctx 已取消或错误链含 `context.Canceled` 时返回 nil，按取消处理 |
| TestIsMaxIterations | 任意层级包装的 `ErrExceedMaxIterations` 均识别 |
| TestEngine_MCPEnvelopeMarksStepFailed | 工具结果命中错误信封时步骤记为 `failed`，工具结果 `error=true` |
| TestEngine_ForeignJSONToolResultIsNotFailed | 非信封 JSON 工具结果不误判为失败 |
| TestEngine_EnvelopeLogCarriesCodeAndToolName | 错误信封日志为 WARN，携带 `code`、`tool_name`、`chat_id` |
| TestEngine_AbortErrorTerminatesWithCode | abort 错误终止本轮，日志携带 `code`、`chat_id`、`agent_name`、`tool_name`，未结束步骤置为失败 |

#### 1.22.5 执行器与委派（`internal/agent/executor_test.go`、`delegation_test.go`、`agent_build_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestExecutor_ErrorEventCarriesCode | 终止类错误通过 error 事件下发对应 code 与面向用户文案 |
| TestExecutor_MaxIterationsKeepsPartialContent | 最大步数耗尽时失败轮次保留已产出正文 |
| TestExecutor_EngineCancelledPersistsCancelled | 请求 ctx 仍存活但引擎报告 Cancelled 时落 `cancelled`，不写 error 事件、不落空 completed |
| TestDelegation_InvalidJSONReturnsToolResult | `call_agent` 入参不是合法 JSON 时返回 `tool_arguments_invalid` 工具结果，父执行继续 |
| TestDelegation_ChildMaxIterationsReturnsPartial | 子执行最大步数耗尽转为 `delegation_*` 工具结果，父执行继续 |
| TestDelegation_ChildMaxIterationsKeepsPartialContent | 子执行部分正文以「未完成」标注随工具结果返回 |
| TestNewUnknownToolsHandler_ReturnsAvailableList | 未知工具纠正以 `tool_not_found` 信封返回，message 保留纠正文案与可用工具清单，detail 为原始工具名 |
| TestNewUnknownToolsHandler_CanceledContextReturnsErr | ctx 已取消时优先返回 ctx error |

#### 1.22.6 接口与日志字段（`internal/api/handler/chat_test.go`、`internal/agent/sse_test.go`）

| 测试函数 | 测试内容 |
|---------|---------|
| TestChatHandler_NonStreamErrorHasCode | 非流式失败时 `message.error` 同时带面向用户文案与错误码 `execution_error` |
| TestChatHandler_StreamErrorAfterHeader | 流已开始后失败仍以 error 事件（含 code）与 `[DONE]` 结束 |
| TestChatHandler_NonStreamPanicReturnsGenericError | 执行器 panic 时客户端只看到通用失败文案与 `execution_error`，panic 细节不进入响应 |
| TestSSEWriter_WriteErrorCode | SSE error 事件的 `error.code` 与 `error.message` 按入参下发 |
| TestSSEWriter_ErrorUsesAPIErrorAndEnvelope | error 事件沿用 OpenAI 兼容信封结构 |

开启字段断言的两处日志：`TestMCPTool_LogsStructuredFields`（MCP 调用日志）与 `TestEngine_EnvelopeLogCarriesCodeAndToolName`（工具错误信封日志）。

---

## 二、系统测试（Python）

位于 `tests/python/` 目录，使用 pytest 框架。

### 2.1 API 端点测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestChatAPI | test_api_endpoints.py | 聊天 API 基础功能；TC-001 末尾事件为 usage，其前一个为 finish |
| TestDeleteChatAPI | test_api_endpoints.py | 删除聊天 API |
| TestChatStatusAPI | test_api_endpoints.py | 聊天状态 API |
| TestChatDetailAPI | test_api_endpoints.py | 聊天详情 API |
| TestSessionDetailAPI | test_api_endpoints.py | 会话详情 API |
| TestSessionHistoryAPI | test_api_endpoints.py | 会话历史 API |
| TestHealthAPI | test_api_endpoints.py | 健康检查 API |
| TestSkillsAPI | test_api_endpoints.py | 技能列表 API |
| TestToolsAPI | test_api_endpoints.py | 工具列表 API |
| TestAPIResponseFormat | test_api_endpoints.py | API 响应格式验证 |

### 2.2 附件测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestAttachmentBasic | test_attachments.py | 附件基础功能 |
| TestAttachmentLimits | test_attachments.py | 附件限制（大小、数量） |
| TestAttachmentErrors | test_attachments.py | 附件错误处理 |
| TestAttachmentFilenameSafety | test_attachments.py | 文件名安全性 |
| TestAttachmentStorage | test_attachments.py | 附件存储 |

### 2.3 认证测试

认证机制：JWT API Key（HS256 签名），认证始终开启；API Key 通过 Web 端点
（`POST /web/apikeys`）创建并保存在数据库，请求时放在 `X-API-Key` 请求头。
无 Key / 无效 Key / 已删除 Key → 401；权限不足 → 403；`/web/health` 免认证。

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestAuthenticationBasic | test_authentication.py | 基础认证（无/无效/空 Key → 401，有效 Key 放行） |
| TestAuthenticationAllAPIs | test_authentication.py | 所有业务 API 强制认证（无 Key → 401） |
| TestHealthNoAuth | test_authentication.py | 健康检查免认证 |
| TestPermissionSystem | test_authentication.py | 权限点校验（chat/status 受限 Key → 403，all Key 全通） |
| TestKeyRevocation | test_authentication.py | API Key 删除即吊销（删除后原 token → 401） |

### 2.4 CLI 参数测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestCommandLineArgs | test_cli_args.py | 命令行参数 |
| TestEnvironmentVariables | test_cli_args.py | 环境变量配置 |
| TestConfigPriority | test_cli_args.py | 配置优先级 |

### 2.5 错误处理测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestErrorResponseFormat | test_errors.py | 错误响应格式 |
| TestErrorCodeList | test_errors.py | 错误码列表 |
| TestSSEErrorHandling | test_errors.py | SSE 错误处理 |
| TestErrorRecovery | test_errors.py | 错误恢复 |
| TestErrorFields | test_errors.py | 错误字段验证 |

### 2.6 热加载测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestGrootMdRuntimeEdits | test_groot_md.py | 服务运行期间对 `agents/groot/agent.md` 写入、修改、删除、不存在、清空、写入大内容后，对话请求返回 200 并能读完 SSE 流（TC-GROOTMD-001～006）。`agent.md` 在启动时加载，这些改动重启后才生效；用例只断言服务可用，groot 按启动时加载的定义执行 |
| TestGrootMdPosition | test_groot_md.py | 运行期间写入含特征标记的 `agent.md` 后，带请求内容的对话返回 200（TC-GROOTMD-007）。正文与请求 prompt 的先后顺序由单元测试 `TestBuild_SystemPromptOrder` 覆盖 |
| TestGrootMdMultipleChanges | test_groot_md.py | 运行期间快速多次修改后对话返回 200（TC-GROOTMD-008） |
| TestGrootMdSpecialCases | test_groot_md.py | 运行期间写入含 YAML frontmatter、含代码块的 `agent.md` 后对话返回 200（TC-GROOTMD-009～010） |
| TestSkillsHotReload | test_hot_reload.py | 技能热加载 |
| TestSkillFormat | test_hot_reload.py | 技能格式验证 |

### 2.7 ID 格式测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestSessionIdFormat | test_id_formats.py | Session ID 格式 |
| TestChatIdFormat | test_id_formats.py | Chat ID 格式：`{YYYYMMDDHHMMSSmmm}_{后缀}`，后缀为 4 位 `0-9a-z`，固定 22 个字符，无 `chat_` 前缀（TC-ID-005、TC-ID-006）；每轮对话的 `chat_id` 不同（TC-ID-007） |
| TestStepIdFormat | test_id_formats.py | Step ID 格式 |
| TestNestingLevel | test_id_formats.py | 嵌套层级 |
| TestIDGenerationUniqueness | test_id_formats.py | ID 生成唯一性 |

### 2.8 日志测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestLogFormat | test_logging.py | 日志格式 |
| TestLogLevels | test_logging.py | 日志级别 |
| TestLogEvents | test_logging.py | 日志事件 |
| TestLogRetention | test_logging.py | 日志保留 |
| TestLogOutput | test_logging.py | 日志输出 |

### 2.9 记忆系统测试

会话记忆已入库（`{GROOT_HOME}/groot.db` 的会话/聊天记录表），不再有
`memory/` 目录；用例通过 API（/sess 系列）验证记录结构与状态流转。

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestSessionHistoryFormat | test_memory.py | 会话历史响应结构（入库后经 API 读取） |
| TestChatRecordFormat | test_memory.py | 聊天记录字段结构 |
| TestSessionIDFormat | test_memory.py | session_id 格式（时间戳_随机） |
| TestMemoryRoundTracking | test_memory.py | 轮次追踪 |
| TestMemoryStatusTracking | test_memory.py | 状态追踪 |

### 2.10 路径配置测试

`agents/`（每个 Agent 一个子目录，含 `agent.md`、`skills/`、`mcp/`）为固定目录，仅日志目录等少数路径可配置。默认 Agent 的目录 `agents/groot/` 缺失时由服务启动自动创建。

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestFixedDirectoryConfig | test_path_config.py | 固定目录（`agents/groot/skills`、`agents/groot/mcp` 位于 GROOT_HOME 下，不可配置） |
| TestConfigurableDirectoryConfig | test_path_config.py | 可配置目录项 |
| TestAbsolutePathConfig | test_path_config.py | 绝对路径配置 |
| TestDirectoryAutoCreation | test_path_config.py | 目录自动创建 |
| TestPathConfigIntegration | test_path_config.py | 路径配置集成 |

### 2.11 性能测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestTimeout | test_performance.py | 超时性能 |
| TestLLMPerformance | test_performance.py | LLM 性能 |
| TestMCPPerformance | test_performance.py | MCP 性能 |
| TestReActLimits | test_performance.py | ReAct 限制 |
| TestConcurrency | test_performance.py | 并发性能 |
| TestResourceUsage | test_performance.py | 资源使用 |

### 2.12 真实 LLM 测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestRealLLMBasic | test_real_llm.py | 真实 LLM 基础 |
| TestRealLLMMultiRound | test_real_llm.py | 多轮对话 |
| TestRealLLMToolCall | test_real_llm.py | 工具调用 |
| TestRealLLMComplexTasks | test_real_llm.py | 复杂任务 |
| TestRealLLMErrorHandling | test_real_llm.py | 错误处理 |
| TestRealLLMPerformance | test_real_llm.py | 性能测试 |
| TestRealLLMHistory | test_real_llm.py | 历史记录 |
| TestRealLLMSSEReliability | test_real_llm.py | SSE 可靠性；TC-REAL-017 末尾事件为 usage，其前一个为 finish |

### 2.13 运行状态测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestRuntimeStateBasic | test_runtime_state.py | 运行状态基础 |
| TestRuntimeStateProgress | test_runtime_state.py | 进度追踪 |
| TestRuntimeStateCancel | test_runtime_state.py | 取消机制 |
| TestRuntimeStateMemoryIntegration | test_runtime_state.py | 记忆集成 |
| TestRuntimeStateRunningCount | test_runtime_state.py | 运行计数 |
| TestRuntimeStateActiveChatFields | test_runtime_state.py | 活动聊天字段 |

### 2.14 语音转录与合成测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestTranscriptionErrors | test_transcription.py | 缺文件、扩展名、显式指定不存在的模型（400 invalid_model，不回落默认语音模型）、超大文件、未鉴权 |
| TestTranscriptionSuccess | test_transcription.py | 真实模型转录（需 GROOT_VOICE_MODEL） |
| TestVoiceSettings | test_voice_settings.py | `GET /web/settings/voice` 响应体只含 model、auto_send；清空 model 保存成功且回读为空串；不存在的模型 400 invalid_model 且消息含模型名；非法 JSON 400 invalid_request；未登录 401 |
| TestSpeechErrors | test_speech.py | `POST /audio/speech` 未鉴权 401、非法 JSON、input 空白、不支持的 response_format（均 400 invalid_request）、显式指定不存在的模型（400 invalid_model，不回落默认 TTS 模型） |
| TestSpeechSuccess | test_speech.py | 真实模型合成 mp3（需 GROOT_TTS_MODEL）：200、Content-Type 以 audio/ 开头、音频非空、X-Model-Name 为所用模型 |
| TestSpeechSettings | test_speech_settings.py | `GET /web/settings/speech` 响应体恰为 voice / instructions 两个键；PUT 回读裁剪空白；voice 超过 64 字符、instructions 超过 500 字符 400 invalid_request 且不写入；已废弃的 speaker / language / instruct 字段被忽略；非法 JSON 400 invalid_request；未登录 401 |

### 2.15 安全测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestFileOperationsSecurity | test_security.py | 文件操作安全 |
| TestHTTPRequestSecurity | test_security.py | HTTP 请求安全 |
| TestCodeExecutionSecurity | test_security.py | 代码执行安全 |
| TestAttachmentSecurity | test_security.py | 附件安全 |
| TestAuthenticationSecurity | test_security.py | 认证安全 |
| TestInputValidation | test_security.py | 输入验证 |

### 2.16 SSE 流测试

`POST /chat` 的 SSE 以 OpenAI `chat.completion.chunk` 外层结构输出（见
`docs/superpowers/specs/2026-10-20-openai-sse-format-design.md`）。
`conftest.SSEClient.flatten_chunk` 将每条 chunk 摊平为 `choices[0].delta`
（附 `finish_reason`）或 `{"event":"error","message":...,"error":{...}}`，
`choices:[]` 且 `usage` 非 null 的 chunk 摊平为 `{"event":"usage","usage":{...}}`，
`events[i]["data"]` 为摊平对象、`events[i]["raw"]` 为原始 chunk；
`test_multimodal.parse_sse_stream` 复用同一摊平函数。

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestSSEClientFlatten | test_sse_events.py | `SSEClient.flatten_chunk` 单元断言（不依赖服务器）：message / finish / 带 agent_name 的 finish / error 透传 / tool_result / 无 choices 原样返回 / `_parse_events` 保留 raw/ 空 choices 原样返回（TC-SSE-FLAT-001～008）/ usage chunk 摊平为 `{"event":"usage","usage":{...}}`（TC-SSE-FLAT-009） |
| TestSSEEventOrder | test_sse_events.py | SSE 事件顺序；TC-SSE-001/003 末尾事件为 usage，其前一个为 finish |
| TestSSEEventFields | test_sse_events.py | SSE 事件字段；TC-SSE-030 原始 chunk 外层字段（object/id=X-Chat-ID/created 为 int 且全流一致/model 非空/choices[0].index=0）；TC-SSE-031 error 为终态（error 之后不再出现含 choices 的事件，无 error 时自然通过） |
| TestSSEUsageEvent | test_sse_events.py | TC-SSE-040 usage 事件：choices 为 []、usage 三字段均为非负 int 且 total == prompt + completion、位于 [DONE] 前且在最后一个 finish 之后 |
| TestSSECancelledEvent | test_sse_events.py | SSE 取消事件；TC-SSE-016 error 分支断言调整为摊平后 `event=="error" and "message" in data`，并断言 `raw` 不含 choices、含 error |
| TestSSEMultipleRounds | test_sse_events.py | SSE 多轮 |
| TestSSEFlowIntegrity | test_sse_events.py | SSE 流完整性 |

### 2.17 SSE 流程测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestSSEFlowIntegrity | test_sse_flow.py | SSE 流完整性；TC-Flow-003 末尾事件为 usage，其前一个为 finish |
| TestSSEToolCallStrict | test_sse_flow.py | SSE 工具调用严格验证 |
| TestSSEStreamingOutput | test_sse_flow.py | SSE 流式输出 |
| TestSSEPrintDebug | test_sse_flow.py | SSE 调试输出；TC-Debug-001 末尾事件为 usage 或 error |

### 2.19 补充测试

（LLM 错误、MCP 工具错误、技能错误、优雅关闭、配置热更新边界、多模型配置、
权限边界、取消机制等历史用例已随对应功能裁剪/迁移删除，现存清单如下。）

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestMCPConnectionTypes | test_supplementary.py | MCP 连接类型 |
| TestSkillsDependencies | test_supplementary.py | 技能依赖 |
| TestPromptValidation | test_supplementary.py | Prompt 验证 |
| TestHealthDetailedChecks | test_supplementary.py | 健康检查详细（llm/mcp/skills/memory/uptime/environment 块） |
| TestWebEndpointAccess | test_supplementary.py | Web 端点访问控制 |
| TestReActExecutionDetails | test_supplementary.py | ReAct 执行详细 |
| TestSessionHandlingDetails | test_supplementary.py | 会话处理详细 |
| TestMetricsInHealth | test_supplementary.py | 健康检查指标 |

### 2.20 集群管理系统测试

位于 `tests/python/test_cluster.py`。成员注册已入库：多实例共享同一
GROOT_HOME 的 `{GROOT_HOME}/groot.db` 的 `cluster_members` 表
（SQLite WAL + busy_timeout 支持同机多进程读写）。

| 测试类 | 测试函数 | 测试内容 |
|-------|---------|---------|
| TestSingleInstance | test_single_instance_becomes_leader | 单实例启动自动成为 leader |
| TestSingleInstance | test_registration_record_format | 注册记录格式验证（reg_id/role/host/port/pid） |
| TestDualInstance | test_second_instance_becomes_follower | 第二个实例成为 follower |
| TestDualInstance | test_first_instance_is_leader | 先启动（更小编号）的是 leader |
| TestFailover | test_leader_killed_follower_promotes | 杀 leader → follower 提升为 leader |
| TestFailover | test_leader_graceful_shutdown_follower_promotes | Leader 优雅退出 → follower 提升 |
| TestMultipleInstances | test_three_instances_exactly_one_leader | 3 实例恰好 1 leader + 2 follower |
| TestCrashRecovery | test_restarted_old_leader_becomes_follower | 旧 leader 重启后成为 follower |
| TestHeartbeatUpdate | test_leader_heartbeat_at_updates | Leader 心跳持续刷新 heartbeat_at |

---

### 2.21 统一 Agent 系统测试

设计 `docs/superpowers/specs/2026-12-03-unified-agent-design.md`。自动化用例位于 `test_multi_agent.py`（不依赖 LLM 推理，TC-MA-001～062）与 `test_multi_agent_real_llm.py`（需要真实 LLM，TC-MA-100～121，默认跳过，设置 `GROOT_TEST_REAL_LLM=1` 启用）；每个用例自带独立的 GROOT_HOME 与端口，因为 Agent 的集合只在启动时扫描一次。未标用例编号的行是人工验证的覆盖范围。

**前置准备**（人工验证时；`$KEY` 为已绑定租户的 API Key，终端用户标识放在请求体的 `user` 字段，省略时回落到请求头 `user`）：

```bash
mkdir -p ~/.groot/agents/echo-agent
cat > ~/.groot/agents/echo-agent/agent.md <<'EOF'
---
description: 回显测试 Agent，把用户输入原样返回
agents: []
---

# 回显 Agent

收到任何 task 后，直接返回 task 内容。
EOF

go build -o dist/groot ./cmd/groot
./dist/groot &
sleep 2
```

#### 2.21.1 Agent 加载（启动期扫描）

| 用例编号 | 场景 | 期望 |
|---------|------|------|
| TC-MA-001 | `agents/` 目录不存在 | 启动时补建 `agents/groot/`（空 `agent.md`、`mcp/`、`skills/`），`GET /web/agents` 仅返回 `groot` |
| TC-MA-002 | `agents/<name>/agent.md` 缺 `description` | 启动跳过该目录，日志 ERROR；其它 Agent 正常加载 |
| TC-MA-003 | `agents/<name>/agent.md` 缺失 | 启动跳过该目录 |
| TC-MA-004 | `agents/groot/agent.md` 没有 frontmatter | groot 正常加载且只出现一次，`description` 为固定文案「默认 Agent」 |
| TC-MA-005 | `agents/groot/agent.md` 的 frontmatter 写了 `description` | `GET /web/agents` 返回该 `description` |
| — | 目录名超过 31 字符 | 启动跳过该目录，日志 ERROR |
| — | 目录名是 `groot` 的大小写变体（如 `Groot`） | 启动跳过，日志 ERROR |
| — | `agents/<name>` 是指向目录的符号链接 | 正常加载为 Agent |
| — | 非 groot 的 Agent 的 `mcp/` 或 `skills/` 构建失败 | 启动跳过该 Agent，日志 ERROR |
| — | groot 的 `mcp/` 或 `skills/` 构建失败 | groot 以空工具集加载，日志 ERROR |
| — | Web 新建 Agent 名称为 `groot` 或超过 31 字符 | HTTP 400（Agent 名最多 31 个字符） |

#### 2.21.2 指定执行者（请求体 `agent_name`）

```bash
# 已加载 → 由 echo-agent 执行
curl -N -X POST http://localhost:8080/chat/completions \
  -H "Authorization: Bearer $KEY" \
  -H "Content-Type: application/json" \
  -d '{"agent_name":"echo-agent","user":"u1","stream":true,"messages":[{"role":"user","content":"hello"}]}'
# Expected: 200，SSE 流

# 未加载 → 400 unknown_agent
curl -s -w '\n%{http_code}\n' \
  -X POST http://localhost:8080/chat/completions \
  -H "Authorization: Bearer $KEY" \
  -H "Content-Type: application/json" \
  -d '{"agent_name":"ghost-agent","user":"u1","messages":[{"role":"user","content":"x"}]}'
# Expected: 响应体 error.code 为 unknown_agent、error.param 为 agent_name，状态码 400
```

| 用例编号 | 场景 | 期望 |
|---------|------|------|
| TC-MA-100 | `agent_name` 已加载 | 用该 Agent 的 `agent.md` 正文、MCP 与 skill 执行；事件不带 `agent_name`、`chat_id`、`parent_chat_id` |
| TC-MA-101 | 由 echo-agent 执行的顶层记录 | 会话历史中该记录的 `agent_name` 为 `echo-agent`，`parent_chat_id` 为空 |
| TC-MA-103 | 由 groot 执行的顶层记录 | `agent_name` 为空字符串（历史消息中省略该字段） |
| TC-MA-020、TC-MA-102 | `agent_name` 未加载 | HTTP 400，body 含 `unknown_agent` |
| — | `agent_name: "groot"` | 等价于省略，由 groot 执行 |
| — | 请求带 `model` | 以请求的模型为准；不带时取执行者 `agent.md` 的 `model`，其次系统默认模型 |
| — | 请求带的 `model` 不存在，或 `agent.md` 的 `model` 不可用 | HTTP 400 |
| — | 服务运行期间 Agent 的 `agent.md` 或其目录被删除 | 该 Agent 仍按启动时加载的定义执行，记录 `status=completed` |

#### 2.21.3 委派（`call_agent` 工具）

持有可委派对象的 Agent 通过 `call_agent` 工具描述与系统提示词末尾的委派说明发现其他 Agent；`groot init` 创建的是空的 `agents/groot/agent.md`，不写委派引导。

```bash
curl -N -X POST http://localhost:8080/chat/completions \
  -H "Authorization: Bearer $KEY" \
  -H "Content-Type: application/json" \
  -d '{"user":"u1","stream":true,"messages":[{"role":"user","content":"调用 echo-agent，让它回显「test」"}]}'
# Expected: 200，SSE 流中出现 call_agent 的 tool_calls，以及 delta 带 agent_name=echo-agent 的事件
```

| 用例编号 | 场景 | 期望 |
|---------|------|------|
| TC-MA-110 | groot 的工具列表 | 有可委派对象时 `/web/tools` 含 `_builtin` 分组（`call_agent`） |
| TC-MA-042 | 有可委派对象的非 groot Agent | `/web/tools` 含 `_builtin` 分组，工具描述只列出它的可委派名单 |
| TC-MA-041 | Agent 写了 `agents: []` | `/web/tools` 不含 `call_agent`（不是 500） |
| TC-MA-111 | 被委派执行的 SSE 事件 | `delta` 中带 `agent_name`（被委派的 Agent 名）、`chat_id`（该次执行）、`parent_chat_id`（直接发起方）；顶层执行者的事件三者都不带 |
| TC-MA-112 | 被委派的 Agent 运行期间查询 `/chat/status/:sid` | `progress.sub_agents` 含正在运行的 Agent |
| TC-MA-120 | 被委派记录的关联 | `chat_id` 为统一格式（`{YYYYMMDDHHMMSSmmm}_{后缀}`，固定 22 个字符）且不同于顶层 `chat_id`；关联以 `parent_chat_id`、`root_chat_id` 为准，两者均为顶层 `chat_id`，轮次沿用顶层记录；顶层记录 `parent_chat_id` 为空、`root_chat_id` 等于自身 |
| TC-MA-121 | `GET /chat/{sid}/{cid}/executions` | 返回整棵委派树（顶层记录在首位）与 token 合计；以被委派记录的 `chat_id` 查询返回 404；单条详情仍可读取被委派记录；会话历史只含顶层记录 |
| — | 多层委派 `groot → a → b → c`（`max_depth` 默认 3） | 逐层执行并返回；`c` 不持有 `call_agent` |
| — | 调用链去重 | 调用链上已出现的 Agent 不在下游的可委派名单内，不会形成循环 |
| — | `agent_name` 未加载 | 返回工具结果并列出当前可委派名单，步骤 `status=failed`、错误码 `delegation_unknown_agent`，对话继续 |
| — | `agent_name` 已加载但不在可委派名单内（超出声明范围、在调用链上、是 `groot`） | 返回工具结果，错误码 `delegation_denied` |
| — | `task` 超过 `max_task_length` | 返回工具结果（非 error 事件），错误码 `delegation_task_too_long`，模型可缩短后重试 |
| — | 被委派 Agent 构建失败（模型不可用等） | 返回工具结果，错误码 `delegation_unavailable` |
| — | 被委派 Agent 执行失败或超时 | 返回工具结果，错误码 `delegation_failed`，对话继续 |
| — | 被拦下的委派在 SSE 中的表现 | 对应 `tool_result` 的 `error` 为 true |
| — | 结果超过 `max_result_length` | 截断，开头加警告标记 |
| — | task / 结果含中文 | 上限与截断按字符计，截断结果仍是合法 UTF-8 |
| — | 被委派 Agent 的输入 | 只收到 `task`，看不到发起方的对话历史 |
| — | 非 MCP 的 `NodeRunError` | SSE 一条 `error` + `[DONE]`，记录 `status=failed` |
| — | MCP 工具调用失败 | SSE 一条 `error` + `[DONE]`，记录 `status=failed`；不经 `tool_result` 下发，本轮不再继续 |
| — | 已消耗 token 后执行出错 | `error` chunk 与 `[DONE]` 之间有一条 usage chunk |
| — | 请求 `tools: []` 或 `tool_choice: "none"` | 本轮模型看不到任何工具，SSE 无 `tool_calls`；MCP 工具、`call_agent` 与 skill 均不执行 |
| — | 挂载 `call_agent` 时的系统提示词 | 末尾包含本次可委派名单与使用时机；`agent_name` 参数枚举为本次可委派名单；未挂载时提示段与枚举都不出现 |
| — | 多层委派 | 各层被委派记录的 `chat_id` 均为统一格式，固定 22 个字符，长度与委派层数、发起方无关 |
| — | 并发超过 `subagent.max_concurrency` | 排队等待名额；等待下游委派返回期间让出名额 |
| — | token 用量 | 每次执行的用量记在自己的记录上；流式末尾的 usage chunk 与 executions 的 `usage` 是整棵树的合计 |
| — | 顶层记录的 `result` 与非流式响应的 `content` | 只含顶层执行者的输出，不含被委派执行的正文 |
| — | 后续对话的上下文 | 只含此前各轮顶层执行的输入与输出，被委派执行的 `task`、正文、步骤都不进入 |
| — | 委派中途停止生成 | 未结束的被委派记录落为 `cancelled` |

#### 2.21.4 API 行为

`/web/agents`、`/web/tools`、`/web/skills`、`/web/agents/:name/definition` 使用 Web 登录会话认证。

| 用例编号 | 接口 | 验证内容 |
|---------|-----|---------|
| TC-MA-010 | `GET /web/agents` | `groot` 在首位，其余按名称排序 |
| TC-MA-011 | `GET /web/agents` | 每条含 `name`/`description`/`skills`/`agents` |
| TC-MA-012 | `GET /web/agents` 的 `agents` 字段 | 是解析后的可委派名单：省略时为全部其他 Agent（不含自身与 groot），列表时为指定项，`agents: []` 时为空数组 |
| TC-MA-013 | `agents` 列表含自身、`groot`、未加载的名字 | 这些项被忽略，其余项生效 |
| TC-MA-014 | `GET /web/agents/<name>/definition` | 返回 `agent.md` 原文，`file` 恒为 `agent.md`；groot 读 `agents/groot/agent.md`；未加载的名字 404 |
| TC-MA-043、TC-MA-030 | `GET /web/skills` | 不带 header 时返回 `agents/groot/skills/` 下的 skill；`X-Agent-Name: groot` 与不带 header 响应相同 |
| TC-MA-040 | `GET /web/skills` + `X-Agent-Name: db-agent` | 返回 `agents/db-agent/skills/` 下的 skill，与 groot 的互不可见 |
| TC-MA-021 | `GET /web/skills` + 未知 Agent | HTTP 400 `unknown_agent` |
| TC-MA-031 | `GET /web/tools` | `X-Agent-Name: groot` 与不带 header 响应相同 |
| TC-MA-022 | `GET /web/tools` + 未知 Agent | HTTP 400 `unknown_agent` |
| TC-MA-050 | `GET /chat/status/:sid` | 不存在的会话返回 `idle`、`chat=null` |
| TC-MA-112 | `GET /chat/status/:sid` | 活跃对话时 `progress.sub_agents` 含正在运行的被委派 Agent（需要真实 LLM，见 2.21.3） |

#### 2.21.5 定义与资源的生效时机

| 操作 | 期望 |
|------|------|
| 修改 `agents/<name>/agent.md` 的正文、`description`、`model`、`agents` | 重启后生效；重启前执行、委派与 `/web/agents` 都使用启动时加载的定义 |
| 运行期间把 `agent.md` 改成解析失败的内容（非 groot 还包括缺 `description`） | 重启前无影响，不记日志；重启时非 groot 的 Agent 不加载并记 ERROR，groot 把整个文件作为正文加载并记 ERROR |
| 运行期间删除非 groot 的 `agent.md` 或其目录 | 该 Agent 仍按启动时加载的定义可用：仍出现在 `/web/agents` 与可委派名单中，可执行、可被委派；重启后消失 |
| 运行期间删除 `agents/groot/agent.md` | groot 仍按启动时加载的定义执行，服务可用（`test_groot_md.py` TC-GROOTMD-003、004）；重启时补建空文件 |
| 在 `agents/<name>/skills/` 下新增、修改、删除 Skill | 下一次请求生效，不需要重启 |
| 在 `agents/` 下新增、改名 Agent 目录 | 重启后生效 |
| 修改 `agents/<name>/mcp/` | 重启后生效 |
| 文件同步拉取后的重启提示 | Agent 目录新增或删除、`agents/<name>/mcp` 下任何变更、`agent.md` 的任何变更（新增、修改、删除）时提示需要重启；`skills/` 下的变更不提示 |

#### 2.21.6 init 行为

| 用例编号 | 操作 | 期望 |
|---------|------|------|
| TC-MA-060 | `groot init` 全新目录 | 创建 `agents/groot/`（`agent.md`、`mcp/`、`skills/`）、`logs/`、`bootstrap.yaml`；home 根下不生成 `GROOT.md`、`skills/`、`mcp/`、`subagents/` |
| TC-MA-061 | `groot init` 全新目录 | `agents/groot/agent.md` 为空文件；「下一步」提示指向 `agents/groot/agent.md` |
| TC-MA-062 | `groot init` 已有 `agents/groot/agent.md` | 跳过不覆盖用户内容 |
| — | `groot init` 时 home 根下已有 `GROOT.md`、`skills/`、`mcp/`、`subagents/` | 原样保留，不搬移、不删除 |

### 2.22 Web 认证测试

| 用例编号 | 测试文件 | 测试内容 |
|---------|---------|---------|
| TC-WEB-001 | test_web_auth.py | `/web/me` 返回 authenticated 与 auth_required 字段 |
| TC-WEB-002 | test_web_auth.py | `/ui/` 返回 HTML 页面（构建后为 SPA，未构建为提示页） |
| TC-WEB-003 | test_web_auth.py | `/ui/` 下前端路由路径回退到 index |
| TC-WEB-004 | test_web_auth.py | 路径穿越请求不泄漏二进制外文件 |
| TC-WEB-005 | test_web_auth.py | 错误密码返回 401（触发限速时 429） |
| TC-WEB-006 | test_web_auth.py | 正确登录下发 Cookie，可访问受保护端点，登出后令牌失效 |
| TC-WEB-007 | test_web_auth.py | 无凭证访问受保护端点返回 401 |
| TC-WEB-008 | test_web_auth.py | 已有用户时 `/web/setup` 返回 409 already_initialized |
| TC-WEB-009 | test_web_auth.py | 用户已存在时 `/web/me` 的 needs_setup 为 false |
| TC-WEB-010 | test_web_auth.py | `/web/password` 旧密码错误返回 401 wrong_password（会话保留） |
| TC-WEB-011 | test_web_auth.py | 修改密码全流程：改后旧密码登录失败、新密码登录成功（测后改回原密码） |
| TC-WEB-012 | test_web_auth.py | Web Cookie 通行 API 组端点（/sess/history，等同 all 权限） |
| TC-WEB-013 | test_web_auth.py | 修改密码新密码不足 8 位返回 400 |

登录类用例：Web 登录认证始终启用，用户保存在数据库中；测试前需通过 `POST /web/setup`（或 Web 界面）创建用户，重置用 `groot user reset`。
`/web/setup` 的弱密码校验（<8 位 → 400）在已有用户时不可达（先返回 409），该场景在 CLI 命令组的独立空库实例用例（TC-CLI-108）上覆盖。

### 2.23 模型管理测试

模型配置唯一存储于数据库，通过 `/web/models` 系列端点（WebSession Cookie 认证）管理。

| 用例点 | 测试文件 | 测试内容 |
|-------|---------|---------|
| 模型 CRUD | test_models_api.py | 创建模型 → 列表可见 → 更新参数生效 → 删除后列表不可见 |
| 首个模型自动默认 | test_models_api.py | 空库创建首个模型后自动成为默认对话模型（default_types 含 chat，defaults.chat 为其名称） |
| 默认模型删除保护 | test_models_api.py | 删除持有任一默认类型的模型返回 409 default_model_protected |
| 默认模型禁用保护 | test_models_api.py | 更新持有任一默认类型的模型为 enabled: false 返回 409 |
| 重名冲突 | test_models_api.py | 创建同名模型返回 409 `model_name_exists` |
| api_key 脱敏 | test_models_api.py | 列表响应中 api_key 只保留尾 4 位，不含明文原文（`${ENV_VAR}` 引用原样展示） |
| api_key 留空不改 | test_models_api.py | 更新时 api_key 传空字符串，库中原密钥保持不变，其他字段正常更新 |
| 设默认 | test_models_api.py | `PUT /web/models/{name}/default?type=chat\|asr\|vision\|tts` 设置对应类型默认，每类型有且只有一个持有者；type 省略按 chat |
| 取消默认 | test_models_api.py | `DELETE /web/models/{name}/default?type=asr\|vision\|tts` 返回 200 且 `defaults` 对应字段清空，取消后可删除；`type=chat` 返回 400 `default_chat_required` |
| 非法默认类型 | test_models_api.py | `type` 取值非 chat / asr / vision / tts 时返回 400 `invalid_request` |
| 启用/禁用 | test_models_api.py | 更新 `enabled` 字段生效；禁用模型不可设为默认（返回 400 `model_disabled`） |
| 更新不存在模型 | test_models_api.py | `PUT /web/models/{不存在}` 返回 404 `model_not_found` |
| 连接测试 | test_models_api.py | `POST /web/models/test` 对不可达地址返回 200 且 `status: unhealthy` |
| chat 引用不存在模型 | test_models_api.py | `X-Model-Name` 指定不存在的模型时 chat 返回 400 `invalid_model` |
| chat 引用禁用模型 | test_models_api.py | `X-Model-Name` 指定已禁用的模型时 chat 返回 400 |
| 无默认模型时 chat 报错 | 手工验证 | 空库（未创建任何模型）时 chat 返回 400，提示"尚未配置模型，请在设置中创建模型"；`/web/health` 中 llm 检查为 `unconfigured` |

模型管理用例前置：groot 服务已启动且已创建 Web 登录用户；环境变量 `GROOT_TEST_HOST` / `GROOT_TEST_PORT`（默认 `localhost:8080`）定位服务，`GROOT_WEB_USER` / `GROOT_WEB_PASS` 提供登录凭据（未设置有效凭据时登录类用例自动跳过）。

### 2.24 API Key 管理专项测试

API Key 为 JWT（HS256），元数据存数据库（`api_keys` 表），token 由 secret +
元数据确定性签发，可通过 `GET /web/apikeys/:id/token` 任意次重取（结果与创建时
完全一致）。全部端点受 WebSession Cookie 保护。

| 用例编号 | 测试文件 | 测试内容 |
|---------|---------|---------|
| TC-KEY-001 | test_apikeys_api.py | 无 Cookie 访问四端点（List/Create/Token/Delete）均 401 |
| TC-KEY-002 | test_apikeys_api.py | 创建成功：id 14 位数字时间编号、token 三段 JWT、permissions/expires_at 回显、expired=false、List 可见且不回显 token |
| TC-KEY-003 | test_apikeys_api.py | 名称校验：空名 / 纯空白 / 超 64 字节 → 400；恰 64 字节可创建；保留名 "web" → 400 |
| TC-KEY-004 | test_apikeys_api.py | 权限校验：非法权限点 / 空权限 → 400 invalid_permissions |
| TC-KEY-005 | test_apikeys_api.py | expires_in 校验：非 1d/7d/1mo/6mo/1y/10y → 400 invalid_expires_in |
| TC-KEY-006 | test_apikeys_api.py | 重名 → 409 name_exists |
| TC-KEY-007 | test_apikeys_api.py | token 确定性重取：与创建返回完全一致，两次重取也一致 |
| TC-KEY-008 | test_apikeys_api.py | token 重取不存在的 id → 404 not_found |
| TC-KEY-009 | test_apikeys_api.py | 删除后 List 不含、原 token 立即失效（401）；删不存在的 id → 404 |

说明：系统测试无法预置已过期的 Key，expired=true 分支由 Go 单元测试
（TestAPIKeys_ListAndExpired）覆盖。创建请求须携带 `tenant_id`（系统测试统一使用 `pytest`）。

### 2.25 CLI 命令组测试

会写配置或删用户的用例使用独立临时 GROOT_HOME（tempfile.mkdtemp），不碰共享
测试目录。CLI 子命令直接读写数据库（SQLite WAL 支持多进程），`user reset`
无需停服即对 `/web/me` 的 needs_setup 生效。

| 用例编号 | 测试文件 | 测试内容 |
|---------|---------|---------|
| TC-CLI-101 | test_cli_commands.py | `groot init` 生成 bootstrap.yaml（权限 0600、全注释模板、不含密钥）、空的 `agents/groot/agent.md`、`agents/groot/skills`、`agents/groot/mcp` 与 `logs` 目录；home 根下不生成 `GROOT.md`、`skills/`、`mcp/`、`subagents/`，不生成 config.yaml/env.yaml |
| TC-CLI-102 | test_cli_commands.py | 重复 init 跳过已有文件，bootstrap.yaml 内容不被覆盖；未知 flag 报错退出 |
| TC-CLI-103 | test_cli_commands.py | `groot --help` 含 init/status/tail/user，不含已移除的 chat/push/pull/diff 子命令 |
| TC-CLI-104 | test_cli_commands.py | `groot status` 目标端口无实例：打印「未检测到运行中的 Groot 实例」，退出码 0 |
| TC-CLI-105 | test_cli_commands.py | `groot status` 对运行中共享服务输出健康信息（状态/端口） |
| TC-CLI-107 | test_cli_commands.py | `groot user reset -y` 空表：提示「用户表为空」，退出码 0 |
| TC-CLI-108 | test_cli_commands.py | 独立实例全流程：空库弱密码 setup 400 → setup 成功 → user reset -y 后 needs_setup 回到 true |

### 2.26 文件面板 API 测试

文件面板 `/web/files/*` 与配置同步 `/web/sync/*` 系统测试（`test_files_api.py`，登录会话 Cookie 认证）。

- 认证：未登录 401；未登录保存 `agents/groot/agent.md` 返回 401
- 安全：groot.db* 列表隐藏 + 直接访问 404；穿越归一化；`bootstrap.yaml` 只读 403
- 全流程（沙箱 `agents/groot/skills/pytest-sandbox-skill`）：scaffold（`agent` 省略时创建到 groot 下，重名 409）→ 上传新文件 → 读取 → 保存 → 同名再次上传 409、保存不存在的文件 404 → 改名 → 删除含 `SKILL.md` 的技能目录，一次递归删除返回 200 且目录消失。面板没有「新建空文件」接口，新文件经 scaffold 或上传产生
- 删除确认：技能目录一次删除仍需文件树二次确认（前端行为，页面人工确认）
- 上传：`agents/groot/mcp/`、`logs/` 允许单文件；home 根 403
- 资源导入（`POST /web/files/import`，multipart 字段名为 `quote(relpath)`）：Skill（`kind=skill`、`agent=groot`）落到 `agents/groot/skills/<名称>/`；Agent（`kind=agent`）落到 `agents/<名称>/`；MCP（`kind=mcp`）落到 `agents/groot/mcp/<名称>.json`；Plugin（`kind=plugin`）落到 `plugins/<名称>/`；成功后用 content 接口校验内容
- 导入冲突与非法形态：重复导入同一 Skill 返回 409；缺少必需文件（如只传 Skill 的 `scripts/a.py`）返回 400 且原因包含 `SKILL.md`；Plugin 用例在 `plugins/` 不存在时 skip
- 隐藏目录：`plugins` 列表不出现 `.sdk`、`.venv`、`_template`；`GET /content?path=plugins/.venv/bin/python` 返回 404；`plugins` 不存在时 skip
- 插件同步：`POST /web/sync/diff` 的 `paths=["plugins"]`，SQLite/local 模式返回 409 且 `error.code == "sync_disabled"`，数据库模式返回 200 `success`（数据库模式由用户验证）

### 2.27 会话租户与用户隔离（待运行）

系统测试统一以租户 `pytest`、用户 `pytest-user` 调用会话类接口（`conftest.py` 的
`bootstrap_api_key` 创建 Key 时携带 `tenant_id`，`api_headers` fixture 携带请求头 `user`）。
以下覆盖点由用户在真实服务上运行验证（用两把不同租户的 Key、或同一把 Key 换请求头 `user`）：

| 用例编号 | 测试内容 |
|---------|---------|
| TC-TENANT-001 | 续聊归属不符：用户 A 创建会话，用户 B 携带该 sid 调 `POST /chat` → 响应头 `X-Session-ID` 为新 sid，A 的会话轮次不变 |
| TC-TENANT-002 | 归属不符的运行中会话：A 的会话正在执行时，B 携带该 sid 调 `POST /chat` → 不返回 409，直接开启新会话 |
| TC-TENANT-003 | `GET /chat/status/{sid}`：B 查询 A 正在运行的会话 → 200 `idle`、`round_count=0`、`chat=null` |
| TC-TENANT-004 | 跨租户同名用户互不可见：两把不同租户的 Key 使用相同请求头 `user`，各自的 `/sess/history`、`/sess/search`、`/sess/{sid}` 互不可见（`/sess/{sid}` 返回 404） |
| TC-TENANT-005 | 无租户 Key 调用会话类接口 → 403 `forbidden`"API Key 未绑定租户"（需直接向 `api_keys` 表写入 `tenant_id=''` 的 Key 构造） |
| TC-TENANT-006 | 缺少或非法请求头 `user`（空、含空格、超 64 字符）调用 `/chat`、`/chat/status/x`、`/sess/history`、`/sess/search?q=a` → 400 `invalid_request`；`/audio/transcriptions` 不受影响 |
| TC-TENANT-007 | Web 登录 Cookie 调用 `/sess/history`、`/sess/{sid}` 不带请求头 `user` → 200，且可见全部租户的会话 |
| TC-TENANT-008 | `POST /web/apikeys` 缺 `tenant_id` / 纯空白 / 含非法字符 → 400 `invalid_tenant`；创建响应与列表含 `tenant_id` |

---

### 2.28 对话中止与会话删除（待运行）

以下覆盖点由用户在真实服务上运行验证（stop 用例需要一条执行时间足够长的指令；集群用例需要两个共用 MySQL/PostgreSQL 的节点）：

| 用例编号 | 测试内容 |
|---------|---------|
| TC-STOP-001 | 中止运行中对话：发起 `POST /chat`（长任务），读取响应头 `X-Session-ID`/`X-Chat-ID` 后调 `POST /chat/{sid}/{cid}/stop` → 200 `success`；SSE 流以 `[DONE]` 正常收尾；`GET /chat/{sid}/{cid}` 的 `chat.status` 为 `cancelled`；`GET /chat/status/{sid}` 回到 `idle` 且 `last_message.status` 为 `cancelled` |
| TC-STOP-002 | 中止已结束对话（集群中没有其他存活节点时）：对已完成的 `cid` 调 stop → 409 `chat_not_running`；`cid` 与活跃对话不匹配同样 409 |
| TC-STOP-003 | 中止归属不符或不存在的会话 → 404 `session_not_found`，响应体与 `GET /sess/{sid}` 的 404 一致；缺请求头 `user` → 400；无租户 Key → 403 |
| TC-STOP-004 | 集群两节点：对话在节点 A 执行，向节点 B 发送 stop → 202 `accepted`；数秒内节点 A 的 SSE 流收尾，记录状态为 `cancelled` |
| TC-DEL-001 | 删除空闲会话：`DELETE /sess/{sid}` → 200 `{"status":"success","session_id":...}`；随后 `GET /sess/{sid}`、`GET /chat/{sid}` → 404；`GET /chat/status/{sid}` → `idle`、`round_count=0`；`/sess/history` 不含该会话 |
| TC-DEL-002 | 删除运行中会话：会话正在执行对话时调 DELETE → 对话被中止，SSE 流收尾后接口返回 200；会话与对话记录全部清空 |
| TC-DEL-003 | 删除归属不符或不存在的会话 → 404 `session_not_found`；缺请求头 `user` → 400；无租户 Key → 403 |
| TC-DEL-004 | 权限点隔离：仅含 `delete` 权限的 Key 可 `DELETE /sess/{sid}` → 200，但 `GET /sess/{sid}` → 403 `forbidden`；仅含 `session` 权限的 Key 调 DELETE → 403 |
| TC-DEL-005 | Web 登录 Cookie 删除归属为空的历史遗留会话 → 200 |
| TC-DEL-006 | `POST /web/apikeys` 以 `permissions: ["delete"]` 创建 Key → 200，列表中回显 `delete` |

---

### 2.29 会话标题（待运行）

以下覆盖点由用户在真实服务上运行验证（跨租户用例需要两把不同租户的 Key）：

| 用例编号 | 测试内容 |
|---------|---------|
| TC-TITLE-001 | 新建会话标题：以 150 字符的指令调 `POST /chat` 新建会话，`GET /sess/history` 中该会话的 `title` 为指令去首尾空白后的前 100 个字符（按 Unicode 字符计数，无省略号）；`GET /sess/{sid}` 的 `session.title` 与之相同 |
| TC-TITLE-002 | 重命名生效：`PATCH /sess/{sid}` 携带 `{"title": "新标题"}` → 200 `{"status":"success","session_id":...,"title":"新标题"}`；随后 `GET /sess/history`、`GET /sess/{sid}`、`GET /sess/search?q=<该会话指令关键词>` 返回的 `title` 均为 `新标题` |
| TC-TITLE-003 | 标题校验：`title` 为空串 / 纯空白 / 101 个字符 → 400 `invalid_request`"标题不能为空，且长度不能超过 100 个字符"；请求体非 JSON 或 `title` 为数字 → 400 "请求参数错误"；失败后 `GET /sess/{sid}` 的 `title` 不变 |
| TC-TITLE-004 | 跨租户重命名：租户 B 的 Key（或同租户不同请求头 `user`）对租户 A 的 sid 调 PATCH → 404 `session_not_found`，响应体与 `GET /sess/{sid}` 的 404 一致；A 的标题不变；缺请求头 `user` → 400；无租户 Key → 403 |
| TC-TITLE-005 | 不改变排序：创建两个会话后对较早的会话调 PATCH，`GET /sess/history` 的顺序与 `last_active_at` 均不变 |
| TC-TITLE-006 | 权限点：仅含 `session` 权限的 Key 调 PATCH → 200；仅含 `history` 或 `delete` 权限的 Key 调 PATCH → 403 `forbidden` |

---

### 2.30 图片解析测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| `TestImageUnderstandingErrors` | `test_image_understanding.py` | 覆盖 TC-IMG-001..007、009（未鉴权 401、非法 JSON、附件数量、type 非 image、Base64 解码失败、文本改名、显式模型不存在 400 `invalid_model` 不回落、仅 status 权限 403 与 chat 权限放行） |
| `TestImageUnderstandingNoDefaultVision` | `test_image_understanding.py` | 覆盖 TC-IMG-010（取消默认视觉模型后调用 → 400 `invalid_model`，message 含「默认视觉模型」，不回落其它类型默认；用例结束恢复原默认） |
| `TestImageUnderstandingSuccess` | `test_image_understanding.py` | 真实视觉模型解析 1x1 PNG（需 `GROOT_VISION_MODEL`），200 且 text 非空、model 为所用模型 |

---

### 2.31 Python 插件系统测试

`test_python_plugins.py`（需要先 `go build -o dist/groot ./cmd/groot`；用户执行）：

| 用例编号 | 测试内容 |
|---------|---------|
| TC-PY-101 | `groot plugins init` 在临时 `GROOT_HOME` 创建 `plugins/`、`.sdk/`、`_template/`、`plugin.yaml`、`requirements.txt`、`.venv` |
| TC-PY-102 | `/web/health` 含 `plugins` 检查项；`checks.plugins.status` 为 `healthy` 或 `degraded`，`info.plugins` 为数组 |
| TC-PY-103 | 未注册的 `GET /plugins/nope` 返回 404 `invalid_request` |
| TC-PY-104 | 已注册插件缺 API Key 返回 401 `invalid_api_key`（鉴权先于代理与就绪判断） |
| TC-PY-105 | `groot init` 返回 0 且不创建 `plugins/` 目录 |

### 2.32 实例对话计数与按需实时监控系统测试（用户执行，未执行）

以下是供用户在真实部署上执行的系统测试清单。**本次没有新增或运行 Python 监控测试；真实多主机、MySQL/PostgreSQL、浏览器交互、Linux 和 Windows 运行验证均未执行。** 自动化 Go/Node 测试使用 Darwin 本机、SQLite、真实 loopback Hertz HTTP 与 SSR，不得据源码清单推断这些场景已通过。Windows/Linux 仅做测试二进制交叉编译不代表运行通过。

| 用例编号 | 环境 | 验证内容 | 预期 |
|---------|------|---------|------|
| TC-MON-001 | SQLite，单机单实例 | 登录 Web，从顶部监控图标打开资源监控 | 显示当前主机/实例、CPU、核心数、物理内存、RSS、处理中和已结束；首次 CPU 可为 `—`，后续刷新显示合法值；不改变当前会话与文件面板 |
| TC-MON-002 | SQLite，同机多实例 | 刷新多轮，观察同机实例与数据库 | 实例按同一主机归并；主机取成功响应最新 `sampled_at`；没有后台采集循环，新库无 `instance_metrics`，旧库遗留表不被读写或删除 |
| TC-MON-003 | 任一运行实例 | 使一个远端超时、停止进程、拒绝连接、改错密钥或返回非法身份 | 对应行查询失败并进入待确认组，指标/计数为 `—`；健康实例保持有效，整轮约 2 秒返回；不显示故障前最后指标 |
| TC-MON-004 | 任一实例 | 制造主机指标缺失、总量未知或单字段读取失败 | 受影响字段显示 `—` 而非 0，成功字段保留；有效计数 0 显示 0；未知总量时比例未知 |
| TC-MON-005 | 真实 MySQL，多主机 | 多机同协议版本、共享密钥、成员地址互通、时钟同步 | 本机直采、远端 HMAC 并行查询、当前主机置顶、8 并发/1.5 秒单远端/2 秒总时限、部分失败隔离；**未执行** |
| TC-MON-006 | 真实 PostgreSQL，多主机 | 同上，另验证密钥轮换和时钟偏差 | 当前密钥签名、上一密钥不足 60 秒可验、±30 秒边界生效，错误密钥只影响对应远端；**未执行** |
| TC-MON-007 | 任一实例 | 执行成功、失败、取消及删除会话并发占位，观察监控计数后重启 | 处理中只统计顶层对话执行；已结束成功/失败/取消各恰好 +1，删除占位不计入；重启后已结束为 0；**未执行真实服务演练** |
| TC-MON-008 | Linux | 运行真实采样及上述单机场景 | CPU 差值、核心数、物理内存和工作进程 RSS 正常；**未执行，仅交叉编译** |
| TC-MON-009 | Windows | 运行真实采样及上述单机场景 | CPU、物理内存和工作进程 RSS 正常；**未执行，仅交叉编译** |
| TC-MON-010 | Web 弹窗 | 反复打开/关闭、手动刷新、制造慢请求与失败、切换标签页 | 每 3 秒刷新且不叠加；关闭停止、隐藏暂停、可见立即刷新；迟到响应丢弃；整轮失败保留上次快照并显示警告和成功时间；关闭后停留在原对话；**未执行真实浏览器** |
| TC-MON-011 | Web 响应式 | 工作空间展开/收起、长主机名、多实例、窄屏 | 工具栏顺序与唯一工作空间入口符合约定；弹窗不横向溢出，实例表格可横向滚动；**未执行真实浏览器** |
| TC-MON-012 | Web 主题与无障碍 | 明暗主题、键盘导航、焦点管理、屏幕阅读器 | 文本与状态不只依赖颜色；图标、关闭/刷新按钮、弹窗标题、meter 与失败警告可访问；**未执行浏览器/辅助技术验证** |
| TC-MON-013 | 任一实例 | 令 OS 主机名生成的 `host_id` 或 `hostname` 去除首尾空白后超过 128 个 UTF-8 字节，查询监控后恢复合法稳定主机名 | 本机不采样并整体查询失败，该实例进入待确认组且指标/计数为 `—`，其他实例保持有效；不截断或替换身份；错误不包含原始主机身份或密钥；**未执行真实超长主机名部署演练** |

---

## 三、Python SDK 单元测试（pytest）

位于 `tests/plugins/`，属于单元测试，与 Go 测试同级。`tests/plugins/conftest.py` 自动把
`internal/plugin/sdk` 注入 `sys.path`，无需手动设置 `PYTHONPATH`。
运行：`tests/plugins/.venv/bin/pytest tests/plugins -v`（依赖见 `tests/plugins/requirements.txt`）。

### 3.1 SDK 测试（tests/plugins/sdk）

| 测试文件 | 测试内容 |
|---------|---------|
| `test_errors.py` | 错误信封字段；`param`/`code` 缺省为 `None` |
| `test_identity.py` | 六个 `X-Groot-*` 头映射到身份字段；缺头为空串；FastAPI 依赖注入 |
| `test_launcher.py` | 入口契约加载；路由注册；令牌校验与 `/healthz` 放行；`/healthz` 返回各插件就绪状态；身份依赖；`APIError` 与校验错误信封；单个插件启动失败隔离；路由注册失败隔离为 503；逆序 `shutdown`；405 信封；就绪行与生命线；非 UTF-8 stdout 仍上报就绪行；握手令牌与清单；导入失败 503 占位路由；`--dev` 扫描跳过保留名 `healthz` |
| `test_log.py` | SDK 统一日志：JSON 行字段（`level`/`plugin`/`logger`/`message`/`fields`）；默认级别过滤与 `warning` 别名；单插件覆盖、非法覆盖跳过；非法默认级别回退 `info`；根级别取默认与覆盖级别的最小值；上下文变量归属第三方 logger；未归属记录省略 `plugin`；无附加字段省略 `fields`；`critical` 映射为 `critical`；异常堆栈单行附加；文本格式；重复 `configure` 不重复输出；未 `configure` 时按环境变量设级别且不安装处理器；启动器请求/startup/导入期归属 |
| `test_py39_compat.py` | AST 静态检查：SDK 所有用 `X \| None` 注解的模块都带 `from __future__ import annotations`（3.9 兼容） |

---

## 四、手工验证（Web 界面）

浏览器打开 `http://localhost:8080/ui/`，逐项确认：

| 验证项 | 预期表现 |
|-------|---------|
| 聊天流式输出 | 回答逐字流式渲染，思考过程折叠可展开 |
| 停止生成 | 点击停止按钮后立即中断，已输出内容保留 |
| 附件上传 | 选择文件后随指令发送，模型能读取内容 |
| 历史会话 | 侧栏列出历史会话，点击可载入完整消息流，支持翻页加载 |
| 新建会话 | 清空当前消息流，URL 回到 `/ui/` |
| 主题切换 | 浅色 / 深色 / 跟随系统三种模式生效并持久化（刷新后保持） |
| 设置弹窗 | 六个分类均可打开：通用（主题）、模型、Skills、MCP 工具（按服务分组）、Agents、修改密码 |
| 仪表盘 | 服务状态、运行时长、LLM 连通、版本、会话总数、Skills 数、MCP 工具数、MCP 服务列表均有数据 |
| 首次初始化 | 用户表为空时自动进入创建用户页；密码不足 8 位 / 两次不一致被拦截；创建成功跳转登录页 |
| 登录流程 | 未登录访问任意页面跳转登录页，登录成功进入聊天页，登出回到登录页 |
| 修改密码 | 设置 → 账户中修改密码；原密码错误报错；成功后其他浏览器会话失效、当前会话保留 |
| 用户重置 | `groot user reset` 后（重启服务）重新进入创建用户流程 |
| 话筒可见性 | 设置 → 通用 → 语音中选择识别模型后，聊天输入框立即显示话筒；清空识别模型后话筒消失，「识别后自动发送」开关置灰 |
| 识别模型失效 | 将所选识别模型禁用（需先取消其默认标记）后，话筒显示警告态，点击提示「所选识别模型不可用，请在设置中重新选择」且不录音 |
| 删除 Agent 的确认与结果 | 文件面板中删除 `agents/<name>/`（非 groot）时弹出二次确认，写明 Agent 名、「将删除其全部 skill 与 MCP 配置，且不可恢复」与「重启服务后生效，重启前该 Agent 仍可使用」；取消后目录原样保留；确认后目录连同 `agent.md`、`mcp/`、`skills/` 及其中全部内容一并消失；重启服务前该 Agent 仍按启动时加载的定义可用（对话面板的 Agent 列表与设置 → Agents 中仍出现，其他 Agent 仍能委派给它），重启服务后不再出现 |
| Agent 相关操作的重启提示 | 文件面板中保存任一 Agent（含 groot）的 `agent.md` 或 `agents/<name>/mcp/` 下的 `.json` 配置文件，成功提示为「已保存，重启服务后生效」，保存其他文件为「已保存」；Agent 目录改名成功、通过创建向导创建 Agent 或 MCP 配置成功后提示「重启服务后生效」；创建 Skill 成功后没有该提示；切换到英文界面后对应文案为 "Saved. Takes effect after the service restarts" / "Takes effect after the service restarts" |
| groot 的删除与改名被禁用 | 文件面板中 `agents/`、`agents/groot/`、`agents/groot/agent.md` 以及任一 Agent 的 `mcp/`、`skills/` 目录的行菜单中不出现删除与改名入口；非 groot 的 `agent.md` 可删除但不可改名；`agents/groot/agent.md` 的内容可以编辑并保存 |
| 行菜单按目录用途显示 | 文件面板行菜单只列出可用操作，没有置灰项：`agents/` 为「上传目录 / 同步此项」；非 groot 的 `agents/<name>/` 为「重命名 / 上传文件 / 同步此项 / 删除」；`agents/groot/` 为「上传文件 / 同步此项」；任一 Agent 的 `mcp/` 为「上传文件 / 同步此项」，`skills/` 为「上传目录 / 同步此项」；`skills/<skill>/` 等更深层目录「上传文件」「上传目录」都有；`api/`、`logs/`、`plugins/` 等一级目录为「上传文件 / 上传目录」；`bootstrap.yaml` 只有「下载」；同步功能未启用时（SQLite 模式，点过一次同步入口之后）以上各项不含「同步此项」 |
| 上传成功提示与重启提示 | 在提供「上传文件」入口的目录上传任意文件，提示「已上传」；在 `agents/<name>/` 上传 `agent.md`、或在 `agents/<name>/mcp/` 上传 `.json` 配置，提示「已上传，重启服务后生效」；目录上传到 `plugins/` 等非 `agents` 目录，完成提示为「已上传 N 个文件」；在 `agents/` 上传一个包含 `agent.md` 的 Agent 目录（或含 `mcp/*.json` 的目录），完成提示为「已上传 N 个文件，重启服务后生效」；不含这两类文件时维持「已上传 N 个文件」；英文界面为对应英文文案 |
| 补回被删除的 agent.md | 文件面板中删除非 groot 的 `agents/<name>/agent.md` 后，在 `agents/<name>/` 的行菜单选「上传文件」传入 `agent.md`，文件重新出现在该目录下；重启服务后该 Agent 正常加载 |
| 「跟随 Agent」下各 Agent 使用自己定义的模型 | 对话面板模型下拉框首项为「跟随 Agent」且默认选中；分别选择两个在 `agent.md` 中写了不同 `model` 的 Agent（定义在服务启动前写好，或修改后重启服务）发起对话，各自的回答使用自己定义的模型（响应的 `model` 与记录详情一致）；未写 `model` 的 Agent 使用系统默认模型；选中具体模型后以该模型为准；已选模型被禁用后回到「跟随 Agent」 |
| 多层委派时步骤显示不串 | 准备 `groot → a → b` 的委派（含同一个 Agent 被并行委派两次的情况），对话面板的步骤列表按 `chat_id` 归属到各自的执行：每个步骤带正确的 Agent 徽章，同名 Agent 两次执行的步骤不混在一起，被委派执行的正文不出现在最终回答中 |
| 设置面板的委派层数上限 | 设置 → 配置 → 子 Agent 分组中「委派层数上限」默认 3；可保存 1～10 的值，超出范围被拦截；保存后对下一次请求生效（设为 1 时被委派的 Agent 不再持有 `call_agent`） |
| 资源监控入口与弹窗 | 工作空间关闭时 ChatView 顶部为日志 → 资源监控 → 工作空间，展开时顶部仅日志 → 资源监控；FilePanel 保留自己的收起按钮，不同时出现两个工作空间图标；打开查询式弹窗不改变当前会话或文件面板；Esc、关闭按钮、点击遮罩均可关闭 |
| 资源监控内容与状态 | 当前主机/实例、CPU/核心数、物理内存、RSS/占总内存、处理中/已结束正确；首次 CPU 可为 `—`，查询失败行显示 `—` 和「查询失败」，有效 0 显示 0；无历史曲线、GPU、监督进程或子进程独立行 |
| 资源监控轮询与无障碍 | 3 秒刷新、手动刷新、关闭停止、隐藏暂停、恢复可见刷新、整轮失败保留快照并显示警告/成功时间、迟到响应失效符合预期；明暗主题、窄屏横向滚动、键盘焦点、图标/按钮/弹窗/meter/警告可访问 |

上述资源监控行与 2.32 同为**用户浏览器系统验证范围，本次未执行**。

---

## 五、运行测试

### Go 单元测试

```bash
# 运行所有 internal 包单元测试
go test ./internal/... -v
```

### Python 系统测试

```bash
# 运行所有系统测试
cd tests/python && pytest -v

# 运行指定测试文件
cd tests/python && pytest test_api_endpoints.py -v
```

### 2026-12-10 实时监控最终验证记录

以下命令均从项目根目录执行，是本次最终通过的实际证据，不是要求每次阅读文档都重跑的固定流程。执行环境为 Darwin、Go 1.27.2、Node 24.22.0。

| 验证项 | 实际命令 | 最终结果 |
|--------|---------|---------|
| Go 全量 | `go test ./... -count=1` | exit 0；所有列出包通过或 `[no test files]`；`internal/api 9.424s`、`internal/monitoring 28.682s`、`internal/cluster 10.496s` |
| Go 竞态 | `go test -race ./internal/agent ./internal/monitoring -count=1` | exit 0；`internal/agent 6.542s`、`internal/monitoring 29.057s`，无竞态报告 |
| 前端构建 | `npm --prefix web run build` | exit 0；Vite 转换 1933 个模块，3.17s 构建后 `vue-tsc -b` 完成；只有 ChatView 610.16kB（gzip 209.78kB）的常规大 chunk 警告 |
| Go 构建 | `go build -o dist/groot ./cmd/groot` | exit 0；生成 `dist/groot`（55M） |
| Diff 检查 | `git diff --check` | exit 0，无空白错误输出 |

前端 26 项测试使用以下现有 esbuild/Node 流程，最终 exit 0、恰好 26 条 `PASS`：

```bash
web/node_modules/esbuild/bin/esbuild \
  web/src/components/monitoring/monitoring.test.ts \
  --bundle --platform=node --format=esm --loader:.vue=text \
  --packages=external --outfile=web/tests-temp-monitoring-test.mjs
node web/tests-temp-monitoring-test.mjs
```

`--packages=external` 使外部依赖从打包产物位置解析，因此实际执行产物必须先生成在 `web/` 下；直接从 `tests/temp/` 执行会因找不到 `@vue/compiler-sfc` 失败。通过后把产物移至 `tests/temp/task-7-monitoring-test.mjs`，避免在 `web/` 留下未跟踪文件。

跨平台检查只编译，不执行：

```bash
GOOS=linux GOARCH=amd64 go test -c ./internal/monitoring \
  -o tests/temp/task-7-monitoring-linux.test
GOOS=windows GOARCH=amd64 go test -c ./internal/monitoring \
  -o tests/temp/task-7-monitoring-windows.test.exe
```

两者均 exit 0、产物约 13M；**不构成 Linux 或 Windows 运行证据**。

中间尝试曾出现 Hertz 无返回值 `Spin` 的错误使用、密钥测试变量声明错误、零值 health handler 的 readiness panic，以及从 `tests/temp` 执行前端包导致的模块解析失败；修正后，相关 focused 包、3 个真实 Hertz 测试（合计 9.430s）和上述完整最终验证均通过。**中间失败不是最终失败结论。**

本次日志位于 `tests/temp/task-7-*.log`，产物为 `tests/temp/task-7-*`；它们是被 gitignore 的**本地临时留存证据，不是版本化持久引用**。本小节命令与结果随测试清单保留，不依赖 SDD 报告目录继续存在。未执行的真实多主机、浏览器、MySQL/PostgreSQL、Linux/Windows 运行场景仍见 2.32。

#### 最终修复补充验证（2026-12-10）

针对本机生产者与远端消费者的身份约束不一致，新增 `TestLocalSnapshot_RejectsInvalidIdentityBeforeSamplingAndDoesNotCache` 和 `TestLocalProducerToHTTPRemoteClient_HostIdentityByteBoundaries`：前者验证空白/129 字节及多字节超限在 OS 采样前失败且不缓存，后者用真实 LocalSampler、实际 HTTP 端点和真实 HTTPRemoteClient 验证 ASCII 与多字节 128 字节边界通过、129 字节由生产者拒绝。失败身份错误有界且不包含原始主机身份或密钥。现有 `TestOverview_LocalFailureOnlySelfUnavailable` 验证其他健康成员隔离。

修复前 focused RED 使用 `go test ./internal/monitoring -run 'TestLocalSnapshot_RejectsInvalidIdentityBeforeSamplingAndDoesNotCache|TestLocalProducerToHTTPRemoteClient_HostIdentityByteBoundaries' -count=1 -v`，exit 1：全部无效身份用例发生 host/process 读取（生产者各 2 次，round-trip 各 1 次），证明当时没有生产者校验；有效 128 字节子用例通过。最初测试夹具未释放 OS gate 造成的超时已修正后重跑，未作为生产缺陷结论。日志为 `tests/temp/final-fix-identity-red.log`。

随后运行相同命令 GREEN，exit 0；本机 monitoring 包 `go test ./internal/monitoring -count=1 -v` 为 `ok ... 28.018s`。最终验证均从项目根目录执行，结果如下：

| 验证项 | 实际命令 | 最终结果 |
|--------|---------|---------|
| Go 全量 | `go test ./... -count=1` | exit 0；所有列出包通过或 `[no test files]`；`internal/api 9.317s`、`internal/monitoring 27.672s`、`internal/cluster 10.638s` |
| Go 竞态 | `go test -race ./internal/agent ./internal/monitoring -count=1` | exit 0；`internal/agent 6.793s`、`internal/monitoring 28.810s`，无竞态报告 |
| 前端 26 项 | 沿用上节 esbuild/Node 流程 | exit 0，恰好 26 条 `PASS`；产物移为 `tests/temp/final-fix-monitoring-test.mjs` |
| 前端构建 | `npm --prefix web run build` | exit 0；1933 个模块，Vite 3.13s，`vue-tsc -b` 完成；只有 ChatView 610.16kB 的常规大 chunk 警告 |
| Go 构建 | `go build -o dist/groot ./cmd/groot` | exit 0；`dist/groot` 55M |
| Diff 检查 | `git diff --check` | exit 0，无空白错误输出 |
| 监控跨编译 | 沿用上节 Linux/Windows `go test -c` 命令，输出改用 `tests/temp/final-fix-monitoring-{linux.test,windows.test.exe}` | 两者 exit 0，各约 13M；仅编译，未运行 |

focused 日志为 `tests/temp/final-fix-focused-{monitoring,api}.log`，其余最终日志为 `tests/temp/final-fix-*.log`。本补充不替代上一段历史结果。真实多主机、真实浏览器、真实超长主机名部署、MySQL/PostgreSQL、Linux/Windows 运行仍未执行。

#### 复审修复验证（2026-12-10）

独立复审确认并修复了三个缺陷：当前实例与远端共用 worker 池时可能被慢远端饿死；监控 HTTP 客户端继承 `http.DefaultTransport`，会读取环境代理；操作系统主机名读取失败时仍伪造 `unknown-<advertiseHost>` 身份，与实时监控的身份失败语义不一致。另修正了两个测试问题：集成测试请求改为有 5 秒上限的专用客户端，并对挂起 handler 使用测试清理 release；畸形成员地址用例移除了合法裸 IPv6 `::1`，改为断言错误来自地址校验。

修复前回归测试 `go test ./internal/monitoring ./internal/api -run 'TestOverview_SelfSamplePrioritizedBeforeBlockedRemotes|TestHTTPRemoteClient_UsesDirectNoProxyTransport|TestHostIdentityDoesNotFabricateIdentity|TestHTTPRemoteClient_RejectsMalformedMemberAddress|TestMonitoringOverview_HangingPeerUnavailableWithinTwoSeconds' -count=1 -v` 为 exit 1：身份回退、当前实例饥饿和无代理 transport 断言均失败，证明新增测试覆盖了实际缺陷。

修复后聚焦测试和全量验证均通过：

| 验证项 | 实际命令 | 最终结果 |
|--------|---------|---------|
| 聚焦回归 | 同上 | exit 0；监控与 API 目标用例通过 |
| Go 全量 | `go test ./... -count=1` | exit 0；所有列出包通过或 `[no test files]` |
| Go 竞态 | `go test -race ./internal/agent ./internal/monitoring ./internal/api -count=1` | exit 0；三个包通过，无竞态报告 |
| Go 全仓竞态 | `go test -race -p 1 ./... -count=1` | exit 0；所有包串行通过，无竞态报告 |
| 静态检查 | `go vet ./...` | exit 0 |
| 乱序重复 | `go test ./... -shuffle=on -count=2` | exit 0；全部包通过 |
| 前端 | 既有 esbuild/Node 26 项 | exit 0；26/26 通过 |
| 前端构建 | `npm --prefix web run build` | exit 0；1933 模块，仅有既有大 chunk 警告 |
| Go 构建 | `go build -o dist/groot ./cmd/groot` | exit 0 |
| 跨平台编译 | Linux/Windows amd64 监控测试 `go test -c` | exit 0；仅编译，不构成实机运行证据 |

并行执行全仓竞态、乱序测试和前端构建时，Darwin 动态内存页对照测试曾出现一次页计数在采样瞬间漂移；该测试隔离重复 10 次均通过，随后串行全仓竞态通过，未发现本次修复引入的竞态或内存读取缺陷。该测试使用动态系统页计数，不是字节级同刻快照。

本次修复的测试名：`TestOverview_SelfSamplePrioritizedBeforeBlockedRemotes`、`TestHTTPRemoteClient_UsesDirectNoProxyTransport`、`TestHostIdentityDoesNotFabricateIdentity`；并修正 `TestHTTPRemoteClient_RejectsMalformedMemberAddress` 与集成测试超时/清理。修复后仍未执行真实多主机、真实浏览器、真实超长主机名部署、MySQL/PostgreSQL、Linux/Windows 运行验证。

---

## 六、统计汇总

| 测试类型 | 测试类/函数数 | 测试文件数 |
|---------|-------------|-----------|
| Go 单元测试 | 1613 个函数 | 163 |
| Python 系统测试 | 413 个测试函数 | 33 |
| Python SDK 单元测试 | 40 个测试（pytest，2026-12-15 运行通过） | 5 |

**总计**: 约 2066 个测试点覆盖核心功能（另有 26 个可执行前端监控测试与 7 个 Agent 卡片测试；上述 Go/Python 计数不含这些 TypeScript 用例）。

统计方法：

- Go：`grep -rhE '^func Test[A-Za-z0-9_]*\(' --include='*_test.go' internal cmd pkg | wc -l` 得函数数，`find internal cmd pkg -name '*_test.go' | wc -l` 得文件数（子测试不单独计数）。
- Python 系统测试：`grep -rhE '^\s*(async )?def test_' tests/python --include='*.py' --exclude-dir=.venv --exclude-dir=venv | wc -l` 得测试函数数（参数化用例按一个函数计，因此与 `pytest --collect-only` 的结果可能不同），`ls tests/python/test_*.py | wc -l` 得文件数。
- Python SDK 单元测试：`tests/plugins/.venv/bin/pytest tests/plugins -v` 得 40 个测试全部通过，`ls tests/plugins/sdk/test_*.py | wc -l` 得文件数 5。

---

## 七、已知问题与修复记录

### 7.1 MCP 初始化阻塞等待 roots/list 问题

**发现日期**: 2026-04-24

**问题描述**:

Groot 作为 MCP Client，在初始化时会阻塞等待服务端发送 `roots/list` 请求。但 `roots/list` 是服务端**可选**发送的请求，部分 MCP 服务端不发送此请求，导致 Groot 阻塞 30 秒后超时，管道断开（broken pipe）。

**现象日志**:

```
{"message":"MCP initialized notification sent"}
{"message":"Waiting for roots/list request..."}
{"message":"No roots/list request received: EOF"}        ← 30秒后超时
{"message":"Failed to discover tools... broken pipe"}    ← 管道已断开
{"message":"Registered MCP","name":"file-system","tools":0} ← 工具数为0
```

**问题原因**:

| 原因 | 说明 |
|-----|------|
| 协议理解错误 | `roots/list` 是服务端可选请求，不是必须发送 |
| 阻塞等待 | 代码使用 `reader.ReadString('\n')` 阻塞等待，导致双方互相等待 |
| 流程错误 | 初始化后应直接发送 `tools/list`，不应等待 |

**错误流程**:

```
Groot (Client)                MCP Server
     │                              │
     │─── initialize ──────────────▶│
     │◀── initialize response ─────│
     │─── initialized notification─▶│
     │                              │
     │   (阻塞等待 roots/list...)    │  ← Groot 卡在这里
     │                              │   Server 也在等待下一个请求
     │   (30秒超时)                  │
     │◀── EOF (进程退出) ───────────│
```

**正确流程**:

```
Groot (Client)                MCP Server
     │                              │
     │─── initialize ──────────────▶│
     │◀── initialize response ─────│
     │─── initialized notification─▶│
     │                              │
     │─── tools/list ──────────────▶│  ← 直接发送，不等待
     │◀── tools/list response ─────│
     │                              │
     │   (工具加载成功)              │
```

**修复方案**:

移除阻塞等待 `roots/list` 的代码，初始化完成后直接标记 `initialized = true`，然后发送 `tools/list`。

**修复文件**: `internal/mcp/executor.go`

**修复代码**:

```go
// 旧代码（错误）
e.log.Info("MCP initialized notification sent")
e.log.Info("Waiting for roots/list request...")
line, err = reader.ReadString('\n')  // 阻塞等待
if err != nil {
    e.log.Info("No roots/list request received: " + err.Error())
    proc.initialized = true
    return nil
}
// ... 处理 roots/list ...

// 新代码（正确）
e.log.Info("MCP initialized notification sent")
// Mark as initialized - don't block waiting for roots/list
// roots/list is an optional request from server
proc.initialized = true
e.log.Info("MCP initialization complete")
return nil
```

**验证方法**:

1. 启动 Groot，观察日志无 "Waiting for roots/list request..."
2. MCP 工具加载成功，tools 数 > 0
3. CherryStudio 等其他 MCP Client 能正常访问同一 MCP 服务端

**相关测试用例**:

| 测试点 | 验证内容 |
|-------|---------|
| MCP 工具发现 | `tools/list` 成功返回工具列表 |
| MCP 工具调用 | `tools/call` 正常执行并返回结果 |
| MCP 进程保持 | 进程在初始化后保持运行，不退出 |

**参考文档**: [MCP Protocol Specification - roots](https://spec.modelcontextprotocol.io/specification/2024-11-05/client/roots/)

---

### 7.2 MCP Discovery Context 导致进程退出问题

**发现日期**: 2026-04-24

**问题描述**:

MCP discovery 成功获取工具列表，但后续工具调用时报 `broken pipe` 错误。原因是 discovery 使用的 context 在完成后被 cancel，导致绑定的 MCP 进程被杀死。

**现象日志**:

```
{"message":"Started MCP process for discovery","name":"cmd-exec"}      ← 进程启动
{"message":"MCP initialization complete"}                               ← 初始化成功
{"message":"Discovery response: {...tools...}"}                         ← 工具发现成功
{"message":"Discovered tools from MCP","name":"cmd-exec","count":1}     ← 工具数正确
{"message":"Registered MCP","name":"cmd-exec","tools":1}                 ← 注册成功
... discovery context cancel ...
{"message":"Agent event error: failed to write to stdin: broken pipe"}  ← 后续调用失败
```

**问题原因**:

```go
// manager.go
ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
defer cancel()  // ← discovery 结束时 cancel

// executor.go（旧代码）
cmd := exec.CommandContext(ctx, config.Command, config.Args...)
// ← 进程绑定到 ctx
// ctx cancel → 进程被杀死！
```

| 原因 | 说明 |
|-----|------|
| Context 绑定错误 | MCP 进程绑定到 discovery 的临时 context |
| defer cancel | discovery 函数返回时调用 cancel，杀死进程 |
| 进程生命周期错误 | 进程应该持久运行，不应随 discovery context 结束 |

**错误流程**:

```
Discovery Phase:
    │─── 创建 context（30秒超时）───────────▶
    │─── 启动 MCP 进程（绑定 context）──────▶
    │─── initialize ───────────────────────▶
    │─── tools/list ────────────────────────▶
    │◀── tools/list response ───────────────│
    │─── defer cancel() ────────────────────▶  ← context cancel
    │                                        │
    │   MCP 进程被杀死！                      │
    │                                        │

Tool Call Phase:
    │─── tools/call ────────────────────────▶  ← stdin 已关闭
    │◀── broken pipe ───────────────────────│  ← 进程已不存在
```

**正确流程**:

```
Discovery Phase:
    │─── 创建 discovery context ─────────────▶
    │─── 启动 MCP 进程（独立 context）────────▶  ← 不绑定 discovery context
    │─── initialize ─────────────────────────▶
    │─── tools/list ─────────────────────────▶
    │◀── tools/list response ────────────────│
    │─── defer cancel() ─────────────────────▶  ← 只 cancel discovery 操作
    │                                        │
    │   MCP 进程继续运行                       │
    │                                        │

Tool Call Phase:
    │─── tools/call ─────────────────────────▶
    │◀── tools/call response ────────────────│  ← 正常执行
```

**修复方案**:

MCP 进程使用 `context.Background()`，不绑定到 discovery 请求的 context。

**修复文件**: `internal/mcp/executor.go`

**修复代码**:

```go
// 旧代码（错误）
func (e *ToolExecutor) discoverStdio(ctx context.Context, config *MCPConfig) ([]ToolDefinition, error) {
    ...
    cmd := exec.CommandContext(ctx, config.Command, config.Args...)  // ← 绑定到 ctx
    ...
}

// 新代码（正确）
func (e *ToolExecutor) discoverStdio(ctx context.Context, config *MCPConfig) ([]ToolDefinition, error) {
    ...
    // Use context.Background() for the process to avoid being killed when discovery context is cancelled
    // The process should persist for tool execution after discovery
    cmd := exec.CommandContext(context.Background(), config.Command, config.Args...)  // ← 独立 context
    ...
}
```

同样修复 `ExecuteStdio` 函数中创建新进程的代码。

**验证方法**:

1. 启动 Groot，观察 MCP 工具加载成功（tools 数 > 0）
2. 发送对话请求，触发 MCP 工具调用
3. 观察日志，工具调用成功返回结果，无 broken pipe 错误
4. 多次调用 MCP 工具，进程保持运行

**相关测试用例**:

| 测试点 | 验证内容 |
|-------|---------|
| MCP 进程持久性 | discovery 后进程继续运行 |
| MCP 工具调用 | tools/call 正常执行，返回结果 |
| MCP 多次调用 | 同一进程处理多次工具调用 |
| 进程状态检查 | `/health` 检查 MCP 服务状态 |

**根本原因分析**:

`exec.CommandContext` 的行为：当 context 被 cancel 时，会向进程发送信号（SIGKILL）终止进程。这是 Go 标准库的设计，用于在 context 超时或取消时清理资源。

MCP 进程需要跨多个请求持久运行，不应绑定到单个请求的 context。
## 2026-12-02 直接 Solo/types/conversation-history

| 测试函数 | 验证内容 |
|----------|---------|
| TestSaveChat_ExplicitTopLevelAndChildRecords | 主/Solo 顶层轮次递增；内部不递增、先于父可落库 |
| TestLoadHistory_TopLevelOnly | 成功后 Solo 与主 Agent 历史按时间正常排列，内部/失败/取消排除 |
| TestGetLatestChat_SQLLimitOneAndSkipsInternal | latest 取顶层 Solo，不让内部子任务抢占，使用 SQL limit |
| TestManager_TopLevelHistoryAndContext | 共享上下文与历史包覆盖相同顶层记录，显式内部详情仍可查 |
| TestSaveChatTree_RootAndChildrenOneRound | 被委派记录保存直接发起方的原始 `chat_id`（`parent_chat_id`），沿用顶层记录的轮次 |
| TestGetSession_ReturnsDirectSoloButNotDelegatedChat | 会话历史 HTTP 直接 Solo 可见，执行者/顶层关系正确 |
| TestDetail_GetLatestReturnsDirectSolo | latest HTTP 返回顶层 Solo，不被子任务抢占 |
| TestSearchSessions_FindsDirectSolo | 搜索可命中 Solo，排除内部委派 |

默认 Go 测试不连接任何外部数据库。Postgres 执行过程覆盖见开发报告 `.superpowers/sdd/2026-12-02-solo-chat-history/`（工作进度文件，不供运行服务读取）。
