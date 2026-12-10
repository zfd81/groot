# 主机与实例资源监控实施计划

> **历史文档，禁止再执行：** 本计划已被 `docs/superpowers/plans/2026-12-10-realtime-instance-monitoring.md` 及对应实时设计取代。当前实现按需直接查询本机/远端快照，不使用 Collector、`instance_metrics`、定时 UPSERT、stale 或 5 秒轮询；下文仅作历史记录，其中旧步骤、接口和验收命令均不得作为当前开发指引。

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Every implementation subagent must use `superpowers:test-driven-development`; each task receives independent `superpowers:requesting-code-review`.

**Goal:** 在对话页的查询式模态弹窗中，同屏实时展示所有主机的 CPU、物理内存及其 Groot 工作进程内存，同时保证监控故障完全不影响现有心跳与集群。

**Architecture:** 新增独立 `monitoring.Collector`，每个实例每 3 秒采集本工作进程 RSS 和所在主机 CPU/内存，对单张 `instance_metrics` 执行一次 UPSERT。它通过独立仓储只读成员清单，绝不调用心跳或修改 Cluster。查询按 host_id 取最新实例行代表主机，前端弹窗每 5 秒读取。

**Tech Stack:** Go 1.26.1、`gopsutil/v4`、sqlx（SQLite/MySQL/PostgreSQL）、Hertz、Vue 3、TypeScript、Element Plus、vue-i18n。

**Spec:** `docs/superpowers/specs/2026-12-08-host-instance-monitoring-design.md`

## Global Constraints

- 直接在 `master` 工作区开发；禁止创建分支/worktree，禁止自动 commit/push。
- 每项任务使用 TDD、独立评审；全部完成后整体评审。账本写 `.superpowers/sdd/host-instance-monitoring/progress.md`，通过后删除。
- 每项任务由协调者用 `git write-tree` + `git commit-tree` 创建悬空快照；不得触碰 HEAD、索引或分支。
- **禁止修改 `internal/cluster/cluster.go`、心跳接口、选举、注册、过期清理、消息轮询或 `cluster_messages`。禁止新增 HeartbeatReport 或心跳指标事务。** `cluster.New` 和 `MemberRepo.Heartbeat(ctx, regID)` 保持原签名。
- 监控仅依赖独立 `MemberLister.ListAll` 和 `InstanceMetricRepo`；不修改原 cluster_members 表结构和数据，不能写 heartbeat_at、role 或成员生命周期。**禁止修改 `internal/repo/member.go`、`internal/repo/memberdb/**` 和原集群管理 handler。**
- 新代码 `gofmt`；新增/修改的 `internal/` 功能必须有 Go 单元测试。测试遵循项目现有目录规范。
- 数据库坚持“只新建”：仅修改三方言 DDL，不写 ALTER TABLE、补列探测或通用迁移。已有开发/测试库由用户手工清理重建，实施不得删除用户数据库。
- 主机身份只存新 instance_metrics，不给 cluster_members 加列。命名统一 `host_id`/`HostID`、`hostname`/`Hostname`、`reg_id`/`RegID`、`process_rss_bytes`/`ProcessRSSBytes`、`sampled_at`/`SampledAt`。
- 实例只指 Groot 工作进程；RSS 不含监督进程、Agent、MCP、Python 插件子进程。
- CPU 首次样本未知；JSON 未知值为 `null`，UI 显示 `—`，不得转 0。指标年龄 `>10s` 为 stale；独立采集间隔 3 秒，弹窗刷新 5 秒。
- 不新增前端路由、历史曲线、主机切换、搜索、分页、告警或实例管理操作。
- 中英文 vue-i18n 同步；查询式模态弹窗，工作空间展开/收起不改变监控入口。

## Review Focus

1. **监控全失败**：Sampler、成员读取、指标仓储均失败时，原 Heartbeat 仍续约且角色不变；Task 4 强制故障隔离测试。
2. **CPU 首次/回退/除零**：显示未知而非 0、负值或启动均值；Task 3 固定测试。
3. **同机最新行选择与乱序样本**：主机按 host_id 取 sampled_at 最新行，旧样本不得覆盖新值；Task 2、4 固定测试。
4. **实例无指标/NULL**：实例仍显示，字段与比例为 null；Task 2、5 固定测试。
5. **弹窗反复开关与慢请求**：关闭后不得恢复轮询或提交迟到结果；Task 6 固定测试与构建检查。
6. **旧库未重建**：不得自动删库、补列或写假 0；Task 7 文档和全量回归验证。

---

### Task 1: 主机身份与独立成员只读视图

**Files:**
- Create: `internal/monitoring/identity.go`、`identity_test.go`
- Create: `internal/monitoring/member.go`（Member、MemberLister）
- Create: `internal/repo/monitoringmemberdb/member.go`、`member_test.go`

**Interfaces:**
- Produces: `HostIdentity { HostID, Hostname string }`；`ResolveHostIdentity(advertiseHost string, hostname func()(string,error)) HostIdentity`。
- Produces: `monitoring.Member`（RegID/Role/Host/Port/Pid/HeartbeatAt/CreatedAt）和 `MemberLister.ListAll(ctx)`。
- Produces: `monitoringmemberdb.New(...) MemberLister`，只执行原字段 SELECT。

- [ ] **Step 1: 写失败测试**：主机名 trim/lowercase、错误回退；MemberLister 能读原注册实例和 PID/角色/心跳；不改原 MemberRepo 测试。
- [ ] **Step 2: 验证 RED**：`go test ./internal/monitoring ./internal/repo/monitoringmemberdb -run 'HostIdentity|Member' -v`，预期未定义。
- [ ] **Step 3: 实现**：在新包实现身份和只读 SELECT；**不改 DDL、cluster_members、repo/member.go、memberdb、Cluster 或主启动注册流程**。
- [ ] **Step 4: 验证 GREEN**：`go test ./internal/monitoring ./internal/repo/monitoringmemberdb ./internal/cluster -v` PASS；`git diff -- internal/cluster internal/repo/member.go internal/repo/memberdb internal/db` 为空。
- [ ] **Step 5: 独立评审并记录快照**：确认主机身份无需写原表、原集群成员路径零改动。

### Task 2: 单表完整快照与三方言 UPSERT

**Files:**
- Create: `internal/repo/metric.go`
- Create: `internal/repo/metricdb/instance.go`
- Create: `internal/repo/metricdb/metricdb_test.go`
- Modify: `internal/db/migrate.go`、`internal/db/migrate_test.go`
- Modify: `internal/repo/repofactory/factory.go`、`factory_test.go`

**Interfaces:**
- Produces: `repo.InstanceMetrics`：RegID/HostID/Hostname、nullable RSS/CPU/cores/memory、SampledAt。
- Produces: `repo.InstanceMetricRepo { Upsert(ctx,*InstanceMetrics) error; ListAll(ctx)([]*InstanceMetrics,error); DeleteOrphans(ctx)(int,error) }`。
- Produces: `Repos.InstanceMetric`、`metricdb.NewInstance(...)`。
- Consumes: Task 1 HostIdentity；现有 `db.Dialect.UpsertSuffix("reg_id",...)`。

- [ ] **Step 1: 写失败测试**：首次 UPSERT 插入完整快照、后续覆盖同一 regID 一行、NULL 往返、毫秒时间、ListAll；旧 sampled_at 不覆盖新值；DeleteOrphans 用 `NOT IN (SELECT reg_id FROM cluster_members)` 清理；三方言只有 instance_metrics 表且字段一致，不含 host_metrics。
- [ ] **Step 2: 验证 RED**：`go test ./internal/repo/metricdb ./internal/db ./internal/repo/repofactory -v`，预期未定义/表不存在。
- [ ] **Step 3: 实现**：sql.Null*；64 位字节/时间；SQLite/PG `ON CONFLICT(reg_id) DO UPDATE`、MySQL `ON DUPLICATE KEY UPDATE`；时间非递减保护；工厂构造单仓储。
- [ ] **Step 4: 验证 GREEN**：`go test ./internal/repo/metricdb ./internal/db ./internal/repo/repofactory -v`、`go test ./internal/repo/... -v` PASS。
- [ ] **Step 5: 独立评审并记录快照**：单表单 UPSERT、三方言、NULL 和无历史增长。

### Task 3: 独立系统采样器

**Files:**
- Create: `internal/monitoring/sampler.go`
- Create: `internal/monitoring/gopsutil_sampler.go`
- Create: `internal/monitoring/sampler_test.go`
- Modify: `go.mod`、`go.sum`

**Interfaces:**
- Produces: `Sampler.SampleHost(ctx)(HostSample,error)`、`SampleProcess(ctx,pid)(ProcessSample,error)`；指标字段可空。
- Produces: `NewGopsutilSampler() Sampler`，保留 CPU 上次计数。
- Consumes: 后续 Collector 只依赖 Sampler，测试不读真实系统。

- [ ] **Step 1: 写失败测试**：`cpuPercentBetween` 的 `(100,40)→(200,60)=80%`、首次 nil、回退、除零、NaN/Inf、越界；伪进程读取只取指定 PID RSS；真实烟测总量/RSS>0、第二次 CPU 0–100。
- [ ] **Step 2: 验证 RED**：`go test ./internal/monitoring -run 'CPUPercent|Sampler' -v`，预期未定义。
- [ ] **Step 3: 实现**：`go get github.com/shirou/gopsutil/v4`；`cpu.Times(false)` 用 Total、Idle+Iowait 差值，不用阻塞 cpu.Percent；mem.VirtualMemory 读物理内存；process.NewProcess+MemoryInfo 读 RSS；核对 Linux/macOS/Windows 计数。
- [ ] **Step 4: 验证 GREEN**：`go test ./internal/monitoring -v` PASS。
- [ ] **Step 5: 独立评审并记录快照**：首次未知、错误不写 0、无 shell 和平台语义。

### Task 4: 独立 Collector、单次 UPSERT 与故障隔离

**Files:**
- Create: `internal/monitoring/collector.go`、`collector_test.go`、`isolation_test.go`
- Modify: `cmd/groot/main.go`

**Interfaces:**
- Produces: `NewCollector(members MemberLister, metrics repo.InstanceMetricRepo, sampler Sampler, selfID func()string, identity HostIdentity, log *logger.Logger) *Collector`。
- Produces: `Start(ctx)` 唯一 goroutine，立即一轮后每 3 秒；`Stop()` 取消等待且幂等；`collectOnce(ctx,now)` 供测试。
- Consumes: Task 1–3；不 Consumes Cluster 或原 MemberRepo。

- [ ] **Step 1: 写采集失败测试**：每轮自身存活/PID 校验；每个实例都同时采 RSS 和主机指标；一轮只 Upsert 一次完整行；自身缺失/过期/空 selfID 跳过；ListAll 失败跳过；单项采样失败字段 nil、整轮失败不写库；无代表逻辑；旧样本不覆盖；每分钟孤立清理。
- [ ] **Step 2: 写故障隔离测试**：Sampler/MemberLister/InstanceMetricRepo 全失败运行多轮后，原 `MemberRepo.Heartbeat(ctx,regID)` 仍前进且 role 不变；伪 MemberRepo 写方法被监控调用即失败；原 cluster 测试不改。
- [ ] **Step 3: 验证 RED**：`go test ./internal/monitoring -run 'Collector|Isolation' -v`，预期未定义。
- [ ] **Step 4: 实现**：3 秒独立 ticker，不重叠；独立 context/DB 超时；失败限频日志；每轮边界 recover；主流程 Join 后 Start、Leave 前 Stop，HTTP 失败路径 Stop。无身份补写和第二次 UPSERT。
- [ ] **Step 5: 验证 GREEN**：`go test ./internal/monitoring ./internal/cluster ./internal/cmd -v` PASS；`git diff -- internal/cluster internal/repo/member.go internal/repo/memberdb internal/api/handler/cluster.go` 为空。
- [ ] **Step 6: 独立评审并记录快照**：故障隔离、单表写、退出和无心跳写入。

### Task 5: 聚合服务与鉴权 API

**Files:**
- Create: `internal/monitoring/overview.go`、`overview_test.go`
- Create: `internal/api/handler/monitoring.go`、`monitoring_test.go`
- Modify: `internal/api/server.go`、`internal/api/router.go`、`internal/api/router_test.go`
- Modify: `cmd/groot/main.go` 及受 NewServer/RegisterRoutes 新增 MonitoringHandler 参数影响的测试辅助。

**Interfaces:**
- Produces: `NewOverviewService(members MemberLister, instances InstanceMetricRepo)`；`Snapshot(ctx,selfID)(Overview,error)`。
- Produces: `NewMonitoringHandler` + `Serve`；`GET /web/monitoring/overview`。
- Consumes: 成员与指标各一次 ListAll，按 reg_id/host_id 建 map，无 N+1、无 RPC；JSON 字段遵循 Spec。

- [ ] **Step 1: 写聚合失败测试**：当前主机置顶；hostname/host_id 排序；RSS 降序、未知置底；无指标实例进入“主机归属待确认”；同主机取 sampled_at 最新行，并列 regID 小者；实例行故障时同机其他行可代表主机；10 秒 fresh、>10 秒 stale；未来 >10 秒 unavailable；非法指标 null；主机过期实例可 fresh；所选主机行总量 nil/0 时比例 nil；self 空 current 全 false；空数组非 null。
- [ ] **Step 2: 验证 RED 并实现聚合**：先运行 `go test ./internal/monitoring -run Overview -v` 失败；两次 ListAll，按指标 regID→hostID 归并成员，主机选最新行；孤立指标忽略；样本状态与单字段 null 分开。
- [ ] **Step 3: 写 Handler/鉴权失败测试**：200、self、DB 错误统一 500；未登录 401；先失败再实现 handler，并按现有风格给 NewServer/RegisterRoutes 增加 MonitoringHandler 参数、在已有 webGroup 注册 `/monitoring/overview`；不改 `/web/cluster`。
- [ ] **Step 4: 验证 GREEN**：`go test ./internal/monitoring ./internal/api/handler ./internal/api -v` 和 `go test ./internal/... -v` PASS。
- [ ] **Step 5: 独立评审并记录快照**：契约、NULL/过期、排序、鉴权和错误信封。

### Task 6: 查询式监控弹窗

**Files:**
- Create: `web/src/components/monitoring/MonitoringModal.vue`
- Create: `web/src/components/monitoring/monitoring.ts`
- Create: `web/src/components/monitoring/monitoring.test.ts`
- Modify: `web/src/api/types.ts`
- Modify: `web/src/i18n/messages/zh-cn.ts`、`en.ts`
- Modify: `web/src/views/ChatView.vue`

**Interfaces:**
- Consumes: Task 5 API、SearchModal `show/update:show` 契约。
- Produces: MonitoringOverview 等 nullable TypeScript 类型；MonitoringModal；`createPollingController(load,{intervalMs:5000,isDocumentVisible})`，方法 start/stop/refresh/notifyVisibility/dispose。

- [ ] **Step 1: 写轮询失败测试**：伪定时器/可控 Promise 验证立即加载、5 秒、在途不叠加、stop/dispose 不重启、不可见暂停、可见刷新、失败留旧快照、迟到响应失效；`cd web && npm run build` 先失败。
- [ ] **Step 2: 实现控制器/类型/弹窗**：组件复用唯一控制器；null 不用 `||0`。el-dialog 复用查询的遮罩、Esc、点击遮罩、关闭、圆角；宽 `min(1180px,calc(100vw - 48px))`；所有主机展开；CPU/内存数字+水平仪表；实例地址/角色/PID/RSS/占总内存/状态；stale 留值并标时间，unavailable 为 —。
- [ ] **Step 3: 接入右上角**：showMonitoring；工作空间关闭时顺序为日志 → 监控 → 工作空间，展开时顶部仅保留日志 → 监控，FilePanel 保留自己的收起按钮；只开弹窗，不改路由/session/files；完整中英文和无障碍名称。
- [ ] **Step 4: 验证**：`cd web && npm run build` 成功且包含测试类型检查；不新增图表/测试依赖。用现有应用检查单/多主机、长名称、多实例、窄屏、明暗主题、工作空间两种状态；未实际运行的多主机场景明确标记未实测。
- [ ] **Step 5: 独立评审并记录快照**：入口位置、轮询竞争、null、键盘交互和无路由跳转。

### Task 7: 文档与完成前验证

**Files:**
- Modify: `README.md`
- Modify: `tests/TEST_CASES.md`
- Modify: `docs/superpowers/specs/2026-12-08-host-instance-monitoring-design.md`（仅记录经确认的实施偏差）

- [ ] **Step 1: 更新手册**：右上角入口、查询式弹窗、5 秒刷新、CPU/内存/RSS 口径、当前主机/实例、stale/unavailable、工作进程不含监督/子进程、共享 MySQL/PostgreSQL、多主机名唯一稳定、单表仅存最新值、监控与心跳解耦、旧库手工清理重建；不代替用户删库。
- [ ] **Step 2: 更新测试清单**：身份、CPU、同机最新行选择、单表 UPSERT/NULL/旧样本、故障隔离、聚合、鉴权、弹窗、单/多主机、响应式明暗主题；区分已自动执行和用户系统测试。
- [ ] **Step 3: 完成前验证**：加载 `superpowers:verification-before-completion`，执行 `gofmt`、`go test ./internal/... -v`、`go test ./cmd/... -v`、`cd web && npm run build`、`go build -o dist/groot ./cmd/groot`；额外确认 `git diff -- internal/cluster internal/repo/member.go internal/repo/memberdb internal/api/handler/cluster.go` 为空。记录真实输出，失败修复重跑，不声称未执行平台/多主机测试通过。
- [ ] **Step 4: 整体独立评审**：新评审子代理对照 Spec 和全工作区 diff，检查规格、质量、回归和心跳零改动；处理重要问题并重跑。
- [ ] **Step 5: 最终快照与交付**：记录最终悬空快照、清理账本，报告改动、证据、旧库注意事项和未实测项；只有用户明确要求才提交。
