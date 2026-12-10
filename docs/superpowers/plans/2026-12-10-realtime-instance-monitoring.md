# Realtime Instance Monitoring Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace database-backed monitoring with authenticated, on-demand per-instance snapshots, add active/completed chat counts, and refresh the monitoring dialog every 3 seconds.

**Architecture:** Each worker exposes a signed local snapshot assembled from its OS sampler and in-process chat counters. The existing authenticated overview endpoint reads `cluster_members`, queries other instances with bounded parallelism and short deadlines, and merges successful responses while retaining failed members in a pending group. No metric repository, metric table, collector loop, or compatibility path remains.

**Tech Stack:** Go 1.26.1, Hertz, `net/http`, `crypto/hmac`, `sync/atomic`, gopsutil/v4, Vue 3, TypeScript, Element Plus, vue-i18n.

**Spec:** `docs/superpowers/specs/2026-12-10-realtime-instance-monitoring-design.md`

## Global Constraints

- Work directly on `master`; no branch, worktree, automatic commit, or push. Each task ends with a dangling tree/commit snapshot, not a real HEAD/index change.
- Do not change `internal/cluster/**`, `internal/repo/member.go`, `internal/repo/memberdb/**`, `internal/api/handler/cluster.go`, `internal/lifecycle/cluster_handler.go`, heartbeat/election/message behavior, or `cluster_members` schema.
- Remove all runtime and schema references to `instance_metrics`, `repo.InstanceMetricRepo`, `metricdb`, `monitoring.Collector`, and database metric aggregation. No backward-compatible dual path.
- Unknown metrics are JSON `null` / UI `—`; a known zero chat count is numeric 0, never unknown.
- Preserve role, PID, RSS, RSS/physical-total percentage, current host/instance, modal viewport sizing, body scrolling, and log → monitoring → workspace toolbar order.
- `GET /web/monitoring/local` accepts only HMAC authentication; `GET /web/monitoring/overview` remains Web-session authenticated. Never forward browser cookies or use ordinary API keys for internal queries.
- Exact timing: local cache at most 500ms; signature clock skew ±30s; previous monitoring HMAC key verification at most 60s; per-remote deadline 1.5s; overview total deadline 2s; remote concurrency 8; response limit 64 KiB; frontend interval 3000ms.
- Count only top-level `/chat/completions` execution. Completed includes success, failure, and cancellation; rejected-before-execution requests, monitoring requests, tools, delegated agents, and deletion placeholders do not count.
- Tests live beside Go source or in the existing frontend monitoring test file. Do not add a new test framework or directory. Run all relevant tests after every task; document unexecuted live multi-host/browser scenarios.
- Every task uses a fresh implementation subagent and independent reviewer; after all tasks run a broad final review. No subagent creates commits or branches.

## Review Focus

1. **One slow or malicious member response:** aggregate must return partial results by the 2s bound and never accept another instance's identity; Task 4 tests deadlines, concurrency, oversized bodies, redirects, and mismatched IDs.
2. **A canceled local sample or overlapping browser/manual refresh:** CPU baseline and single-flight results must remain consistent, without overlapping OS reads or unbounded cache reuse; Task 2 tests cancellation and single-flight timing.
3. **Failed/canceled/delegated/deletion activity:** completed/active counters must count exactly the specified top-level chat lifecycle; Task 1 exercises each and Task 5 checks handler integration.
4. **Key rotation and hostile authentication input:** only current/previous valid monitoring keys work within their exact windows, with constant-time verification and no JWT behavior changes; Task 3 tests boundary cases and startup-secret failures.
5. **Zero versus missing values and partial host failure:** known zero counts must render as 0, failed remote metrics as `—`, and pending groups must not inherit another host's totals; Tasks 4 and 6 test API and presentation.
6. **Real request/response transport:** mocks alone must not conceal bad URLs, authentication, JSON, or timeout behavior; Task 5 includes `httptest` local/remote server integration and Task 7 includes real local OS validation.

---

### Task 1: Top-Level Chat Active and Completed Counters

**Files:**
- Modify: `internal/agent/runtime_state.go`
- Modify: `internal/agent/runtime_state_test.go`
- Modify: `internal/agent/executor.go`
- Modify: `internal/agent/executor_test.go`
- Modify: `internal/api/handler/session.go`
- Modify: `internal/api/handler/session_test.go`
- Modify: `internal/api/handler/chat_test.go`

**Interfaces:**
- Produces: `type ActiveChatKind uint8`, `const ActiveChatKindChat ActiveChatKind = iota`, `ActiveChatKindDeletePlaceholder`.
- Produces: `RuntimeState.RegisterKind(ctx context.Context, sessionID, chatID string, kind ActiveChatKind) (*ActiveChat, error)`; existing `Register` delegates with `ActiveChatKindChat`.
- Produces: `RuntimeState.ActiveChatCount() int`, counting only `ActiveChatKindChat`; existing `RunningCount()` retains all active entries.
- Produces: completed-count behavior on `*RuntimeState`; the `monitoring.ChatStats` consumer interface is defined in Task 2.
- Produces: `RuntimeState.CompletedChatCount() int64` and `RuntimeState.MarkChatCompleted()` using `atomic.Int64`.
- `Executor.Execute` defers exactly one `RuntimeState.MarkChatCompleted()` when `runtimeState != nil`; it does not alter task status, SSE, persistence, or cancellation. `NewExecutor` may initialize a nil runtime dependency to `NewRuntimeState()` to preserve existing tests without nil checks.

- [ ] **Step 1: Write failing runtime counter tests**
  - `TestRuntimeState_ActiveChatCountExcludesDeletePlaceholder`: two chat registrations plus one delete-kind registration produce `ActiveChatCount()==2`, `RunningCount()==3`; deleting the placeholder leaves active chat count 2 and running count 2.
  - `TestRuntimeState_CompletedChatCountStartsAtZeroAndAccumulatesAtomically`: new state is 0, 32 concurrent `MarkChatCompleted` calls result in exactly 32; a new `RuntimeState` starts again at 0.
  - `TestExecutor_ExecuteMarksEveryTerminalStatusExactlyOnce`: use existing fixtures for completed, failed, canceled, and unknown-agent execution; assert the shared runtime counter increments exactly once per `Execute`, including save failure where practical. Register one chat and assert active count is 1 before execution and 0 after the handler cleanup; monitoring and pre-execution validation/concurrency failures do not change either count.
  - `TestDeleteSession_PlaceholderDoesNotAffectChatCounters`: existing delete flow leaves `ActiveChatCount()` and `CompletedChatCount()` unchanged.
- [ ] **Step 2: Verify RED** — `go test ./internal/agent ./internal/api/handler -run 'ActiveChatCount|CompletedChatCount|ExecuteMarksEveryTerminalStatusExactlyOnce' -count=1 -v` fails because new APIs do not exist.
- [ ] **Step 3: Implement the minimal counter and execution hook**
  - Add the kind to `ActiveChat`, route chat registration through the new kind-aware method, and use `ActiveChatKindDeletePlaceholder` only for the session-delete `"delete"` placeholder.
  - Add atomic completed count to `RuntimeState`, and defer one mark at the beginning of `Executor.Execute`; no marking in delegated calls or handlers.
- [ ] **Step 4: Verify GREEN and race safety** — `go test ./internal/agent ./internal/api/handler -count=1` and `go test -race ./internal/agent -run 'ActiveChatCount|CompletedChatCount' -count=1` pass.
- [ ] **Step 5: Independent review and dangling snapshot**
  - Review exact lifecycle semantics, backward preservation of `RunningCount`, atomic behavior, and no double count. Record reviewed work with `git write-tree` + `git commit-tree` using a temporary index; do not commit to `master`.

### Task 2: On-Demand Local Host and Process Snapshot

**Files:**
- Create: `internal/monitoring/local.go`
- Create: `internal/monitoring/local_test.go`
- Modify: `internal/monitoring/gopsutil_sampler.go`
- Modify: `internal/monitoring/sampler_test.go`
- Retain: `internal/monitoring/sampler.go`, `identity.go`, `member.go`, `process_reader_*.go` and their relevant real-system tests
- Delete: `internal/monitoring/collector.go`, `collector_test.go`, `isolation_test.go`, `real_pipeline_validation_test.go`
- Modify: `internal/monitoring/real_system_validation_test.go` to use an explicit `*gopsutilSampler` test helper rather than production type assertions

**Interfaces:**
- Consumes: `*agent.RuntimeState` behavior from Task 1; `Sampler.SampleHost/SampleProcess`; `HostIdentity`; `os.Getpid`.
- Produces: `type LocalSnapshot struct` with exact JSON fields from spec §1.4.1, using pointers for nullable host/RSS metrics and non-pointer `ActiveChats int`, `CompletedChats int64`, `SampledAt int64`.
- Produces: `type ChatStats interface { ActiveChatCount() int; CompletedChatCount() int64 }` in `monitoring`, satisfied by `*agent.RuntimeState` without a direct import of agent.
- Produces: `type LocalSampler struct` and `NewLocalSampler(sampler Sampler, identity HostIdentity, selfID func() string, pid func() int, stats ChatStats) *LocalSampler`.
- Produces: `LocalSampler.Snapshot(ctx context.Context) (LocalSnapshot, error)`; it returns errors only for whole-sample cancellation/system failure; successful fields remain present when another field fails.
- Produces: local single-flight with at most one in-progress sample and a completed result reusable only while age `<500ms`; sample completion sets `SampledAt=time.Now().UnixMilli()`. A failed shared sample returns zero-value nullable metrics and is never cached; the CPU baseline is updated only by a complete, non-canceled CPU counter read, never by a waiter cancellation or a partial counter value.

- [ ] **Step 1: Write failing local snapshot tests**
  - `TestLocalSnapshot_FirstCPUUnknownAndAllFieldsPresent`: first CPU null, known memory/RSS and 12 cores retained, active 2/completed 137, identity and completion timestamp exact.
  - `TestLocalSnapshot_SecondCPUAndZeroCounts`: second controlled CPU counters produce 25%, zero chat counts remain numeric zero.
  - `TestLocalSnapshot_PartialFailuresRemainNullWithoutDiscardingOthers`: CPU/memory/process failures leave only affected pointers nil; no fabricated 0.
  - `TestLocalSnapshot_ConcurrentCallersShareOneSample`: 16 callers block on a controlled sampler; exactly one host/process read, all non-canceled results identical, no deadlock; a canceled waiter returns promptly without cancelling the shared sample for other callers.
  - `TestLocalSnapshot_CacheExpiresAndCanceledWaiterDoesNotCorruptBaseline`: reuse only within 500ms, force a new sample at 500ms, cancel one waiter while another completes, and verify the next CPU delta uses a complete baseline.
- [ ] **Step 2: Verify RED** — `go test ./internal/monitoring -run 'TestLocalSnapshot' -count=1 -v` fails because `LocalSampler` does not exist.
- [ ] **Step 3: Implement serialized on-demand sampling**
  - Serialize sampler access for the existing CPU baseline; implement short single-flight/cache without long-lived background goroutines or ticker. A waiting caller honors its own context; the shared in-flight sample uses a 5s internal bound independent of one waiter's cancellation, and the shared call releases waiters at that bound; existing uncooperative OS-call behavior is documented rather than claimed force-killed, and a still-running OS call retains the sampling gate so a timeout cannot start overlapping system reads. Failed/canceled shared samples return an error to the caller and are not cached; `Snapshot` returns `(LocalSnapshot, error)` to represent this, while normal field-level failures retain successful fields with nil pointers and nil error.
  - Preserve existing checked Darwin RSS reader and valid zero RSS behavior. Delete obsolete collector tests/files and replace only the pipeline validation with a local snapshot integration test where appropriate.
- [ ] **Step 4: Verify GREEN** — `go test ./internal/monitoring -count=1` and `go test -race ./internal/monitoring -run 'TestLocalSnapshot' -count=1` pass.
- [ ] **Step 5: Independent review and dangling snapshot**
  - Review concurrency, cache timing, partial failures, and removal of collector-only assumptions. Create the reviewed dangling snapshot without touching HEAD/index.

### Task 3: Monitoring HMAC Authentication and Local Endpoint

**Files:**
- Create: `internal/monitoring/auth.go`
- Create: `internal/monitoring/auth_test.go`
- Create: `internal/monitoring/secret.go`
- Create: `internal/monitoring/secret_test.go`
- Create: `internal/api/handler/monitoring_local.go`
- Create: `internal/api/handler/monitoring_local_test.go`
- Modify: `internal/api/router.go`
- Modify: `internal/api/router_test.go`

**Interfaces:**
- Consumes: `monitoring.LocalSampler.Snapshot`, `setting.Settings.Auth(ctx) (config.AuthConfig,error)`.
- Produces: `type SecretProvider interface { MonitoringSecrets(ctx context.Context) (current string, previous string, err error) }`, backed by a concurrency-safe rotating provider with current and previous secret, previous expiry 60s, no secret logging. Sign only with current; verify with both nonempty values.
- Produces: `SignLocalRequest(regID string, timestamp time.Time, secret string) (signature string)` using the exact canonical request string in spec §1.5.
- Produces: `VerifyLocalRequest(regID, timestamp, signature string, now time.Time, secrets ...string) bool`, requiring nonempty inputs, Unix-second timestamp within ±30s, valid lowercase/uppercase hex decoding, and constant-time comparison.
- Produces: `type LocalSnapshotter interface { Snapshot(context.Context) (monitoring.LocalSnapshot, error) }` and `NewMonitoringLocalHandler(local LocalSnapshotter, secrets SecretProvider, selfID func() string, log *logger.Logger)`.
- Route: `GET /web/monitoring/local` registered outside Web-session/API-key groups and handled only by the HMAC middleware/handler.

- [ ] **Step 1: Write failing authentication and handler tests**
  - `TestSignAndVerifyLocalRequest`: known fixed secret/ID/time yields a fixed expected HMAC; valid current and previous secrets pass; wrong ID, wrong path canonicalization, missing/empty secret, malformed hex, wrong signature, timestamp at ±31s fail; exact ±30s passes.
  - `TestRotatingSecretProvider_PreviousExpiresAfter60Seconds`: change detection keeps only the most recent previous key; previous works just before 60s and fails at exactly 60s; current always signs; with a cached current key, read errors retain the last known valid keys without leaking secrets; with no cached current key, the read error is returned and signing/verification fails closed.
  - `TestMonitoringLocalHandler_RejectsCookieAPIKeyAndAcceptsHMAC`: Cookie/API-key-only requests return 401, valid HMAC returns exact snapshot JSON; sampling error returns a unified 500 without a snapshot, and no registry/remote call occurs.
  - `TestMonitoringLocalRoute_DoesNotUseWebSessionOrAPIKey`: registration preserves `/web/monitoring/overview` session auth while local accepts only internal HMAC.
- [ ] **Step 2: Verify RED** — `go test ./internal/monitoring ./internal/api ./internal/api/handler -run 'LocalRequest|RotatingSecretProvider|MonitoringLocal' -count=1 -v` fails for missing implementations/routes.
- [ ] **Step 3: Implement HMAC, key provider, handler, and route**
  - Use the shared setting secret only for monitoring rotation; do not change JWT/API-key startup behavior. Keep current/previous key access race-safe.
  - Read the three exact headers, validate signature before sampling, return a unified 401 envelope on failure and 200 snapshot JSON on success. Do not expose secrets in logs or errors.
- [ ] **Step 4: Verify GREEN and race safety** — `go test ./internal/monitoring ./internal/api/... -count=1` and `go test -race ./internal/monitoring -run 'RotatingSecretProvider' -count=1` pass.
- [ ] **Step 5: Independent review and dangling snapshot** — verify auth bypass resistance, key windows, route grouping, and no monitoring-triggered chat count. Snapshot without committing.

### Task 4: Bounded Parallel Remote Client and Overview Aggregation

**Files:**
- Create: `internal/monitoring/remote.go`
- Create: `internal/monitoring/remote_test.go`
- Rewrite: `internal/monitoring/overview.go`
- Rewrite: `internal/monitoring/overview_test.go`

**Interfaces:**
- Consumes: `MemberLister.ListAll`, `LocalSnapshot`, `SignLocalRequest`, `SecretProvider`.
- Produces: `type RemoteClient interface { Snapshot(ctx context.Context, member Member) (LocalSnapshot, error) }`.
- Produces: `NewHTTPRemoteClient(secret SecretProvider, selfID func() string) *HTTPRemoteClient`; uses `http://` + `net.JoinHostPort(member.Host,strconv.Itoa(member.Port))` + `/web/monitoring/local`, no redirect following, 64 KiB body bound, JSON and field validation.
- Produces: `NewOverviewService(members MemberLister, local LocalSnapshotter, remote RemoteClient) *OverviewService` with existing `Snapshot(ctx context.Context, selfID string) (Overview,error)` preserved for the handler; no duplicate selfID dependency.
- Produces: `OverviewService` with one total 2s context, per-remote 1.5s deadline, bounded 8-worker fan-out, local direct sampling, no remote retry. A local sampling error is treated like one failed member, not a global overview failure.
- Produces: `InstanceMetrics` adds `ActiveChats *int64 json:"active_chats"` and `CompletedChats *int64 json:"completed_chats"`; `MonitoringStatus` becomes `fresh | unavailable` only.

- [ ] **Step 1: Write failing remote client and aggregation tests**
  - `TestHTTPRemoteClient_ValidatesIdentityResponseAndLimits`: `httptest.Server` checks signed headers and returns valid JSON; table cases reject wrong regID, blank/oversized host identity, negative counts/bytes, NaN/out-of-range percent, non-200, non-JSON content type, malformed/trailing JSON, body over 64 KiB, redirect, malformed member address. Trimmed `host_id`/`hostname` must be 1–128 bytes; accept `application/json` with optional parameters.
  - `TestOverview_ParallelQueriesAndFailureIsolation`: 12 remote members prove at most 8 concurrent and not serial; slow/hanging/401/invalid members become unavailable while valid members remain fresh; total snapshot returns within a controlled bound.
  - `TestOverview_CurrentLocalNeverUsesHTTPAndMembersReadOnce`: self calls local once, remote only others, `ListAll` once, global read error propagates.
  - `TestOverview_HostGroupingLatestSampleAndTieBreak`: successful same-host responses use latest `sampled_at`, tie smaller regID, current host first, other hosts sorted by hostname/hostID.
  - `TestOverview_FailedMembersUsePendingAndDoNotInheritHostTotal`: failed instance retains role/PID/address and null metrics/counts, even if a same-address/other-host member succeeds; pending current only when it contains self.
  - `TestOverview_InstanceCountsAndMemoryPercent`: exact active/completed values survive aggregation; valid zero stays non-nil 0; RSS percentage uses selected valid host total, null/zero total produces null; RSS sorting unknown last.
- [ ] **Step 2: Verify RED** — `go test ./internal/monitoring -run 'TestHTTPRemoteClient|TestOverview' -count=1 -v` fails because the remote client and new aggregation contracts do not exist.
- [ ] **Step 3: Implement the remote client and pure in-memory overview**
  - Use response `io.LimitReader` with a 64 KiB+1 overflow check and reject non-JSON/redirect/invalid data. Ensure all response bodies close and contexts end.
  - Schedule all member results, collect without data races, and aggregate only after result collection. Never infer host identity from IP, and never drop failed members.
- [ ] **Step 4: Verify GREEN and race safety** — `go test ./internal/monitoring -count=1` and `go test -race ./internal/monitoring -run 'TestOverview|TestHTTPRemoteClient' -count=1` pass.
- [ ] **Step 5: Independent review and dangling snapshot** — focus on timeout propagation, worker leaks, authentication input, partial failure, pending semantics, and nil/zero. Snapshot without committing.

### Task 5: Production Assembly, Legacy Removal, and Authenticated Transport Integration

**Files:**
- Modify: `cmd/groot/main.go`
- Modify: `internal/api/server.go`
- Modify: `internal/api/router.go`
- Modify: `internal/api/router_test.go`
- Modify: `internal/db/migrate.go`
- Modify: `internal/db/migrate_test.go`
- Modify: `internal/repo/repofactory/factory.go`
- Modify: `internal/repo/repofactory/factory_test.go`
- Delete: `internal/repo/metric.go`, `internal/repo/metricdb/**`
- Create: `internal/api/monitoring_integration_test.go`

**Interfaces:**
- Consumes: all public APIs from Tasks 1–4.
- Produces: one local sampler, one rotating secret provider, one remote client, one overview service, local and overview handlers, and two registered monitoring routes.
- `NewServer` receives a small `MonitoringDeps` struct containing local snapshotter, overview service, secret provider, and selfID instead of accumulating parallel arguments. `RegisterRoutes` receives local and overview handlers.
- No startup/shutdown collector remains; no metric table or repo is created.

- [ ] **Step 1: Write failing assembly and schema tests**
  - Replace legacy instance-metrics schema/factory tests with assertions that fresh SQLite schema and all three DDL sets contain no `instance_metrics`, and `Repos` has no metric repository.
  - `TestMonitoringRoutes_LocalAndOverviewEndToEnd`: use an `httptest` Hertz server with a controlled local snapshot, valid HMAC, and session-auth overview; invalid local auth fails, valid local succeeds, unauthenticated overview fails.
  - `TestMonitoringOverview_QueriesRemoteInstanceOverHTTP`: start a separate Hertz test server for a peer, sign requests using the shared test secret, and assert the overview returns peer role/PID/RSS/counts and local current marker. Return a hanging peer in a second case and prove only it becomes unavailable within 2s.
  - `TestMainMonitoringAssemblyHasNoCollectorOrMetricRepository`: production build/tests fail on any remaining reference.
- [ ] **Step 2: Verify RED** — `go test ./cmd/groot ./internal/api/... ./internal/db ./internal/repo/repofactory -count=1` fails on new interfaces and remaining legacy references.
- [ ] **Step 3: Replace production wiring and delete legacy code**
  - Construct local sampler from `NewGopsutilSampler`, `os.Getpid`, `os.Hostname`, current `reg_id`, and `runtimeState`; create one HTTP remote client and overview service.
  - Delete collector start/stop paths and metric repository/DDL/files. Do not delete or modify member repository or cluster lifecycle. No shutdown wait associated with monitoring remains.
- [ ] **Step 4: Verify GREEN** — `go test ./... -count=1` and `go build -o dist/groot ./cmd/groot` pass; `grep -R 'instance_metrics\|InstanceMetric\|NewCollector' cmd internal` returns no runtime references.
- [ ] **Step 5: Independent review and dangling snapshot** — verify actual route auth boundaries, dependency lifetimes, no collector goroutine, no schema compatibility, and untouched protected cluster paths. Snapshot without committing.

### Task 6: Three-Second Dialog Refresh and Chat Count Columns

**Files:**
- Modify: `web/src/api/types.ts`
- Modify: `web/src/components/monitoring/monitoring.ts`
- Modify: `web/src/components/monitoring/MonitoringModal.vue`
- Modify: `web/src/components/monitoring/monitoring.test.ts`
- Modify: `web/src/i18n/messages/zh-cn.ts`
- Modify: `web/src/i18n/messages/en.ts`

**Interfaces:**
- Consumes: `MonitoringInstanceMetrics.active_chats`, `completed_chats`, status `fresh | unavailable`.
- Produces: columns exactly `实例 | 角色 | PID | RSS | 占总内存 | 处理中 | 已结束 | 状态`; labels and help text identify chat counts rather than all HTTP requests.
- Polling default `intervalMs=3000`; existing physical network single-flight and generation invalidation preserved.

- [ ] **Step 1: Write failing frontend tests**
  - Update polling tests to expect 3000ms and verify no request overlap, manual refresh reuse, visibility resume, close/reopen, and stale response invalidation.
  - `instanceSamplePresentation` returns visible active/completed values for 0 and positive numbers, `—` only for null/unavailable, and retains existing RSS/memory presentation.
  - SSR-render monitoring content with a real component fixture or the existing compiled-SFC approach: role/PID remain, new columns appear in exact order, fresh displays normal, unavailable displays query failed, no stale label remains.
  - Assert auto-refresh copy is 3 seconds in zh-cn/en and toolbar SSR test still passes.
- [ ] **Step 2: Verify RED** — bundle and execute `monitoring.test.ts` with the existing esbuild/`?raw` command; expect failures on interval, fields, labels, and columns.
- [ ] **Step 3: Implement the frontend changes**
  - Add nullable count fields and formatting that does not use `||` for zero. Remove stale-only UI branches and update status text to normal/query failed. Keep all existing modal sizing and toolbar behavior unchanged.
- [ ] **Step 4: Verify GREEN** — all frontend monitoring tests and `npm --prefix web run build` pass without new dependencies.
- [ ] **Step 5: Independent review and dangling snapshot** — review zero/null, polling races, i18n, accessible table text, and unchanged workspace/FilePanel behavior. Snapshot without committing.

### Task 7: Documentation and Full Verification

**Files:**
- Modify: `README.md`
- Modify: `tests/TEST_CASES.md`
- Modify: `docs/superpowers/specs/2026-12-10-realtime-instance-monitoring-design.md` only if implementation reveals a documented mismatch requiring review
- Update/delete obsolete monitoring sections in `docs/superpowers/plans/2026-12-08-host-instance-monitoring.md` only as needed to avoid misleading historical execution instructions

**Interfaces:**
- Consumes: completed Tasks 1–6 and their review evidence.
- Produces: user-facing real-time monitoring documentation, failure/upgrade limitations, 3s behavior, count definitions, authentication/network prerequisites, and executable test inventory.

- [ ] **Step 1: Add final verification cases**
  - Add/retain real OS tests for current Darwin sampler (CPU baseline, sysctl memory total, direct Mach memory fields, exact stable-helper RSS, controlled RSS growth).
  - Add real local/remote HTTP test evidence from Task 5 and one no-metric-table/no-collector check. Explicitly label real multi-host, browser interaction, and untested OS scenarios as not executed.
- [ ] **Step 2: Run complete verification**
  - `go test ./... -count=1`, `go test -race ./internal/agent ./internal/monitoring -count=1`.
  - Frontend monitoring tests, `npm --prefix web run build`, `go build -o dist/groot ./cmd/groot`, `git diff --check`.
  - Cross-compile monitoring tests for Windows/Linux where practical, without claiming those platforms were run.
- [ ] **Step 3: Update documentation and test inventory**
  - Document local/on-demand snapshot flow, 2s partial-result behavior, 1.5s remote timeout, 8 concurrency, HMAC requirements, first CPU unknown, 3s refresh, active/completed semantics and restart reset.
  - Remove instructions claiming periodic UPSERT or historical metric storage. No `docs/user-guide.md` or new test directories.
- [ ] **Step 4: Whole-change independent review**
  - Review spec compliance and quality across all changed files, actual transport/auth failure paths, counter correctness, frontend behavior, protected cluster files, and no old metric dependencies.
- [ ] **Step 5: Final verification and cleanup**
  - Address review findings through the SDD fix loop; rerun affected tests and full suite. After approval delete `.superpowers/sdd/2026-12-10-realtime-instance-monitoring/` and leave all source changes uncommitted for the user.
