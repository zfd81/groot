import { createPollingController, formatBytes, formatPercent, instanceMetricsUnavailable, instanceSamplePresentation } from './monitoring.ts'
import type { MonitoringHost, MonitoringInstance, MonitoringOverview } from '../../api/types'
import monitoringDialogSource from './MonitoringModal.vue?raw'
import chatViewSource from '../../views/ChatView.vue?raw'
import panelIconSource from '../files/PanelIcon.vue?raw'
import filePanelSource from '../files/FilePanel.vue?raw'
import { compileScript, compileTemplate, parse } from '@vue/compiler-sfc'
import * as Vue from 'vue'
import { createSSRApp, defineComponent } from 'vue'
import { renderToString } from '@vue/server-renderer'

interface Deferred<T> {
  promise: Promise<T>
  resolve: (value: T) => void
  reject: (reason: Error) => void
}

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

function fakeTimers() {
  let now = 0
  let nextID = 0
  const timers = new Map<number, { fn: () => void; at: number }>()
  return {
    setTimeout(fn: () => void, delay = 0) {
      const id = ++nextID
      timers.set(id, { fn, at: now + delay })
      return id
    },
    clearTimeout(id: number) {
      timers.delete(id)
    },
    tick(ms: number) {
      now += ms
      for (;;) {
        const due = [...timers]
          .filter(([, timer]) => timer.at <= now)
          .sort((a, b) => a[1].at - b[1].at || a[0] - b[0])[0]
        if (!due) break
        timers.delete(due[0])
        due[1].fn()
      }
    },
  }
}

function equal(actual: unknown, expected: unknown, message = '') {
  if (!Object.is(actual, expected)) {
    throw new Error(`${message} expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`)
  }
}

function deepEqual(actual: unknown, expected: unknown, message = '') {
  if (JSON.stringify(actual) !== JSON.stringify(expected)) {
    throw new Error(`${message} expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`)
  }
}

async function rejects(promise: Promise<unknown>, pattern: RegExp) {
  try {
    await promise
  } catch (error) {
    if (error instanceof Error && pattern.test(error.message)) return
    throw error
  }
  throw new Error('expected promise to reject')
}

function setup({ visible = true } = {}) {
  let isVisible = visible
  const timers = fakeTimers()
  const calls: Deferred<unknown>[] = []
  let snapshot: unknown = null
  let error: Error | null = null
  const guardedController = createPollingController(
    async () => {
      const requestGeneration = guardedController.generation
      const request = deferred<unknown>()
      calls.push(request)
      try {
        const value = await request.promise
        if (guardedController.isCurrent(requestGeneration)) snapshot = value
        error = null
      } catch (reason) {
        if (!guardedController.isCurrent(requestGeneration)) return
        error = reason as Error
        throw reason
      }
    },
    {
      intervalMs: 3000,
      isDocumentVisible: () => isVisible,
      setTimeout: timers.setTimeout,
      clearTimeout: timers.clearTimeout,
    },
  )
  return {
    controller: guardedController,
    timers,
    calls,
    setVisible(value: boolean) {
      isVisible = value
    },
    get snapshot() {
      return snapshot
    },
    get error() {
      return error
    },
  }
}

const tests: { name: string; fn: () => Promise<void> | void }[] = []
function test(name: string, fn: () => Promise<void> | void) {
  tests.push({ name, fn })
}

test('start loads immediately, then polls once per interval', async () => {
  const env = setup()
  env.controller.start()
  equal(env.calls.length, 1)
  env.calls[0]!.resolve({ id: 1 })
  await env.calls[0]!.promise
  await Promise.resolve()
  env.timers.tick(2999)
  equal(env.calls.length, 1)
  env.timers.tick(1)
  equal(env.calls.length, 2)
  env.controller.dispose()
})

test('an in-flight load prevents overlapping polls and schedules from settlement', async () => {
  const env = setup()
  env.controller.start()
  env.timers.tick(9000)
  equal(env.calls.length, 1)
  env.calls[0]!.resolve('snapshot')
  await env.calls[0]!.promise
  await Promise.resolve()
  env.timers.tick(2999)
  equal(env.calls.length, 1)
  env.timers.tick(1)
  equal(env.calls.length, 2)
  env.controller.dispose()
})

test('refresh reuses the in-flight request and stopped refresh starts no load', async () => {
  const env = setup()
  env.controller.start()
  await env.controller.refresh()
  equal(env.calls.length, 1)
  env.controller.stop()
  await env.controller.refresh()
  equal(env.calls.length, 1)
  env.calls[0]!.resolve('snapshot')
  await env.calls[0]!.promise
  env.timers.tick(10000)
  equal(env.calls.length, 1)
  env.controller.dispose()
})

test('hidden documents pause and visibility restores immediate refresh and polling', async () => {
  const env = setup({ visible: false })
  env.controller.start()
  equal(env.calls.length, 0)
  env.setVisible(true)
  env.controller.notifyVisibility()
  equal(env.calls.length, 1)
  env.calls[0]!.resolve('snapshot')
  await env.calls[0]!.promise
  await Promise.resolve()
  env.timers.tick(9000)
  equal(env.calls.length, 2)
  env.calls[1]!.resolve('background')
  await env.calls[1]!.promise
  await Promise.resolve()
  env.setVisible(false)
  env.controller.notifyVisibility()
  env.timers.tick(10000)
  equal(env.calls.length, 2)
  env.setVisible(true)
  env.controller.notifyVisibility()
  equal(env.calls.length, 3)
  env.controller.dispose()
})

test('repeated start is idempotent and dispose prevents restart and late snapshots', async () => {
  const env = setup()
  env.controller.start()
  env.controller.start()
  equal(env.calls.length, 1)
  env.controller.stop()
  env.controller.start()
  equal(env.calls.length, 1, 'reopening must not create a second unresolved request')
  env.controller.dispose()
  env.controller.start()
  env.controller.notifyVisibility()
  await env.controller.refresh()
  env.calls[0]!.resolve('discarded after disposal')
  await env.calls[0]!.promise
  await Promise.resolve()
  equal(env.snapshot, null)
  equal(env.calls.length, 1)
  env.timers.tick(10000)
  equal(env.calls.length, 1)
})

test('a failed refresh leaves the last successful snapshot unchanged', async () => {
  const env = setup()
  env.controller.start()
  env.calls[0]!.resolve({ value: 42 })
  await env.calls[0]!.promise
  await Promise.resolve()
  deepEqual(env.snapshot, { value: 42 })
  const failedRefresh = env.controller.refresh()
  env.calls[1]!.reject(new Error('network unavailable'))
  await rejects(failedRefresh, /network/)
  deepEqual(env.snapshot, { value: 42 })
  equal(env.error?.message, 'network unavailable')
  env.controller.dispose()
})

test('late response from a stopped controller cannot overwrite a reopened snapshot', async () => {
  const env = setup()
  env.controller.start()
  env.controller.stop()
  env.controller.start()
  equal(env.calls.length, 1, 'reopening shares the outstanding request')
  env.calls[0]!.resolve('stale')
  await env.calls[0]!.promise
  await Promise.resolve()
  await Promise.resolve()
  equal(env.snapshot, null, 'the invalidated response is discarded')
  equal(env.calls.length, 2, 'settlement triggers an immediate fresh request')
  env.calls[1]!.resolve('current')
  await env.calls[1]!.promise
  await Promise.resolve()
  equal(env.snapshot, 'current')
  env.controller.dispose()
})

test('a rejected auto refresh does not escape and retries on schedule', async () => {
  const env = setup()
  env.controller.start()
  env.calls[0]!.reject(new Error('offline'))
  await Promise.resolve()
  await Promise.resolve()
  await Promise.resolve()
  equal(env.error?.message, 'offline')
  env.timers.tick(3000)
  equal(env.calls.length, 2)
  env.calls[1]!.reject(new Error('still offline'))
  await Promise.resolve()
  await Promise.resolve()
  await Promise.resolve()
  deepEqual(env.snapshot, null)
  env.controller.dispose()
})

test('a stale rejection after close cannot escape as an unhandled rejection', async () => {
  const env = setup()
  env.controller.start()
  env.controller.stop()
  env.controller.start()
  equal(env.calls.length, 1, 'reopening cannot overlap the unresolved old request')
  env.calls[0]!.reject(new Error('aborted by close'))
  await Promise.resolve()
  await Promise.resolve()
  await Promise.resolve()
  equal(env.calls.length, 2, 'the settled stale rejection triggers the requested refresh')
  env.controller.dispose()
})

test('hide/show serializes requests, discards stale data, then refreshes immediately', async () => {
  const env = setup()
  env.controller.start()
  env.setVisible(false)
  env.controller.notifyVisibility()
  env.setVisible(true)
  env.controller.notifyVisibility()
  equal(env.calls.length, 1, 'restoring visibility must not overlap the old request')
  env.calls[0]!.resolve('hidden result')
  await env.calls[0]!.promise
  await Promise.resolve()
  await Promise.resolve()
  equal(env.snapshot, null)
  equal(env.calls.length, 2, 'settlement triggers the requested fresh request')
  env.calls[1]!.resolve('visible result')
  await env.calls[1]!.promise
  await Promise.resolve()
  equal(env.snapshot, 'visible result')
  env.controller.dispose()
})

test('old settlement cannot clear a newer physical request lock or reapply stale data', async () => {
  const env = setup()
  env.controller.start()
  env.controller.stop()
  env.controller.start()
  equal(env.calls.length, 1)
  env.calls[0]!.resolve('old')
  await env.calls[0]!.promise
  await Promise.resolve()
  await Promise.resolve()
  equal(env.calls.length, 2)
  const refresh = env.controller.refresh()
  equal(env.calls.length, 2, 'manual refresh cannot overlap the new request')
  env.calls[1]!.resolve('current')
  await refresh
  await Promise.resolve()
  equal(env.snapshot, 'current')
  env.timers.tick(2999)
  equal(env.calls.length, 2)
  env.timers.tick(1)
  equal(env.calls.length, 3)
  env.controller.dispose()
})

test('stale rejection followed by visible refresh preserves existing snapshot', async () => {
  const env = setup()
  env.controller.start()
  env.calls[0]!.resolve('retained')
  await env.calls[0]!.promise
  await Promise.resolve()
  env.controller.stop()
  env.controller.start()
  equal(env.calls.length, 2)
  env.setVisible(false)
  env.controller.notifyVisibility()
  env.setVisible(true)
  env.controller.notifyVisibility()
  env.calls[1]!.reject(new Error('stale rejection'))
  await env.calls[1]!.promise.catch(() => undefined)
  await Promise.resolve()
  await Promise.resolve()
  equal(env.snapshot, 'retained')
  equal(env.error, null)
  equal(env.calls.length, 3)
  env.controller.dispose()
})

test('nullable formatting preserves zero and returns null for missing metrics', () => {
  equal(formatBytes(null), null)
  equal(formatPercent(null), null)
  equal(formatBytes(0), '0 B')
  equal(formatPercent(0), '0.0%')
})

export function monitoringNullableContract(overview: MonitoringOverview): string[] {
  const host: MonitoringHost | undefined = overview.hosts[0]
  if (!host) return []
  return [
    formatBytes(host.metrics.memory_used_bytes) ?? '—',
    formatPercent(host.metrics.memory_usage_percent) ?? '—',
    formatBytes(host.instances[0]?.metrics.process_rss_bytes ?? null) ?? '—',
    formatPercent(host.instances[0]?.metrics.memory_percent ?? null) ?? '—',
  ]
}

test('NULL RSS instance availability depends only on status and preserves sample presentation', () => {
  const metrics: MonitoringInstance['metrics'] = {
    status: 'fresh',
    sampled_at: 1799999998000,
    process_rss_bytes: null,
    memory_percent: null,
    active_chats: null,
    completed_chats: null,
  }
  equal(instanceMetricsUnavailable(metrics), false)
  deepEqual(instanceSamplePresentation(metrics), {
    rss: '—',
    memoryPercent: '—',
    activeChats: '—',
    completedChats: '—',
    statusLabel: 'fresh',
  })
  equal(instanceMetricsUnavailable({
    status: 'unavailable',
    sampled_at: 1799999998000,
    process_rss_bytes: 1024,
    memory_percent: 1,
    active_chats: 0,
    completed_chats: 0,
  }), true)
})

test('instanceSamplePresentation shows numeric zero and positive chat counts as visible strings', () => {
  const zeroMetrics: MonitoringInstance['metrics'] = {
    status: 'fresh',
    sampled_at: 1799999998000,
    process_rss_bytes: 1024 * 1024 * 180,
    memory_percent: 1.2,
    active_chats: 0,
    completed_chats: 0,
  }
  const zeroSample = instanceSamplePresentation(zeroMetrics)
  equal(zeroSample.activeChats, '0', 'zero active chats must display as 0, not —')
  equal(zeroSample.completedChats, '0', 'zero completed chats must display as 0, not —')
  equal(zeroSample.rss, '180.0 MB', 'RSS formatting preserved')
  equal(zeroSample.memoryPercent, '1.2%', 'memory percent formatting preserved')

  const positiveMetrics: MonitoringInstance['metrics'] = {
    ...zeroMetrics,
    active_chats: 3,
    completed_chats: 137,
  }
  const positiveSample = instanceSamplePresentation(positiveMetrics)
  equal(positiveSample.activeChats, '3')
  equal(positiveSample.completedChats, '137')
})

test('unavailable instances show — for chat counts regardless of backend values', () => {
  const unavailableMetrics: MonitoringInstance['metrics'] = {
    status: 'unavailable',
    sampled_at: 1799999998000,
    process_rss_bytes: 1024,
    memory_percent: 1,
    active_chats: 5,
    completed_chats: 100,
  }
  const sample = instanceSamplePresentation(unavailableMetrics)
  equal(sample.activeChats, '—', 'unavailable must mask active chats')
  equal(sample.completedChats, '—', 'unavailable must mask completed chats')
  equal(sample.rss, '—')
  equal(sample.memoryPercent, '—')
})



function compileSfcRender(source: string, filename: string) {
  const { descriptor, errors } = parse(source, { filename })
  if (errors.length || !descriptor.scriptSetup && !descriptor.template) {
    throw new Error(`${filename} could not be parsed: ${errors.join(', ')}`)
  }
  const bindings = descriptor.scriptSetup
    ? compileScript(descriptor, { id: `toolbar-test-${filename}` }).bindings
    : {}
  const template = compileTemplate({
    id: `toolbar-test-${filename}`,
    filename,
    source: descriptor.template?.content ?? '',
    compilerOptions: { bindingMetadata: bindings, mode: 'function' },
  })
  if (template.errors.length) throw new Error(`${filename} could not be compiled: ${template.errors.join(', ')}`)
  return new Function('Vue', template.code)(Vue) as (...args: unknown[]) => unknown
}

test('workspace controls render exactly one real icon with the panel in its required position', async () => {
  const panelIcon = {
    render: (context: unknown, cache: unknown) => Vue.cloneVNode(compileSfcRender(panelIconSource, 'PanelIcon.vue')(context, cache) as Vue.VNode, { 'data-workspace-icon': 'true' }),
    template: undefined,
  }
  const emptyComponent = defineComponent({ render: () => Vue.createVNode('div') })
  const elIcon = defineComponent({
    setup: (_props, { slots }) => () => Vue.createVNode('i', null, slots.default?.()),
  })
  const elTooltip = defineComponent({
    inheritAttrs: false,
    setup: (_props, { slots }) => () => slots.default?.(),
  })

  function compileFilePanel(files: Record<string, unknown>) {
    const bindings: Record<string, unknown> = {
      files: { ...files, fullscreen: false, homePath: '', previewPath: '' },
      t: (key: string) => key,
      syncDisabled: true,
      scaffoldOpen: false,
      syncOpen: false,
      PanelIcon: panelIcon,
      BoltIcon: emptyComponent,
      WrenchIcon: emptyComponent,
      FullScreen: emptyComponent,
      Refresh: emptyComponent,
      Sort: emptyComponent,
      FileTree: emptyComponent,
      FilePreview: emptyComponent,
      FileEditorModal: emptyComponent,
      ScaffoldDialog: emptyComponent,
      SyncDialog: emptyComponent,
    }
    return {
      components: {
        'el-icon': elIcon,
        'el-tooltip': elTooltip,
        FileTree: emptyComponent,
        FileEditorModal: emptyComponent,
        ScaffoldDialog: emptyComponent,
        SyncDialog: emptyComponent,
      },
      setup: () => bindings,
      render: compileSfcRender(filePanelSource, 'FilePanel.vue'),
    }
  }

  const files = { open: false }
  const bindings: Record<string, unknown> = {
    files,
    collapsed: false,
    sessions: [],
    sessionId: 'session-1',
    sending: false,
    canLoadMore: false,
    loadingSessions: false,
    showSettings: false,
    showSearch: false,
    showLogs: false,
    showMonitoring: false,
    meta: { defaults: { tts: '' } },
    speech: { autoplay: false, setAutoplay() {} },
    messages: [],
    isEmpty: true,
    headerTitle: 'Chat',
    roundCount: 0,
    sessionStats: {},
    lastRecord: null,
    bodyColor: 'white',
    SessionSidebar: emptyComponent,
    MessageList: emptyComponent,
    ChatInput: emptyComponent,
    StatsBar: emptyComponent,
    SettingsModal: emptyComponent,
    SearchModal: emptyComponent,
    LogModal: emptyComponent,
    MonitoringModal: emptyComponent,
    t: (key: string) => key,
    handleSelect() {},
    handleNew() {},
    handleSend() {},
    scrollArea: null,
    PanelIcon: panelIcon,
    DataLine: emptyComponent,
    Monitor: emptyComponent,
    FilePanel: compileFilePanel(files),
  }
  const component = {
    components: { 'el-icon': elIcon },
    setup: () => bindings,
    render: compileSfcRender(chatViewSource, 'ChatView.vue'),
  }

  async function renderPage() {
    const html = await renderToString(createSSRApp(component))
    const header = html.match(/<header class="topbar"[^>]*>([\s\S]*?)<\/header>/)?.[1]
    const panel = html.match(/<header class="panel-head"[^>]*>([\s\S]*?)<\/header>/)?.[1]
    if (files.open && !panel) throw new Error('Expanded workspace did not render FilePanel header')
    if (!header) throw new Error('ChatView topbar was not rendered')
    return {
      labels: [...header.matchAll(/aria-label="([^"]+)"/g)].map((match) => match[1]),
      toolbarIcons: (header.match(/data-workspace-icon="true"/g) ?? []).length,
      panelIcons: ((panel ?? '').match(/data-workspace-icon="true"/g) ?? []).length,
      totalIcons: (html.match(/data-workspace-icon="true"/g) ?? []).length,
    }
  }

  deepEqual(await renderPage(), {
    labels: ['logs.viewLogs', 'monitoring.title', 'files.title'],
    toolbarIcons: 1,
    panelIcons: 0,
    totalIcons: 1,
  })
  files.open = true
  deepEqual(await renderPage(), {
    labels: ['logs.viewLogs', 'monitoring.title'],
    toolbarIcons: 0,
    panelIcons: 1,
    totalIcons: 1,
  })
})

test('monitoring dialog height follows only the viewport and scrolls overflowing content', async () => {
  const source = monitoringDialogSource
  equal(/top="0"/.test(source), true, 'dialog must opt out of fixed top offset')
  equal(/\.el-overlay-dialog:has\(> \.monitoring-dialog\)\s*\{[^}]*display:\s*flex/.test(source), true, 'overlay must center short content vertically')
  equal(/\.el-overlay-dialog:has\(> \.monitoring-dialog\)\s*\{[^}]*align-items:\s*center/.test(source), true)
  equal(/\.el-overlay-dialog:has\(> \.monitoring-dialog\)\s*\{[^}]*overflow:\s*hidden/.test(source), true, 'overlay must not scroll instead of the body')
  equal(/\.monitoring-dialog\s*\{[^}]*margin:\s*50px\s+auto/.test(source), true, 'desktop must have equal viewport margins')
  equal(/\.monitoring-dialog\s*\{[^}]*height:\s*calc\(100dvh\s*-\s*100px\)/.test(source), true, 'desktop height must be viewport-derived, not content-derived')
  equal(/\.monitoring-dialog\s*\{[^}]*display:\s*flex/.test(source), true, 'dialog must use a bounded flex column')
  equal(/\.monitoring-dialog\s*\{[^}]*flex-direction:\s*column/.test(source), true)
  equal(/\.monitoring-body\s*\{[^}]*flex:\s*1/.test(source), true, 'body must consume remaining dialog height')
  equal(/\.monitoring-body\s*\{[^}]*min-height:\s*0/.test(source), true, 'body must shrink rather than grow the dialog')
  equal(/\.monitoring-body\s*\{[^}]*overflow-y:\s*auto/.test(source), true, 'body owns vertical scrolling')
  equal(/@media \(max-width: 760px\)[\s\S]*\.monitoring-dialog\s*\{[^}]*margin:\s*16px\s+auto/.test(source), true, 'narrow screens must have equal 16px margins')
  equal(/@media \(max-width: 760px\)[\s\S]*\.monitoring-dialog\s*\{[^}]*height:\s*calc\(100dvh\s*-\s*32px\)/.test(source), true)
})

test('MonitoringModal uses a 3000ms polling interval', () => {
  const source = monitoringDialogSource
  equal(/intervalMs:\s*3000/.test(source), true, 'MonitoringModal must explicitly pass intervalMs: 3000')
})

test('MonitoringModal column headers match the required chat-count table', () => {
  const source = monitoringDialogSource
  const headMatch = source.match(/<thead>([\s\S]*?)<\/thead>/)
  if (!headMatch) throw new Error('MonitoringModal must render a thead')
  const headers = [...headMatch[1]!.matchAll(/<th[^>]*>([\s\S]*?)<\/th>/g)].map((m) => m[1]!.trim())
  const expected = [
    "{{ t('monitoring.instance') }}",
    "{{ t('monitoring.role') }}",
    'PID',
    "{{ t('monitoring.rss') }}",
    "{{ t('monitoring.memoryPercent') }}",
    "{{ t('monitoring.activeChats') }}",
    "{{ t('monitoring.completedChats') }}",
    "{{ t('monitoring.status') }}",
  ]
  deepEqual(headers, expected, 'column order must be 实例|角色|PID|RSS|占总内存|处理中|已结束|状态')
})

test('MonitoringModal renders chat count cells and no stale-warning branch', () => {
  const source = monitoringDialogSource
  equal(/sample\.activeChats/.test(source), true, 'template must render active chat count')
  equal(/sample\.completedChats/.test(source), true, 'template must render completed chat count')
  equal(/showStaleWarning/.test(source), false, 'stale-warning branch must be removed from template')
  equal(/monitoring\.stale/.test(source), false, 'stale i18n label must not be referenced')
})

test('monitoring auto-refresh copy reflects a 3 second cadence in zh-cn and en', async () => {
  const { default: zh } = await import('../../i18n/messages/zh-cn.ts')
  const { default: en } = await import('../../i18n/messages/en.ts')
  equal(zh.monitoring.autoRefresh.includes('3'), true, `zh autoRefresh should mention 3 seconds, got: ${zh.monitoring.autoRefresh}`)
  equal(en.monitoring.autoRefresh.includes('3'), true, `en autoRefresh should mention 3 seconds, got: ${en.monitoring.autoRefresh}`)
  equal(zh.monitoring.description.includes('3'), true, `zh description should mention 3 seconds, got: ${zh.monitoring.description}`)
  equal(en.monitoring.description.includes('3'), true, `en description should mention 3 seconds, got: ${en.monitoring.description}`)
})

test('monitoring i18n exposes active/completed chat labels with dialogue-specific help', async () => {
  const { default: zh } = await import('../../i18n/messages/zh-cn.ts')
  const { default: en } = await import('../../i18n/messages/en.ts')
  equal(zh.monitoring.activeChats, '处理中')
  equal(zh.monitoring.completedChats, '已结束')
  equal(typeof zh.monitoring.activeChatsHelp, 'string')
  equal(typeof zh.monitoring.completedChatsHelp, 'string')
  equal(zh.monitoring.completedChatsHelp.includes('成功'), true, 'completed help must mention success')
  equal(zh.monitoring.completedChatsHelp.includes('失败'), true, 'completed help must mention failure')
  equal(zh.monitoring.completedChatsHelp.includes('取消'), true, 'completed help must mention cancellation')
  equal(typeof en.monitoring.activeChats, 'string')
  equal(typeof en.monitoring.completedChats, 'string')
  equal(typeof en.monitoring.activeChatsHelp, 'string')
  equal(typeof en.monitoring.completedChatsHelp, 'string')
  equal(en.monitoring.completedChatsHelp.toLowerCase().includes('success'), true)
  equal(en.monitoring.completedChatsHelp.toLowerCase().includes('fail'), true)
  equal(en.monitoring.completedChatsHelp.toLowerCase().includes('cancel'), true)
})

test('monitoring status i18n maps fresh to normal and unavailable to query failed', async () => {
  const { default: zh } = await import('../../i18n/messages/zh-cn.ts')
  const { default: en } = await import('../../i18n/messages/en.ts')
  equal(zh.monitoring.fresh, '正常')
  equal(zh.monitoring.unavailable, '查询失败')
  equal(en.monitoring.fresh.toLowerCase(), 'normal')
  equal(en.monitoring.unavailable.toLowerCase(), 'query failed')
  equal('stale' in zh.monitoring, false, 'zh monitoring.stale must be removed')
  equal('stale' in en.monitoring, false, 'en monitoring.stale must be removed')
})

interface MonitoringSsrFixtureOptions {
  refreshFailed?: boolean
  lastSuccessAt?: number | null
  lastUpdated?: string
}

async function renderMonitoringDialogSsr(options: MonitoringSsrFixtureOptions = {}) {
  const emptyComponent = defineComponent({ render: () => Vue.createVNode('div') })
  const elIcon = defineComponent({
    setup: (_props, { slots }) => () => Vue.createVNode('i', null, slots.default?.()),
  })
  const elDialog = defineComponent({
    inheritAttrs: false,
    setup: (_props, { slots }) => () => Vue.createVNode('div', { class: 'el-dialog-stub' }, slots.default?.()),
  })

  const formatTime = (timestamp: number) => new Date(timestamp).toISOString().slice(11, 19)
  const sample: MonitoringOverview = {
    self: 'reg-1',
    server_time: 1799999999000,
    hosts: [
      {
        host_id: 'host-1',
        hostname: 'alpha',
        current: true,
        instance_count: 2,
        metrics: {
          status: 'fresh',
          sampled_at: 1799999998000,
          cpu_usage_percent: 5,
          cpu_cores: 4,
          memory_total_bytes: 8 * 1024 * 1024 * 1024,
          memory_used_bytes: 4 * 1024 * 1024 * 1024,
          memory_usage_percent: 50,
          reporter_reg_id: 'reg-1',
        },
        instances: [
          {
            reg_id: 'reg-1',
            host_id: 'host-1',
            address: '127.0.0.1:8080',
            role: 'leader',
            pid: 4242,
            current: true,
            metrics: {
              status: 'fresh',
              sampled_at: 1799999998000,
              process_rss_bytes: 180 * 1024 * 1024,
              memory_percent: 2.2,
              active_chats: 3,
              completed_chats: 137,
            },
          },
          {
            reg_id: 'reg-2',
            host_id: 'host-1',
            address: '127.0.0.1:8081',
            role: 'follower',
            pid: 4343,
            current: false,
            metrics: {
              status: 'unavailable',
              sampled_at: 1799999998000,
              process_rss_bytes: null,
              memory_percent: null,
              active_chats: null,
              completed_chats: null,
            },
          },
        ],
      },
    ],
  }

  const zhKeys: Record<string, string> = {
    'monitoring.title': '资源监控',
    'monitoring.description': '每 3 秒更新一次，仅显示当前状态',
    'monitoring.autoRefresh': '自动刷新 · 3 秒',
    'monitoring.refresh': '刷新监控数据',
    'monitoring.close': '关闭资源监控',
    'monitoring.refreshFailed': '刷新失败，当前展示的是上次数据',
    'monitoring.loading': '正在加载监控数据',
    'monitoring.loadFailed': '监控数据加载失败，请重试',
    'monitoring.retry': '重试',
    'monitoring.empty': '暂无主机或实例',
    'monitoring.currentHost': '当前主机',
    'monitoring.instanceCount': '{n} 个实例',
    'monitoring.currentInstance': '当前实例',
    'monitoring.cpuUsage': 'CPU 使用率',
    'monitoring.memoryUsage': '内存使用率',
    'monitoring.cpuCores': '{n} 核',
    'monitoring.memoryUsedTotal': '已用 {used} / {total}',
    'monitoring.cpuMeter': '{host} CPU 使用率',
    'monitoring.memoryMeter': '{host} 内存使用率',
    'monitoring.noData': '暂无数据',
    'monitoring.instance': '实例',
    'monitoring.role': '角色',
    'monitoring.rss': '内存 (RSS)',
    'monitoring.memoryPercent': '占总内存',
    'monitoring.activeChats': '处理中',
    'monitoring.completedChats': '已结束',
    'monitoring.activeChatsHelp': '处理中对话',
    'monitoring.completedChatsHelp': '已结束对话（含成功、失败、取消）',
    'monitoring.status': '状态',
    'monitoring.fresh': '正常',
    'monitoring.unavailable': '查询失败',
    'monitoring.updatedAt': '{time} 更新',
    'monitoring.pendingHost': '主机归属待确认',
  }
  const t = (key: string, params: Record<string, unknown> = {}) => {
    let value = zhKeys[key] ?? key
    for (const [k, v] of Object.entries(params)) value = value.replace(`{${k}}`, String(v))
    return value
  }

  const lastSuccessAt = options.lastSuccessAt ?? 1799999998000
  const lastUpdated = options.lastUpdated ?? t('monitoring.updatedAt', { time: '10:00:00' })
  const bindings: Record<string, unknown> = {
    props: { show: true },
    overview: sample,
    lastSuccessAt,
    loading: false,
    refreshing: false,
    refreshFailed: options.refreshFailed ?? false,
    initialFailed: false,
    hosts: sample.hosts,
    lastUpdated,
    t,
    formatTime,
    hostName: (host: MonitoringHost) => host.hostname,
    hostMetricsUnavailable: () => false,
    statusLabel: (status: string) => (status === 'fresh' ? t('monitoring.fresh') : t('monitoring.unavailable')),
    instanceSample: (metrics: MonitoringInstance['metrics']) =>
      instanceSamplePresentation(
        metrics,
        metrics.status === 'fresh' ? t('monitoring.fresh') : t('monitoring.unavailable'),
      ),
    bytes: (b: number | null) => (b === null ? '—' : `${Math.round(b / 1024 / 1024)} MB`),
    percent: (p: number | null) => (p === null ? '—' : `${p.toFixed(1)}%`),
    meterValue: () => 0,
    refresh: () => Promise.resolve(),
    emit: () => undefined,
    Close: emptyComponent,
    Loading: emptyComponent,
    Refresh: emptyComponent,
  }

  const component = {
    components: { 'el-dialog': elDialog, 'el-icon': elIcon },
    setup: () => bindings,
    render: compileSfcRender(monitoringDialogSource, 'MonitoringModal.vue'),
  }

  return renderToString(createSSRApp(component))
}

test('MonitoringModal SSR renders chat count columns with normal and query failed statuses', async () => {
  const html = await renderMonitoringDialogSsr()
  const headerRow = html.match(/<thead>([\s\S]*?)<\/thead>/)?.[1] ?? ''
  const headers = [...headerRow.matchAll(/<th[^>]*>([\s\S]*?)<\/th>/g)].map((m) => m[1]!.trim())
  deepEqual(headers, ['实例', '角色', 'PID', '内存 (RSS)', '占总内存', '处理中', '已结束', '状态'])

  const rows = [...html.matchAll(/<tbody>([\s\S]*?)<\/tbody>/g)]
  if (!rows.length) throw new Error('expected tbody in SSR output')
  equal(/<td[^>]*>\s*leader\s*<\/td>/.test(html), true, 'role column retained')
  equal(/<td[^>]*>\s*4242\s*<\/td>/.test(html), true, 'PID column retained for fresh instance')
  equal(/<td[^>]*>\s*4343\s*<\/td>/.test(html), true, 'PID column retained for unavailable instance')
  equal(/<td[^>]*>\s*3\s*<\/td>/.test(html), true, 'active chat count visible')
  equal(/<td[^>]*>\s*137\s*<\/td>/.test(html), true, 'completed chat count visible')
  equal(html.includes('正常'), true, 'fresh status renders normal label')
  equal(html.includes('查询失败'), true, 'unavailable status renders query failed label')
  equal(html.includes('数据已过期'), false, 'stale label must not appear in SSR output')
  equal(html.includes('自动刷新 · 3 秒'), true, 'auto-refresh copy reflects 3 seconds')
  equal(/class="warning"/.test(html), false, 'warning div must not render when refreshFailed is false')
})

test('MonitoringModal SSR surfaces the refresh-failure warning and last-success time while keeping the previous snapshot', async () => {
  const html = await renderMonitoringDialogSsr({ refreshFailed: true })
  // Find a div with class="warning" and role="alert" (any attribute order). Vue may emit them in any order.
  // The warning body has no nested divs, so a lazy match captures exactly the warning element.
  const warningMatch = html.match(/<div\b(?=[^>]*class="warning")(?=[^>]*role="alert")[^>]*>([\s\S]*?)<\/div>/)
  if (!warningMatch) {
    const bodyIdx = html.indexOf('monitoring-body')
    const snippet = bodyIdx >= 0 ? html.slice(bodyIdx, bodyIdx + 500) : html.slice(0, 500)
    throw new Error(`expected a div with class="warning" and role="alert" in SSR output, body snippet: ${snippet}`)
  }
  const warningText = warningMatch[1]!.replace(/<[^>]+>/g, '').replace(/\s+/g, ' ').trim()
  equal(warningText.includes('刷新失败，当前展示的是上次数据'), true, `warning must include the refresh-failed copy, got: ${warningText}`)
  equal(warningText.includes('10:00:00 更新'), true, `warning must append the last successful update time, got: ${warningText}`)
  equal(warningText.includes('·'), true, 'warning must include the · separator before the time')

  // The previous snapshot rows must still be visible below the warning.
  equal(/<td[^>]*>\s*leader\s*<\/td>/.test(html), true, 'previous snapshot rows remain visible after refresh failure')
  equal(/<td[^>]*>\s*137\s*<\/td>/.test(html), true, 'previous snapshot completed-chat count remains visible after refresh failure')
})

export async function runMonitoringTests() {
  let failed = 0
  for (const { name, fn } of tests) {
    try {
      await fn()
      console.log(`PASS ${name}`)
    } catch (error) {
      failed++
      console.error(`FAIL ${name}`)
      console.error(error)
    }
  }
  if (failed) throw new Error(`${failed} monitoring tests failed`)
  return tests.length
}

await runMonitoringTests()
