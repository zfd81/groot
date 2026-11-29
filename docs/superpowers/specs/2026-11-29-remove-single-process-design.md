# 单进程模式移除设计文档

## 一、功能设计

### 1.1 功能概述

Groot 服务以「监督进程 + 工作进程」的双进程模型运行，这是唯一的启动方式。使用者执行 `groot` 启动的是监督进程，它拉起一个同二进制的工作进程承担全部业务（配置、MCP、Skills、数据库、HTTP 服务、集群心跳等）；监督进程只负责拉起、看护与转交关闭请求。

进程角色由两条信息判定：监督进程拉起工作进程时设置环境变量 `GROOT_SUPERVISED=1`，工作进程据此识别自己；没有该环境变量且无子命令时即为监督进程。`init`、`status`、`tail`、`user`、`plugins` 子命令不经过监督进程。

### 1.2 能力清单

| 能力 | 说明 |
|---|---|
| 双进程运行 | `groot` 启动监督进程，业务全部在工作进程中执行 |
| 优雅重启 | 工作进程走完整关闭流程后以退出码 3 退出，监督进程重新拉起新工作进程 |
| 崩溃自愈 | 工作进程异常退出时按指数退避重新拉起，连续快速失败达到上限后放弃并报错退出 |
| Web 重启入口 | 集群管理面板对任意实例提供「重启」按钮 |
| 跨实例重启 | 通过集群消息把重启指令投递到目标实例 |
| 状态可见 | `/web/health` 与 `groot status` 展示进程模式 `supervised` 与工作进程 PID |

### 1.3 角色与进程模型

角色枚举只有两种：

| 角色 | 判定 | 行为 |
|---|---|---|
| 工作进程（Worker） | 环境变量 `GROOT_SUPERVISED=1` | 运行业务，接入生命周期控制器，接受重启指令 |
| 监督进程（Supervisor） | 其余情况 | 拉起工作进程，按退出码决定重试或退出，不加载业务、不监听 HTTP |

角色判定顺序：有子命令 → 执行子命令；环境变量 `GROOT_SUPERVISED=1` → 工作进程；其他 → 监督进程。

退出码约定保持不变：0 正常结束（监督进程随之退出）；3 请求重启（立即重新拉起）；其他视为异常（按退避策略重新拉起）。关闭通知仍通过监督进程关闭 stdin 管道实现。

### 1.4 重启能力

只有工作进程对外提供 HTTP 服务，因此任何能收到重启指令的实例都具备重启能力：

- `Controller.RequestRestart()` 直接请求以 `ReasonRestart` 停止，不再有角色能力判断与拒绝分支。
- 生命周期集群消息处理器收到 `restart` 指令后延迟触发重启，不再做能力预检。
- `POST /web/cluster/:reg_id/restart` 只处理「实例不存在（404）」「消息服务不可用（500）」「投递失败（500）」与成功（202）四种结果，不存在「实例不支持重启（409）」。
- 前端集群面板不处理 `restart_unsupported` 错误码。

### 1.5 状态展示

`/web/health` 的 `environment.process_mode` 取值：

| 值 | 含义 |
|---|---|
| `supervised` | 工作进程，由监督进程看护，支持重启 |

`groot status` 对应显示「进程模式: 监督进程 + 工作进程（支持重启）」与「PID: <工作进程 PID>」。

### 1.6 行为不变项

以下行为与移除前完全一致，本次改动不触及：

- 监督进程的拉起、stdin 管道关闭通知、35 秒超时强制 Kill、指数退避与连续失败上限。
- 工作进程的信号处理、二次信号强制退出、30 秒优雅关闭超时与关闭顺序。
- 退出码 0 / 3 / 其他的语义与监督进程的响应。
- 集群重启消息的投递、过期、去重、消费记录与 reg_id 变化防重放。
- `init`、`status`、`tail`、`user`、`plugins` 子命令。
- `/web/health` 的 `pid` 字段与 `POST /web/cluster/:reg_id/restart` 的正常成功路径。

## 二、迭代说明

### 2.1 与上一版差异

- 移除：命令行参数 `--single-process`（含 `-h` 帮助与示例中的条目）。
- 移除：`lifecycle.RoleSingle` 角色、`DetectRole` 的单进程参数与分支、`ProcessMode` 的 `single` 返回值。
- 移除：`Controller` 对角色能力的依赖，`RestartSupported`、`ErrRestartUnsupported`；控制器不再需要构造时传入角色。
- 移除：生命周期集群消息处理器中的「不支持重启」预检。
- 移除：`api/handler.ClusterHandler` 的 `restartSupported` 字段、构造参数与 409 `restart_unsupported` 响应。
- 移除：前端集群面板的 `restart_unsupported` 分支与中英文 i18n 文案 `cluster.restartUnsupported`。
- 移除：`groot status` 的 `single` 模式文案。
- 调整：README 的「启动服务」「命令行工具」「健康检查」三处不再提及单进程模式。
- 调整：`tests/TEST_CASES.md` 中单进程相关用例改为角色能力移除后的描述。
- 保留：`docs/superpowers/specs/2026-09-22-instance-restart-design.md` 与对应计划作为历史记录不改写；本文件取代其中单进程模式相关描述。

### 2.2 兼容性影响

- 命令行：仍以 `groot --single-process` 启动的部署会在参数解析阶段失败（未知参数）。仓库内没有脚本、systemd 单元或容器配置使用该参数，已核查。
- HTTP API：`POST /web/cluster/:reg_id/restart` 不再返回 409 `restart_unsupported`。该状态只可能出现在单进程实例上，移除后不存在。
- 健康检查：`process_mode` 不再出现 `single`，只会是 `supervised`。

### 2.3 不做的事

- 不提供替代的调试开关。若将来调试确有单进程需求，另行设计内部环境变量，不恢复公开命令行参数。
