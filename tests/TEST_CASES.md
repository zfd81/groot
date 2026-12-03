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

> 建表策略为「只新建」：`Migrate` 仅执行各方言的 `CREATE TABLE IF NOT EXISTS` / `CREATE INDEX IF NOT EXISTS`，不含任何 `ALTER TABLE`、`DROP INDEX` 或列/索引存在性探测。结构变更由使用者手工删除历史库后重启生效。原针对历史库的加列与删索引测试（`TestMigrate_AddsStatusColumnToLegacySharedResources`、`TestMigrate_StatusColumnIsIdempotent`、`TestMigrate_DropsLegacyUKSessionRound`、`TestMigrate_NoLegacyIndexIsNoop`）已删除。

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
| TestExecutor_ExecuteLogsCarrySessionID | Execute 产出的每行日志都携带 session_id（真实 sqlite + file logger，走 soloErr 路径），且 task.Error 回写为 subagent_unavailable |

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
- 白名单矩阵：新建（仅 skill 目录内）/上传（skill 目录 + skills/ + mcp/ + subagents/ 及其子目录）
- 读取：文本内容、二进制探测、2MB 超限、读目录 400
- 保存/新建/改名/删除/上传目标的成功与错误码矩阵（404/403/409/413/400）
- Scaffold：skill/mcp/agent 模板生成、重名 409、非法名称/类型 400、名称规则（字母开头、拒绝数字开头与 Unicode 字母）；指定所属子 Agent（生成到 subagents/<agent>/ 下、与主 Agent 同名互不冲突、子 Agent 不存在或不是目录 404、agent 类型携带 agent 参数 400、agent 名非法 400）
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

位于 `internal/ratelimit/limiter_test.go`、`internal/mcp/manager_builtin_test.go`、
`internal/setting/runtime_test.go` 与 `internal/api/handler/setting_test.go`。

覆盖点：

- 限流器：重建后新调用方按新上限、已建桶保留旧容量（取与还落在同一桶）、开关在线关停与恢复、全局桶重建、重建与请求并发（-race）、关停期间在途请求归还不泄漏名额、全局参数未变时桶实例不换、参数归零后全局桶为空、重建与清理协程并发
- 内置工具门控：门控关闭时 GetTools 与 ListTools 均不含该组、ToolCount 同口径、未挂门控的组一律可见、GetTool 尊重门控、同名 MCP 的工具不被挡且同组内置工具仍被挡、一次 GetTools/ListTools 门控各求值一次
- 配置对象（限流）：五项边界表驱动（0 表示不限制、负数与超上限拒绝）、表内缺键保持 YAML、脏数据回落、rows 含五键且不含 cleanup_interval、NaN 拒绝且表内 "NaN" 退回基准值、限流五键经假仓库往返
- 配置对象（调度）：开关往返，尤其 false 能写进表而非回落 YAML 的 true、schedule.enabled 脏值回落与空表回落
- 设置 handler：限流保存后限流器 Config 即刻更新且 CleanupInterval 保持、越界 400 且限流器不变、回读含限流分区、缺 rate_limit 分区 400（消息含 rate_limit）、缺 schedule 分区 400、限流保存后 GET 回读 7/3/true；调度开关经接口往返、调度接口在开关关闭时 503

---

### 1.7 定时任务通知测试

位于 `internal/schedule/notify_test.go`。

| 测试函数 | 测试内容 |
|---------|---------|
| TestNotificationConfig_UnmarshalJSON | 字符串取原值；旧数组 `["webhook"]`、null、字段缺失均解码为空要求 |
| TestNotificationConfig_TaskRoundTrip | 含旧格式通知字段的任务 payload 可加载，序列化往返后通知要求不丢失 |
| TestBuildNotifyInstruction | 成功指令含任务名、ID、状态、结果、要求与约束且不含错误段；失败指令含错误信息；超长结果按上限截断并带截断标记 |
| TestRunner_Notify | 要求为空或全空白时不调用执行器；completed 取成功要求，failed / cancelled 取失败要求；在原会话执行，ID 为 `{sessionID}-notify`，Caller 为 `schedule_notify`，模型取任务定义；执行器返回失败时不 panic |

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
- 鉴权中间件（`TestAuth_InjectsTenantAndUserID`、`TestAuth_InvalidUserIDBecomesEmpty`、`TestAuth_WebCookieHasNoTenant`）：API Key 通过后注入 Key 所属租户与去空白的 `X-User-ID`；非法 `X-User-ID` 归一为空串且不拒绝请求；Web Cookie 凭证为 web 调用方，不注入 tenant_id/user_id
- 归属前置检查（`TestRequireOwner`、`TestOwnsOrAdmin`）：web 调用方放行且 owner 为 nil；租户为空 → 403 `forbidden`"API Key 未绑定租户"；用户为空 → 400 `invalid_request`"缺少或非法的 X-User-ID"；完整身份返回 owner；`ownsOrAdmin` 对 nil owner 仅看存在性，对非 nil owner 要求租户与用户同时匹配
- `POST /chat`（`TestChatHandler_MissingUserIDReturns400`、`TestChatHandler_EmptyTenantReturns403`）：缺 `X-User-ID` → 400；Key 未绑定租户 → 403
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
- `DELETE /sess/{sid}`（`TestDeleteSession_OwnerOK`、`TestDeleteSession_ForeignIs404`、`TestDeleteSession_MissingIs404`、`TestDeleteSession_WebAdminDeletesScheduledSession`、`TestDeleteSession_RunningCancelledThenDeleted`、`TestDeleteSession_RunningWaitTimeout409`、`TestDeleteSession_ConcurrentChatBlockedByPlaceholder`、`TestDeleteSession_PlaceholderRaceReturns409`、`TestDeleteSession_OthersAliveBroadcastsWhenIdle`、`TestDeleteSession_NoOthersAliveDoesNotBroadcast`、`TestDeleteSession_MissingUser400`、`TestDeleteSession_MissingSid400`）：本人删除 → 200 且会话与对话记录全部清空；归属不符 / 不存在 → 404；Web 管理员可删除归属为空的定时任务会话；运行中会话先取消再删除；等待超时 → 409 `chat_still_running` 且数据未删；占位期间并发 `POST /chat` 续聊收到 409；占位被抢先 → 409 且数据未删；本地无活跃对话且集群中有其他存活节点时广播 `chat.cancel`，没有其他存活节点时不广播也不等待宽限期；缺用户 400、`sid` 为空 400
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

位于 `internal/plugin/*_test.go`：`config_test.go`、`discover_test.go`、`assets_test.go`、`venv_test.go`、`supervisor_test.go`、`proxy_test.go`、`manager_test.go`。

覆盖点：

- 全局配置（`config_test.go`）：缺失文件用默认值；显式超时与权限；未知字段/非法时长报错；`ValidPermission` 集合；未知权限值原样保留由发现阶段回退
- 目录发现（`discover_test.go`）：有效插件；权限来自配置；缺少 `app/__init__.py` / `app/main.py` / `requirements.txt`；忽略 `.` / `_` 开头目录；`-`/`_` 换算重名；非法权限回退 `all`；非法命名；符号链接目录按目标识别；断链记为无效；`healthz` 为保留名称
- 嵌入资源（`assets_test.go`）：`EnsureLayout` 创建与幂等、模板内容（基础依赖含 `python-multipart`）；`ExtractSDK` 解压与重复调用；SDK 根目录权限 0755；模板 `main.py` 契约；解压结果不含 `__pycache__` / `.pyc`
- 虚拟环境（`venv_test.go`）：解释器已存在跳过；正常创建；`.venv` 损坏或解释器为目录；`--py` 指定后不回退（`TestEnsureVenv_ExplicitPythonNoFallback`）；版本查询失败、版本输出无法解析（各自独立用例，走默认探测路径）；`.venv` 路径是文件（在存在性检查阶段即报错）；无可用解释器与版本过低；候选回落；venv 创建失败；Windows `py -3` 候选；创建后解释器缺失；基础依赖安装成功/失败尾行；PipPath 平台差异；外部命令均带超时；Windows 删除目录提示用 `rmdir /s /q`
- 子进程监督（`supervisor_test.go`）：就绪进入 `running`；握手令牌与插件清单；SDK 版本不一致；就绪超时；退避重启；健康运行后退避档位重置；连续快速失败后放弃；`stop` 关闭 stdin 并通过进程对象发送终止信号；不响应时升级 Kill；崩溃进程的 stderr 完整进入日志；超长日志行（含 >1MB）截断后管道继续读取；`readLines` 截断语义
- 反向代理（`proxy_test.go`）：方法/路径/查询/请求体转发；剥离伪造 `X-Groot-*`；逐跳头双向剔除（含 `Connection` 列出的额外头）；Web 用户回退；未就绪 503；上游错误 502；响应头超时 504；20MB 流式转发；multipart 流式；未知长度响应逐块透传；`Content-Length: 0` 流式体转为 `NoBody`；请求体上限 413；客户端取消（无正文与带正文）；302 不跟随重定向且原样透传
- Manager 编排（`manager_test.go`）：启动前发现与权限解析；启动前状态；无效插件聚合；健康状态；无插件不拉起进程；`Stop`；SDK 安装失败（root 下 skip）；`permission` 中未识别插件名记录警告；状态 JSON 空数组；plugins 目录缺失或路径不是目录时的停用原因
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

### 1.20 子 Agent 调度加固测试

| 测试函数 | 测试内容 |
|---------|---------|
| TestSubAgentRegistry_HasEntries | 空/非空/Close 后注册表是否有条目 |
| TestShouldMountCallAgent | nil、空、非空注册表的挂载判断 |
| TestToolsHandler_EmptyRegistryHidesCallAgent | 空注册表时 `/tools` 不含 `_builtin` |
| TestCallAgentTool_UnknownAgent | 未注册名称返回工具结果并列出可用名单 |
| TestCallAgentTool_UnknownAgentNoEntries | 空注册表的未注册名称文案 |
| TestCallAgentTool_TaskTooLong | task 超限返回可纠正工具结果 |
| TestCallAgentTool_RunErrorBecomesToolResult | 子 Agent 执行失败回灌为工具结果 |
| TestCallAgentTool_BuildErrorBecomesToolResult | 子 Agent 构建失败回灌为工具结果并释放累加项 |
| TestCallAgentTool_ParentCancelReturnsError | 父 ctx 取消仍返回 error |
| TestCallAgentTool_ExecTimeoutFires | 子 Agent 超时回灌为工具结果 |
| TestCallAgentTool_TaskLimitCountsCharacters | task 上限按字符而非字节 |
| TestCallAgentTool_TruncatesByCharacters | 结果按字符截断且为合法 UTF-8 |
| TestActionForRunError | 连接错误按连接失败终止，其余（MCP/NodeRunError/未识别）一律按 Agent 失败终止 |
| TestScanSubAgentDirs_NameTooLong | 超过 31 字符的子 Agent 目录被跳过 |
| TestGenerateChildChatID_MaxNameFitsColumn | 31 字符名称生成 64 字符 chat_id |
| TestScaffold_NameLimits | agent 名称 31 字符可建、32 字符拒绝（含原有 skill/mcp 规则） |

### 1.21 运行时加固测试（工具开关/子 Agent 引导/ID 上限）

| 测试函数 | 测试内容 |
|---------|---------|
| TestParseChatRequest_ToolOptOut | `tools: []`（含空白）或 `tool_choice: "none"` 置 `DisableTools`；缺省、非空 `tools`、`tool_choice: "auto"`、`tools: null`、`tool_choice: null/{}` 不置位 |
| TestEngine_EffectiveToolsAndMiddlewares | `disableTools` 时 `effectiveTools` / `effectiveMiddlewares` 均为空；未禁用时数量与原值一致（非空） |
| TestSubAgentRegistry_BuildInstruction | 空注册表返回空串；非空时提示段含名单、description、`call_agent` 与「不要使用」时机 |
| TestCallAgentTool_InfoEnumAgentNames | `agent_name` 参数 JSON Schema 的枚举等于已注册子 Agent 名单 |
| TestCallAgentTool_UnknownAgentLogsNames | 未注册名称写排障日志，含请求名、可用名单与 `call_agent` 来源 |
| TestGenerateChildChatID_LongParentCompacts | 超长父 ID 的子 chat ID ≤64 字符且以 `p` 开头；短父 ID 保留可读前缀 |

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
| TestGrootMdHotReload | test_hot_reload.py | GROOT.md 热加载 |
| TestGrootMdPosition | test_hot_reload.py | GROOT.md 位置 |
| TestGrootMdMultipleChanges | test_hot_reload.py | GROOT.md 多次变更 |
| TestGrootMdSpecialCases | test_hot_reload.py | GROOT.md 特殊情况 |
| TestSkillsHotReload | test_hot_reload.py | 技能热加载 |
| TestSkillFormat | test_hot_reload.py | 技能格式验证 |

### 2.7 ID 格式测试

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestSessionIdFormat | test_id_formats.py | Session ID 格式 |
| TestChatIdFormat | test_id_formats.py | Chat ID 格式 |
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

skills/mcp/logs 等为固定目录（目录配置项已裁剪），仅日志目录等少数路径可配置。

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestFixedDirectoryConfig | test_path_config.py | 固定目录（skills/mcp 等不可配置） |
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

### 2.18 调度 API 测试

任务与执行记录已入库（`schedule_tasks` / `schedule_executions` 表）；用例通过
Python sqlite3 直插数据库预置数据，List/Get/History API 直接读库，无需等待
sync_interval 同步周期。非 Leader 或 `schedule.enabled=false` 时端点返回
503 schedule_unavailable，该分支在 CLI 命令组的独立实例用例（TC-CLI-108）上覆盖。

| 测试类 | 测试文件 | 测试内容 |
|-------|---------|---------|
| TestScheduleListAPI | test_schedule_api.py | 列出定时任务（空列表、有数据、状态过滤 active/disabled/archive） |
| TestScheduleGetAPI | test_schedule_api.py | 查询任务详情（存在、不存在） |
| TestScheduleDeleteAPI | test_schedule_api.py | 删除定时任务 |
| TestScheduleDisableAPI | test_schedule_api.py | 禁用定时任务（active → disabled） |
| TestScheduleEnableAPI | test_schedule_api.py | 启用定时任务（disabled → active） |
| TestScheduleArchiveAPI | test_schedule_api.py | 归档定时任务（active/disabled → archive） |
| TestScheduleHistoryAPI | test_schedule_api.py | 查询执行历史（空、有记录，按 started_at 降序） |
| TestScheduleAPIAuth | test_schedule_api.py | 调度 API 认证（401 验证） |
| TestScheduleAPIResponseFormat | test_schedule_api.py | 调度 API 响应格式验证 |
| TestScheduleToolsVisible | test_schedule_api.py | 调度工具在 /web/tools 中可见（Leader + schedule.enabled=true） |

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

### 2.21 多 Agent 系统测试（v3.8 后）

设计 `docs/superpowers/specs/2026-05-24-multi-agent-design.md`、计划 `docs/superpowers/plans/2026-05-28-multi-agent-implementation.md`。Python 系统测试由用户后续落地；以下为人工烟囱测试与覆盖范围清单。

**前置准备**：

```bash
mkdir -p ~/.groot/subagents/echo-agent
cat > ~/.groot/subagents/echo-agent/agent.md <<'EOF'
---
description: 回显测试 Agent，把用户输入原样返回
---

# 回显 Agent

收到任何 task 后，直接返回 task 内容。
EOF

go build -o dist/groot ./cmd/groot
./dist/groot &
sleep 2
```

#### 2.21.1 子 Agent 注册（启动期扫描）

| 场景 | 期望 |
|------|------|
| `subagents/` 目录不存在 | 启动正常，`GET /agents` 仅返回 `groot` |
| `subagents/<name>/agent.md` 缺 description | 启动跳过该目录，日志 ERROR；其它 Agent 正常加载 |
| `subagents/<name>/agent.md` 缺失 | 启动跳过该目录 |
| 子目录名 == `groot`（与主 Agent 同名） | 启动跳过，日志 ERROR |
| 子目录名超过 31 字符 | 启动跳过该目录，日志 ERROR |
| UI 创建 Agent 名称超过 31 字符 | HTTP 400（名称会拼入 VARCHAR(64) 的子 chat_id） |
| `subagents/<name>` 是符号链接到目录 | 正常识别为子 Agent |

#### 2.21.2 Solo 模式（X-Agent-Name header）

```bash
# 已注册 → 用子 Agent 执行
curl -X POST http://localhost:8080/chat \
  -H "X-Agent-Name: echo-agent" \
  -H "Content-Type: application/json" \
  -d '{"instruction":"hello","prompt":""}'

# 未注册 → 400 unknown_agent
curl -s -o /dev/null -w '%{http_code}\n' \
  -X POST http://localhost:8080/chat \
  -H "X-Agent-Name: ghost-agent" \
  -H "Content-Type: application/json" \
  -d '{"instruction":"x"}'
# Expected: 400

# X-Agent-Name=groot → 等价于不传（走主 Agent 编排模式）
```

| 场景 | 期望 |
|------|------|
| `X-Agent-Name` 已注册 | 用子 Agent 的 instruction / MCP / skill 执行 |
| `X-Agent-Name` 未注册 | HTTP 400，body 含 `unknown_agent` |
| `X-Agent-Name: groot` | 等价于不传 header，走主 Agent 编排模式 |
| Solo 模式 ChatRecord.AgentName | 持久化到 memory 的字段含子 Agent 名 |

#### 2.21.3 编排模式（call_agent 工具）

主 Agent 通过 `call_agent` 工具描述发现子 Agent；`groot init` 创建的是空 GROOT.md，不写调度引导。

```bash
curl -X POST http://localhost:8080/chat \
  -H "Content-Type: application/json" \
  -d '{"instruction":"调用 echo-agent，让它回显「test」","prompt":""}'
```

| 场景 | 期望 |
|------|------|
| 主 Agent 工具列表含 `call_agent` | 仅在已注册 ≥1 个子 Agent 时出现；空注册表时主 Agent 工具列表与 `/tools` 都不含 `call_agent` / `_builtin` |
| `call_agent(agent_name, task)` 委托 | 子 Agent 接收 task 并执行 |
| 子 Agent SSE 事件透传 | 事件 JSON 含 `agent_name` 字段（子 Agent 名） |
| 子 Agent ChatRecord chatID 含父前缀 | 形如 `<parent_chat_id>_<HHMMSSmmm>_<r4>_<agent_name>` |
| `call_agent` task 超 `max_task_length` | 返回可纠正的工具结果（非 error 事件），模型可缩短后重试 |
| 子 Agent 结果超 `max_result_length` | 截断，开头加警告标记 |
| task / 结果含中文 | 上限与截断按字符计，截断结果仍是合法 UTF-8 |
| 未注册的 `agent_name` | 返回工具结果，列出当前可用名单 |
| 子 Agent 执行失败/超时 | 返回工具结果，主对话继续 |
| 非 MCP 的 `NodeRunError` | SSE 一条 `error` + `[DONE]`，ChatRecord `status=failed` |
| MCP 工具调用失败 | SSE 一条 `error` + `[DONE]`，ChatRecord `status=failed`；不经 `tool_result` 下发，本轮不再继续 |
| 请求 `tools: []` 或 `tool_choice: "none"` | 本轮模型看不到任何工具，SSE 无 `tool_calls`；MCP 工具、`call_agent` 与 skill 均不执行 |
| 挂载 `call_agent` 时的系统提示 | 末尾包含子 Agent 名单与使用时机；`agent_name` 参数枚举为已注册子 Agent 名；未挂载（空注册表）时提示段与枚举都不出现 |
| 超长父 chat ID（如定时任务） | 子 chat ID 字符数 ≤64，父前缀替换为 `p` + 16 位十六进制摘要；短父 ID 仍保留 `{父ID}_` 前缀 |
| 并发超 `sub_agent.max_concurrency` | FIFO 排队（`semaphore.Weighted`） |
| Token 累加 | 子 Agent token 累计回到父 chat 的 ChatRecord |

#### 2.21.4 API 行为

| 接口 | 验证内容 |
|-----|---------|
| `GET /agents` | `groot` 首位 + 已注册子 Agent；每条含 `name`/`description`/`skills` |
| `GET /skills` | 主 Agent skills（=不传 header 或 `X-Agent-Name: groot`） |
| `GET /skills` + `X-Agent-Name: db-agent` | 返回 db-agent 的 skills（= `subagents/db-agent/skills/`） |
| `GET /skills` + 未知 Agent | HTTP 400 unknown_agent |
| `GET /tools` | 主 Agent MCP 工具 |
| `GET /tools` + `X-Agent-Name: db-agent` | 子 Agent MCP 工具 |
| `GET /chat/status/:sid` | 活跃 chat 时 `progress.sub_agents` 含当前运行的子 Agent 数组 |

#### 2.21.5 Skills 热插拔（subagents/*/skills/）

| 操作 | 期望 |
|------|------|
| 在 `subagents/<name>/skills/` 下新增 `SKILL.md` | watcher 触发回调，日志记录「子 Agent skills 变更触发重新加载」 |
| 在 `subagents/<name>/agent.md` 修改 | watcher 不响应（仅监听 skills 子目录变更） |
| 在 `subagents/<name>/mcp/` 修改 | watcher 不响应 |

#### 2.21.6 init 行为

| 操作 | 期望 |
|------|------|
| `groot init` 全新目录 | 创建 `subagents/` 子目录 |
| `groot init` 全新目录 | 创建空的 `GROOT.md`（不写调度引导内容） |
| `groot init` 已有 `GROOT.md` | 跳过不覆盖用户内容 |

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
| TC-WEB-012 | test_web_auth.py | Web Cookie 通行 API 组端点（/sess/history、/schedule，等同 all 权限） |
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
| TC-CLI-101 | test_cli_commands.py | `groot init` 生成 bootstrap.yaml（权限 0600、全注释模板、不含密钥）、GROOT.md 与 skills/mcp/subagents/logs 目录，不生成 config.yaml/env.yaml |
| TC-CLI-102 | test_cli_commands.py | 重复 init 跳过已有文件，bootstrap.yaml 内容不被覆盖；未知 flag 报错退出 |
| TC-CLI-103 | test_cli_commands.py | `groot --help` 含 init/status/tail/user，不含已移除的 chat/schedule/push/pull/diff 子命令 |
| TC-CLI-104 | test_cli_commands.py | `groot status` 目标端口无实例：打印「未检测到运行中的 Groot 实例」，退出码 0 |
| TC-CLI-105 | test_cli_commands.py | `groot status` 对运行中共享服务输出健康信息（状态/端口） |
| TC-CLI-107 | test_cli_commands.py | `groot user reset -y` 空表：提示「用户表为空」，退出码 0 |
| TC-CLI-108 | test_cli_commands.py | 独立实例全流程：空库弱密码 setup 400 → setup 成功 → schedule 未启用时 /schedule 返回 503 schedule_unavailable → user reset -y 后 needs_setup 回到 true |

### 2.26 文件面板 API 测试

文件面板 `/web/files/*` 系统测试（`test_files_api.py`，登录会话 Cookie 认证）。

- 认证：未登录 401
- 安全：groot.db* 列表隐藏 + 直接访问 404；穿越归一化；config.yaml（迁移遗留文件）只读 403
- CRUD 全流程：scaffold → 新建 → 保存 → 读取 → 改名 → 删除（含非空目录 409）
- 上传：mcp/ 允许、logs/ 403

### 2.27 会话租户与用户隔离（待运行）

系统测试统一以租户 `pytest`、用户 `pytest-user` 调用会话类接口（`conftest.py` 的
`bootstrap_api_key` 创建 Key 时携带 `tenant_id`，`api_headers` fixture 携带 `X-User-ID`）。
以下覆盖点由用户在真实服务上运行验证（用两把不同租户的 Key、或同一把 Key 换 `X-User-ID`）：

| 用例编号 | 测试内容 |
|---------|---------|
| TC-TENANT-001 | 续聊归属不符：用户 A 创建会话，用户 B 携带该 sid 调 `POST /chat` → 响应头 `X-Session-ID` 为新 sid，A 的会话轮次不变 |
| TC-TENANT-002 | 归属不符的运行中会话：A 的会话正在执行时，B 携带该 sid 调 `POST /chat` → 不返回 409，直接开启新会话 |
| TC-TENANT-003 | `GET /chat/status/{sid}`：B 查询 A 正在运行的会话 → 200 `idle`、`round_count=0`、`chat=null` |
| TC-TENANT-004 | 跨租户同名用户互不可见：两把不同租户的 Key 使用相同 `X-User-ID`，各自的 `/sess/history`、`/sess/search`、`/sess/{sid}` 互不可见（`/sess/{sid}` 返回 404） |
| TC-TENANT-005 | 无租户 Key 调用会话类接口 → 403 `forbidden`"API Key 未绑定租户"（需直接向 `api_keys` 表写入 `tenant_id=''` 的 Key 构造） |
| TC-TENANT-006 | 缺少或非法 `X-User-ID`（空、含空格、超 64 字符）调用 `/chat`、`/chat/status/x`、`/sess/history`、`/sess/search?q=a` → 400 `invalid_request`；`/audio/transcriptions`、`/schedule` 不受影响 |
| TC-TENANT-007 | Web 登录 Cookie 调用 `/sess/history`、`/sess/{sid}` 不带 `X-User-ID` → 200，且可见全部租户的会话 |
| TC-TENANT-008 | `POST /web/apikeys` 缺 `tenant_id` / 纯空白 / 含非法字符 → 400 `invalid_tenant`；创建响应与列表含 `tenant_id` |

---

### 2.28 对话中止与会话删除（待运行）

以下覆盖点由用户在真实服务上运行验证（stop 用例需要一条执行时间足够长的指令；集群用例需要两个共用 MySQL/PostgreSQL 的节点）：

| 用例编号 | 测试内容 |
|---------|---------|
| TC-STOP-001 | 中止运行中对话：发起 `POST /chat`（长任务），读取响应头 `X-Session-ID`/`X-Chat-ID` 后调 `POST /chat/{sid}/{cid}/stop` → 200 `success`；SSE 流以 `[DONE]` 正常收尾；`GET /chat/{sid}/{cid}` 的 `chat.status` 为 `cancelled`；`GET /chat/status/{sid}` 回到 `idle` 且 `last_message.status` 为 `cancelled` |
| TC-STOP-002 | 中止已结束对话（集群中没有其他存活节点时）：对已完成的 `cid` 调 stop → 409 `chat_not_running`；`cid` 与活跃对话不匹配同样 409 |
| TC-STOP-003 | 中止归属不符或不存在的会话 → 404 `session_not_found`，响应体与 `GET /sess/{sid}` 的 404 一致；缺 `X-User-ID` → 400；无租户 Key → 403 |
| TC-STOP-004 | 集群两节点：对话在节点 A 执行，向节点 B 发送 stop → 202 `accepted`；数秒内节点 A 的 SSE 流收尾，记录状态为 `cancelled` |
| TC-DEL-001 | 删除空闲会话：`DELETE /sess/{sid}` → 200 `{"status":"success","session_id":...}`；随后 `GET /sess/{sid}`、`GET /chat/{sid}` → 404；`GET /chat/status/{sid}` → `idle`、`round_count=0`；`/sess/history` 不含该会话 |
| TC-DEL-002 | 删除运行中会话：会话正在执行对话时调 DELETE → 对话被中止，SSE 流收尾后接口返回 200；会话与对话记录全部清空 |
| TC-DEL-003 | 删除归属不符或不存在的会话 → 404 `session_not_found`；缺 `X-User-ID` → 400；无租户 Key → 403 |
| TC-DEL-004 | 权限点隔离：仅含 `delete` 权限的 Key 可 `DELETE /sess/{sid}` → 200，但 `GET /sess/{sid}` → 403 `forbidden`；仅含 `session` 权限的 Key 调 DELETE → 403 |
| TC-DEL-005 | Web 登录 Cookie 删除定时任务产生的会话（归属为空）→ 200 |
| TC-DEL-006 | `POST /web/apikeys` 以 `permissions: ["delete"]` 创建 Key → 200，列表中回显 `delete` |

---

### 2.29 会话标题（待运行）

以下覆盖点由用户在真实服务上运行验证（跨租户用例需要两把不同租户的 Key）：

| 用例编号 | 测试内容 |
|---------|---------|
| TC-TITLE-001 | 新建会话标题：以 150 字符的指令调 `POST /chat` 新建会话，`GET /sess/history` 中该会话的 `title` 为指令去首尾空白后的前 100 个字符（按 Unicode 字符计数，无省略号）；`GET /sess/{sid}` 的 `session.title` 与之相同 |
| TC-TITLE-002 | 重命名生效：`PATCH /sess/{sid}` 携带 `{"title": "新标题"}` → 200 `{"status":"success","session_id":...,"title":"新标题"}`；随后 `GET /sess/history`、`GET /sess/{sid}`、`GET /sess/search?q=<该会话指令关键词>` 返回的 `title` 均为 `新标题` |
| TC-TITLE-003 | 标题校验：`title` 为空串 / 纯空白 / 101 个字符 → 400 `invalid_request`"标题不能为空，且长度不能超过 100 个字符"；请求体非 JSON 或 `title` 为数字 → 400 "请求参数错误"；失败后 `GET /sess/{sid}` 的 `title` 不变 |
| TC-TITLE-004 | 跨租户重命名：租户 B 的 Key（或同租户不同 `X-User-ID`）对租户 A 的 sid 调 PATCH → 404 `session_not_found`，响应体与 `GET /sess/{sid}` 的 404 一致；A 的标题不变；缺 `X-User-ID` → 400；无租户 Key → 403 |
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

---

## 三、Python 插件与 SDK 单元测试（pytest）

位于 `tests/plugins/`，属于单元测试，与 Go 测试同级。`tests/plugins/conftest.py` 自动把
`internal/plugin/sdk` 与 `plugins/asr-router` 注入 `sys.path`，无需手动设置 `PYTHONPATH`。
运行：`tests/plugins/.venv/bin/pytest tests/plugins -v`（依赖见 `tests/plugins/requirements.txt`）。

### 3.1 SDK 测试（tests/plugins/sdk）

| 测试文件 | 测试内容 |
|---------|---------|
| `test_errors.py` | 错误信封字段；`param`/`code` 缺省为 `None` |
| `test_identity.py` | 六个 `X-Groot-*` 头映射到身份字段；缺头为空串；FastAPI 依赖注入 |
| `test_launcher.py` | 入口契约加载；路由注册；令牌校验与 `/healthz` 放行；`/healthz` 返回各插件就绪状态；身份依赖；`APIError` 与校验错误信封；单个插件启动失败隔离；路由注册失败隔离为 503；逆序 `shutdown`；405 信封；就绪行与生命线；非 UTF-8 stdout 仍上报就绪行；握手令牌与清单；导入失败 503 占位路由；`--dev` 扫描跳过保留名 `healthz` |
| `test_py39_compat.py` | AST 静态检查：SDK 所有用 `X \| None` 注解的模块都带 `from __future__ import annotations`（3.9 兼容） |

### 3.2 asr-router 测试（tests/plugins/asr-router）

| 测试文件 | 测试内容 |
|---------|---------|
| `test_audio.py` | 16kHz 解码；8kHz 重采样；时长下限/上限；超长音频凭文件头拒绝、不全量解码；50MB 上限；非法音频 `unsupported_type`；ffmpeg 命令带 `-t` 与 timeout；ffmpeg 超时转 400 信封 |
| `test_labels.py` | `zh mandarin`、`en`、`zh yue`、未知标签、三字段取前二；语言为 `und` 时不带方言 |
| `test_lid.py` | 模型目录环境变量与默认值；平台判定；缺模型报错；候选解析；特征提取在后端锁内执行；真实模型用例在无 MLX/无模型时 skip |
| `test_main.py` | 检测成功/`und`/无候选；缺 `file`；后端未就绪 503；启动失败 503；身份透传；`shutdown` 释放后端；非音频扩展名在读取请求体前返回 400 `unsupported_type`；超限上传凭 `UploadFile.size` 在读取前返回 413 |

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
| 设置弹窗 | 六个分类均可打开：通用（主题）、模型、Skills、MCP 工具（按服务分组）、子 Agents、修改密码 |
| 仪表盘 | 服务状态、运行时长、LLM 连通、版本、会话总数、Skills 数、MCP 工具数、MCP 服务列表均有数据 |
| 首次初始化 | 用户表为空时自动进入创建用户页；密码不足 8 位 / 两次不一致被拦截；创建成功跳转登录页 |
| 登录流程 | 未登录访问任意页面跳转登录页，登录成功进入聊天页，登出回到登录页 |
| 修改密码 | 设置 → 账户中修改密码；原密码错误报错；成功后其他浏览器会话失效、当前会话保留 |
| 用户重置 | `groot user reset` 后（重启服务）重新进入创建用户流程 |
| 话筒可见性 | 设置 → 通用 → 语音中选择识别模型后，聊天输入框立即显示话筒；清空识别模型后话筒消失，「识别后自动发送」开关置灰 |
| 识别模型失效 | 将所选识别模型禁用（需先取消其默认标记）后，话筒显示警告态，点击提示「所选识别模型不可用，请在设置中重新选择」且不录音 |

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

---

## 六、统计汇总

| 测试类型 | 测试类/函数数 | 测试文件数 |
|---------|-------------|-----------|
| Go 单元测试 | 1257 个函数 | 136 |
| Python 系统测试 | 419 个测试（pytest --collect-only） | 34 |
| Python 插件与 SDK 单元测试 | 51 个测试（pytest --collect-only，其中 1 个需 MLX 模型会 skip） | 7 |

**总计**: 约 1727 个测试点覆盖核心功能。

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
| TestMigrate_ParentChatIDColumnEveryDialect | 三方方言 `parent_chat_id` 建表和 SQLite 幂等补列 |
| TestMigrate_ParentChatIDBackfillShortAndCompactParent | SQLite 原父 ID 和压缩父 ID 回填原始关系，重复执行安全 |
| TestMigrate_ParentChatIDBackfillRequiresParent | 不将无真实父记录的独立 Solo 误标成委派 |
| TestMigrate_ParentChatIDBackfillsWhenColumnAlreadyExists | 新 Father 后到时具有已有字段也能补回关联 |
| TestMigrate_ParentChatIDEarlyExitSkipsTopLevelSolo | 纯顶层 Agent 记录是空候选，不对只读旧库尝试 UPDATE |
| TestMigratePostgresParentChatIDIntegration | 通过 PGURL 显式指定临时 Postgres，实测旧表补列与短、长父 ID 回填；默认跳过 |
| TestSaveChat_ExplicitTopLevelAndChildRecords | 主/Solo 顶层轮次递增；内部不递增、先于父可落库 |
| TestLoadHistory_TopLevelOnly | 成功后 Solo 与主 Agent 历史按时间正常排列，内部/失败/取消排除 |
| TestGetLatestChat_SQLLimitOneAndSkipsInternal | latest 取顶层 Solo，不让内部子任务抢占，使用 SQL limit |
| TestManager_TopLevelHistoryAndContext | 共享上下文与历史包覆盖相同顶层记录，显式内部详情仍可查 |
| TestCallAgentTool_PersistsOriginalParentChatID | 内部委派原始父 ID（含长 ID）完整保存、不占轮次 |
| TestGetSession_ReturnsDirectSoloButNotDelegatedChat | 会话历史 HTTP 直接 Solo 可见，执行者/顶层关系正确 |
| TestDetail_GetLatestReturnsDirectSolo | latest HTTP 返回顶层 Solo，不被子任务抢占 |
| TestSearchSessions_FindsDirectSolo | 搜索可命中 Solo，排除内部委派 |

默认 Go 测试不连接任何外部数据库。Postgres 执行过程覆盖见开发报告 `.superpowers/sdd/2026-12-02-solo-chat-history/`（工作进度文件，不供运行服务读取）。
