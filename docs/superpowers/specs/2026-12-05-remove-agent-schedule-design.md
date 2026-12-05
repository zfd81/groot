# 移除 Agent 定时任务层设计文档

**日期**：2026-12-05
**状态**：实现稿
**作者**：zfd81 + Claude

---

## 一、功能设计

### 1.1 功能概述

Groot 提供一套进程内调度能力，由 `internal/scheduler` 封装 gocron，供系统内置作业在固定时刻或周期运行。作业的注册、启停与内容全部由 Go 代码决定，模型、对话与对外 API 都不参与作业的创建、修改和触发。

当前唯一的内置作业是集群消息清理：Leader 实例每天 03:00 删除超过保留期（30 天）的集群消息及其孤立消费记录。调度器随 Leader 身份启停，非 Leader 实例不运行任何调度作业。

这个形态解决的是"无人值守的模型执行通道"问题：模型在一次对话中给出的指令只在本次对话内执行，用户离开后系统不会按时间表再次把任意指令交给模型执行。需要周期执行的事情，只能以 Go 代码的形式加入系统内置作业。

### 1.2 能力清单

1. **调度引擎**：创建与启停调度器；注册 cron、一次性、固定间隔、每日定点四类作业；按标签移除作业；限制同时运行的作业数。
2. **系统作业注册**：Leader 当选时创建调度器并注册内置作业；失去 Leader 时停止调度器。作业以 Go 函数形式提供，注册点在 `cmd/groot/main.go` 的 Leader 回调中。
3. **并发上限**：调度器按 `bootstrap.yaml` 的 `schedule.max_concurrent_tasks` 限制并发作业数，超限时按"重排"策略处理。
4. **边界**：系统不提供面向模型的调度工具，不提供调度类 REST 接口与权限点，不提供调度开关，不建立定时任务与执行记录的数据表。MCP 工具只来自外部 MCP 配置。

### 1.3 设计细节

#### 1.3.1 装配

`cmd/groot/main.go` 只保留一个 `*scheduler.Scheduler`：

- `startLeaderTasks`：按 `cfg.Schedule.MaxConcurrentTasks` 创建调度器；注册每日 03:00 的集群消息清理作业（标签 `system-cluster-message-cleanup`、`cleanup`）；调用 `Start()`。
- `stopLeaderTasks`：调用 `Stop()` 并将变量置空。
- 不再构造任何定时任务应用层对象，`api.NewServer` 不再接收调度管理器参数。

`internal/scheduler` 的 `AddCron / AddOnce / AddDuration / AddDaily / RemoveByTag` 全部保留，作为后续内置作业的通用注册入口。

#### 1.3.2 配置

- `bootstrap.yaml` 的 `schedule` 节只保留 `max_concurrent_tasks`，默认 3。
- `sync_interval` 不再是配置项；旧文件里残留的键由 `yaml.Unmarshal` 忽略，不报错。
- `config.ScheduleConfig` 只保留 `MaxConcurrentTasks`。
- `setting.RuntimeSettings` 不含调度字段，`Runtime()` 与 `RuntimeStatic()` 都不返回 `Schedule`；`AssembleConfig` 直接以 `s.static.Schedule.MaxConcurrentTasks` 填充 `config.Config.Schedule`。调度并发只来自 `bootstrap.yaml`，不进配置表，也不出现在 Web 设置接口中。
- 配置表不再读写 `schedule.enabled`。旧库中已存在的该行原样保留，没有读取方，不影响行为。

#### 1.3.3 数据

- 新建数据库不创建 `schedule_tasks` 与 `schedule_executions`，三种方言的建表语句与索引一并去掉。
- 现有数据库中的这两张表及其数据保持原样：不执行 `DROP TABLE`、`DELETE`、`UPDATE`，也不做结构探测。符合"只新建、不改写"的建表约定。
- 服务启动不再扫描这两张表，库中遗留的任务不会被执行，也没有接口查看其内容。
- 旧任务执行时写入的会话与对话记录（`memory_sessions` 归属为空、`memory_chats.caller = "schedule"`）按普通会话保留：Web 管理员仍可在会话列表、详情与搜索中看到并删除它们，不按 `caller` 或空归属做隐藏。

#### 1.3.4 内置工具

- `internal/mcp` 的内置工具注册与可见性门控机制整体去掉：`builtinTools`、`builtinGates`、`SetBuiltinGate`、`RegisterBuiltinTools`、`UnregisterBuiltinTools` 及相关过滤逻辑全部移除。
- `GetTools / GetTool / ListTools / ToolCount` 只反映外部 MCP 的工具。
- `ToolInfo.MCP` 继续表示工具所属的外部 MCP 名称。

#### 1.3.5 HTTP 与权限

- 删除 `/schedule` 及 `/schedule/:id`、`/disable`、`/enable`、`/archive`、`/history` 路由与 handler。
- `repo.ValidPermissions` 去掉 `schedule`，变为 `chat / status / detail / history / session / delete / all`。
- 插件权限白名单 `internal/plugin/config.go` 的 `validPermissions` 同步去掉 `schedule`；`permissionFor` 对未知值的既有回退规则不变，因此旧 `plugin.yaml` 中声明了 `schedule` 的插件按 `all` 处理，即只有持 `all` 权限的 Key 能访问。
- 已存在的 API Key 若带有 `schedule` 权限，认证与使用不受影响（读取路径不做权限集合校验），只是没有路由会匹配该权限点；新建或修改 Key 时该权限点被拒绝。
- Web API Key 创建面板的权限选项与 `docs/plugin-development.md` 的可用权限点清单同步去掉 `schedule`。
- 删除 `schedule_not_found` 与 `schedule_unavailable` 两个错误码及调度路径映射。

#### 1.3.6 Web 设置

- 运行时配置请求与响应不再包含 `schedule` 分区；设置面板去掉"允许创建定时任务"开关；中英文文案删除对应键；前端默认值与深拷贝函数同步去掉该字段。
- 客户端若仍提交 `schedule` 字段，后端 JSON 解码忽略未知字段，不报错。

#### 1.3.7 文档

- **用户手册**：README 全量清理面向用户的定时任务能力说明，包括功能表、架构图、配置示例与字段表、`/schedule` API 章节、权限表、定时任务问答与示例、运行时数据清单、会话归属说明、错误码速查、集群 Leader 职责中的用户任务描述、变更记录中的能力描述；保留调度器构造参数与集群消息清理的说明。README 是唯一按"当前能力"逐段改写的文档。
- **当前行为规格**：`2026-04-18-groot-agent-design.md`、`2026-09-02-jwt-apikey-auth-design.md`、`2026-11-02-openai-compatible-rest-api-design.md`、`2026-11-05-db-schema-create-only-design.md`、`2026-09-27-bootstrap-config-design.md`、`2026-05-16-api-design.md` 在「迭代说明」中追加一条指向本文档的记录，并修正其中直接描述当前表数量、权限点、API 清单的段落；不重写历史设计正文。
- **已废弃规格**：`2026-05-11-schedule-design.md` 与 `2026-09-30-schedule-notification-design.md` 在文首标注已废弃并指向本文档。
- **历史记录**：其余规格（含 `docs/superpowers/specs/archive/` 与各文档的既有迭代说明）保持原样，不追改。

#### 1.3.8 测试

- 删除 `internal/schedule`、`internal/repo/scheduledb` 相关单元测试，以及 `internal/mcp/manager_builtin_test.go`；更新 `internal/plugin/config_test.go` 的合法权限集合断言。
- 更新 `internal/db`、`tests/sysdb` 的表清单断言；`tests/sysdb` 不再对两张调度表执行 `DELETE FROM`，也不再调用 `testSchedule`；更新 `internal/api/handler/setting_test.go`、`internal/setting/*_test.go` 中的调度相关用例；更新 `internal/config/migrate_legacy_test.go` 的旧配置迁移断言。
- 删除 `tests/python/test_schedule_api.py`；更新其余 Python 用例中引用 `/schedule`、`schedule` 权限点与配置分区的断言；更新 `tests/TEST_CASES.md`。

### 1.4 行为与兼容性

- 旧库中已存在的定时任务不再执行，哪怕旧配置里 `schedule.enabled` 为 true。
- 旧的执行历史与任务定义只保留在数据库中，系统不提供读取入口，也不主动删除。
- 旧 `bootstrap.yaml` 可以直接使用；`sync_interval` 被忽略，`max_concurrent_tasks` 继续生效。
- 调度器仍只在 Leader 上运行；集群消息清理行为不变。

---

## 二、迭代说明

### 2.1 与上一版差异

**移除**

| 层 | 内容 |
|---|---|
| 应用层 | `internal/schedule` 整包：8 个内置工具、Manager、Engine、Runner、notify、sync、Storage、types、idgen、repo 接口 |
| 持久化 | `internal/repo/scheduledb`、`internal/repo/schedule.go`、`repofactory` 的 `Schedule` 字段 |
| HTTP | `internal/api/handler/schedule.go`、`/schedule/*` 路由、`NewServer` 的调度管理器参数 |
| 配置与设置 | `KeyScheduleEnabled`、`Settings.Schedule()`、`scheduleFrom`、`defaultScheduleEnabled`、`RuntimeSettings.Schedule`、`ScheduleSettings`、旧配置迁移中的 `ScheduleEnabled` |
| 权限与错误码 | `schedule` 权限点（含插件白名单、前端选项、插件文档）、`/schedule` 路径映射、`schedule_not_found`、`schedule_unavailable` |
| 内置工具机制 | `BuiltinGroupSchedule`、内置工具注册与门控 |
| 建表 | `schedule_tasks`、`schedule_executions` 两种表及其索引（仅删除新建语句） |
| 系统作业 | 每 `sync_interval` 重注册 active 任务的 `system-sync` 作业 |
| Web UI | 设置面板调度开关、`runtime.ts` 的 `schedule` 分区、中英文文案 |
| 文档与测试 | README 相关章节、两份调度设计文档、`test_schedule_api.py` 及相关断言 |

**保留**

- `internal/scheduler` 全部方法（cron / once / duration / daily / RemoveByTag）。
- 每日 03:00 的集群消息清理作业与 Leader 启停机制。
- `gocron` 依赖。

**调整**

- `bootstrap.yaml` 的 `schedule` 节只保留 `max_concurrent_tasks`，去掉 `sync_interval`。
- `config.ScheduleConfig` 只保留 `MaxConcurrentTasks`。
- `setting.RuntimeStatic()` 的构造参数说明由"限流回收周期、调度并发与同步周期"改为仅"限流回收周期"：调度并发不再经由运行时配置传递。
- 新库的表数量由 12 张变为 10 张。

**数据**

- 旧库的两张调度表与全部数据原样保留，不迁移、不清空、不删除；旧任务不再执行。
