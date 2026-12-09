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
      intervalMs: 5000,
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
  env.timers.tick(4999)
  equal(env.calls.length, 1)
  env.timers.tick(1)
  equal(env.calls.length, 2)
  env.controller.dispose()
})

test('an in-flight load prevents overlapping polls and schedules from settlement', async () => {
  const env = setup()
  env.controller.start()
  env.timers.tick(15000)
  equal(env.calls.length, 1)
  env.calls[0]!.resolve('snapshot')
  await env.calls[0]!.promise
  await Promise.resolve()
  env.timers.tick(4999)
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
  env.timers.tick(10000)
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
  env.timers.tick(5000)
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
  env.timers.tick(4999)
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
  const formatTime = (timestamp: number) => `time-${timestamp}`
  const sampledTime = formatTime(1799999998000)
  for (const status of ['fresh', 'stale'] as const) {
    const metrics: MonitoringInstance['metrics'] = {
      status,
      sampled_at: 1799999998000,
      process_rss_bytes: null,
      memory_percent: null,
    }
    equal(instanceMetricsUnavailable(metrics), false)
    deepEqual(instanceSamplePresentation(metrics, formatTime), {
      rss: '—',
      memoryPercent: '—',
      statusLabel: status,
      sampledAt: status === 'stale' ? `sampled at ${sampledTime}` : null,
      showStaleWarning: status === 'stale',
    })
  }
  equal(instanceMetricsUnavailable({
    status: 'unavailable',
    sampled_at: 1799999998000,
    process_rss_bytes: 1024,
    memory_percent: 1,
  }), true)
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
