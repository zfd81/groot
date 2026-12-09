import type { MonitoringInstance } from '../../api/types'

export interface PollingControllerOptions {
  intervalMs?: number
  isDocumentVisible?: () => boolean
  setTimeout?: (handler: () => void, timeout?: number) => ReturnType<typeof setTimeout>
  clearTimeout?: (id: ReturnType<typeof setTimeout>) => void
}

export interface PollingController {
  start(): void
  stop(): void
  refresh(): Promise<void>
  notifyVisibility(): void
  dispose(): void
  isCurrent(generation: number): boolean
  readonly generation: number
}

export function createPollingController(
  load: () => Promise<void>,
  {
    intervalMs = 5000,
    isDocumentVisible = () => document.visibilityState !== 'hidden',
    setTimeout: schedule = globalThis.setTimeout,
    clearTimeout: cancel = globalThis.clearTimeout,
  }: PollingControllerOptions = {},
): PollingController {
  let started = false
  let disposed = false
  let inFlight = false
  let timer: ReturnType<typeof setTimeout> | null = null
  let generation = 0

  function clearTimer() {
    if (timer !== null) cancel(timer)
    timer = null
  }

  function canLoad() {
    return started && !disposed && isDocumentVisible()
  }

  function scheduleNext() {
    if (!canLoad()) return
    clearTimer()
    timer = schedule(() => {
      timer = null
      void runLoad().catch(() => undefined)
    }, intervalMs)
  }

  async function runLoad(): Promise<void> {
    if (!canLoad() || inFlight) return
    const requestGeneration = generation
    inFlight = true
    clearTimer()
    try {
      await load()
    } finally {
      inFlight = false
      if (requestGeneration === generation) {
        scheduleNext()
      } else if (canLoad()) {
        void runLoad().catch(() => undefined)
      }
    }
  }

  function invalidate() {
    generation++
    clearTimer()
  }

  return {
    start() {
      if (disposed || started) return
      started = true
      invalidate()
      void runLoad().catch(() => undefined)
    },
    stop() {
      if (disposed) return
      started = false
      invalidate()
    },
    refresh() {
      return runLoad()
    },
    notifyVisibility() {
      if (disposed || !started) return
      if (!isDocumentVisible()) {
        invalidate()
        return
      }
      if (inFlight) return
      invalidate()
      void runLoad().catch(() => undefined)
    },
    dispose() {
      if (disposed) return
      disposed = true
      started = false
      invalidate()
    },
    isCurrent(requestGeneration: number) {
      return canLoad() && requestGeneration === generation
    },
    get generation() {
      return generation
    },
  }
}

export function instanceMetricsUnavailable(metrics: MonitoringInstance['metrics']): boolean {
  return metrics.status === 'unavailable'
}

export function instanceSamplePresentation(
  metrics: MonitoringInstance['metrics'],
  formatTime: (timestamp: number) => string,
  statusLabel: string = metrics.status,
  sampledAt: string = `sampled at ${formatTime(metrics.sampled_at)}`,
) {
  const unavailable = instanceMetricsUnavailable(metrics)
  return {
    rss: unavailable ? '—' : formatBytes(metrics.process_rss_bytes) ?? '—',
    memoryPercent: unavailable ? '—' : formatPercent(metrics.memory_percent) ?? '—',
    statusLabel,
    sampledAt: metrics.status === 'stale' ? sampledAt : null,
    showStaleWarning: metrics.status === 'stale',
  }
}

export function formatBytes(bytes: number | null): string | null {
  if (bytes === null) return null
  if (bytes < 1024) return `${bytes} B`
  const units = ['KB', 'MB', 'GB', 'TB', 'PB']
  let value = bytes / 1024
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit++
  }
  return `${value.toFixed(1)} ${units[unit]}`
}

export function formatPercent(percent: number | null): string | null {
  return percent === null ? null : `${percent.toFixed(1)}%`
}
