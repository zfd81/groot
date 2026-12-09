<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Close, Loading, Refresh } from '@element-plus/icons-vue'
import { api } from '../../api/client'
import type { MonitoringHost, MonitoringInstance, MonitoringOverview, MonitoringStatus } from '../../api/types'
import { createPollingController, formatBytes, formatPercent, instanceSamplePresentation } from './monitoring'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [value: boolean] }>()
const { t, locale } = useI18n()

const overview = ref<MonitoringOverview | null>(null)
const lastSuccessAt = ref<number | null>(null)
const loading = ref(false)
const refreshing = ref(false)
const refreshFailed = ref(false)
const initialFailed = ref(false)

const controller = createPollingController(load, { intervalMs: 5000 })

async function load() {
  const generation = controller.generation
  if (!overview.value) loading.value = true
  refreshing.value = true
  try {
    const next = await api.get<MonitoringOverview>('/web/monitoring/overview')
    if (!controller.isCurrent(generation)) return
    overview.value = next
    lastSuccessAt.value = Date.now()
    refreshFailed.value = false
    initialFailed.value = false
  } catch (error) {
    if (!controller.isCurrent(generation)) return
    if (overview.value) refreshFailed.value = true
    else initialFailed.value = true
    throw error
  } finally {
    if (controller.isCurrent(generation)) {
      loading.value = false
      refreshing.value = false
    }
  }
}

async function refresh() {
  try {
    await controller.refresh()
  } catch {
    // The failed state is rendered while the last successful snapshot remains visible.
  }
}

watch(
  () => props.show,
  (show) => {
    if (show) controller.start()
    else controller.stop()
  },
)

function notifyVisibility() {
  controller.notifyVisibility()
}

onMounted(() => document.addEventListener('visibilitychange', notifyVisibility))
onBeforeUnmount(() => {
  document.removeEventListener('visibilitychange', notifyVisibility)
  controller.dispose()
})

const hosts = computed(() => overview.value?.hosts ?? [])
const lastUpdated = computed(() =>
  lastSuccessAt.value === null ? '' : t('monitoring.updatedAt', { time: formatTime(lastSuccessAt.value) }),
)

function formatTime(timestamp: number): string {
  return new Date(timestamp).toLocaleTimeString(locale.value === 'zh-cn' ? 'zh-CN' : 'en-US', { hour12: false })
}

function sampleLabel(status: MonitoringStatus, sampledAt: number): string {
  if (status === 'unavailable') return t('monitoring.noData')
  return t('monitoring.sampledAt', { time: formatTime(sampledAt) })
}

function hostName(host: MonitoringHost): string {
  return host.host_id === '__pending__' ? t('monitoring.pendingHost') : host.hostname
}

function hostMetricsUnavailable(metrics: MonitoringHost['metrics']): boolean {
  return (
    metrics.status === 'unavailable' ||
    (metrics.cpu_usage_percent === null &&
      metrics.cpu_cores === null &&
      metrics.memory_total_bytes === null &&
      metrics.memory_used_bytes === null &&
      metrics.memory_usage_percent === null)
  )
}

function statusLabel(status: MonitoringStatus): string {
  return status === 'fresh' ? t('monitoring.fresh') : status === 'stale' ? t('monitoring.stale') : t('monitoring.unavailable')
}

function instanceSample(metrics: MonitoringInstance['metrics']) {
  return instanceSamplePresentation(
    metrics,
    formatTime,
    statusLabel(metrics.status),
    sampleLabel(metrics.status, metrics.sampled_at),
  )
}

function bytes(bytes: number | null): string {
  return formatBytes(bytes) ?? '—'
}

function percent(value: number | null): string {
  return formatPercent(value) ?? '—'
}

function meterValue(value: number | null, status: MonitoringStatus): number {
  return value === null || status === 'unavailable' ? 0 : Math.min(100, Math.max(0, value))
}
</script>

<template>
  <el-dialog
    :model-value="props.show"
    :title="t('monitoring.title')"
    :show-close="false"
    width="min(1180px, calc(100vw - 48px))"
    top="0"
    class="monitoring-dialog"
    @update:model-value="(value: boolean) => emit('update:show', value)"
  >
    <div class="monitoring-head">
      <div class="head-copy">
        <h2>{{ t('monitoring.title') }}</h2>
        <p>{{ t('monitoring.description') }}</p>
      </div>
      <span class="auto-refresh">{{ t('monitoring.autoRefresh') }}</span>
      <span class="updated-at">{{ lastUpdated }}</span>
      <button
        class="head-button"
        type="button"
        :title="t('monitoring.refresh')"
        :aria-label="t('monitoring.refresh')"
        :disabled="refreshing"
        @click="refresh"
      >
        <el-icon :class="{ 'is-loading': refreshing }" :size="16">
          <Loading v-if="refreshing" />
          <Refresh v-else />
        </el-icon>
      </button>
      <div class="head-divider" />
      <button
        class="head-button"
        type="button"
        :title="t('monitoring.close')"
        :aria-label="t('monitoring.close')"
        @click="emit('update:show', false)"
      >
        <el-icon :size="16"><Close /></el-icon>
      </button>
    </div>

    <div class="monitoring-body">
      <div v-if="refreshFailed" class="warning" role="alert">
        {{ t('monitoring.refreshFailed') }}<span v-if="lastUpdated"> · {{ lastUpdated }}</span>
      </div>
      <div v-if="loading" class="state" role="status">
        <el-icon class="is-loading"><Loading /></el-icon>
        {{ t('monitoring.loading') }}
      </div>
      <div v-else-if="initialFailed" class="state" role="alert">
        <p>{{ t('monitoring.loadFailed') }}</p>
        <button class="retry-button" type="button" @click="refresh">{{ t('monitoring.retry') }}</button>
      </div>
      <div v-else-if="!hosts.length" class="state">{{ t('monitoring.empty') }}</div>
      <section v-for="host in hosts" v-else :key="host.host_id" class="host-card">
        <header class="host-heading">
          <span v-if="host.current" class="current-label">{{ t('monitoring.currentHost') }}</span>
          <h3 :title="hostName(host)">{{ hostName(host) }}</h3>
          <span class="instance-count">{{ t('monitoring.instanceCount', { n: host.instance_count }) }}</span>
        </header>
        <p
          v-if="host.metrics.status === 'stale'"
          class="sample-status stale"
        >
          {{ sampleLabel(host.metrics.status, host.metrics.sampled_at) }}
        </p>
        <p v-else-if="host.metrics.status === 'unavailable'" class="sample-status">
          {{ t('monitoring.noData') }}
        </p>
        <div class="host-metrics">
          <div class="metric">
            <span class="metric-label">{{ t('monitoring.cpuUsage') }}</span>
            <strong>{{ hostMetricsUnavailable(host.metrics) ? '—' : percent(host.metrics.cpu_usage_percent) }}</strong>
            <div
              class="meter"
              role="meter"
              :aria-label="t('monitoring.cpuMeter', { host: hostName(host) })"
              :aria-valuenow="hostMetricsUnavailable(host.metrics) ? undefined : host.metrics.cpu_usage_percent ?? undefined"
              aria-valuemin="0"
              aria-valuemax="100"
            >
              <span :style="{ width: `${meterValue(host.metrics.cpu_usage_percent, host.metrics.status)}%` }" />
            </div>
            <span class="metric-detail">
              {{ host.metrics.cpu_cores === null ? '—' : t('monitoring.cpuCores', { n: host.metrics.cpu_cores }) }}
            </span>
          </div>
          <div class="metric">
            <span class="metric-label">{{ t('monitoring.memoryUsage') }}</span>
            <strong>{{ hostMetricsUnavailable(host.metrics) ? '—' : percent(host.metrics.memory_usage_percent) }}</strong>
            <div
              class="meter"
              role="meter"
              :aria-label="t('monitoring.memoryMeter', { host: hostName(host) })"
              :aria-valuenow="hostMetricsUnavailable(host.metrics) ? undefined : host.metrics.memory_usage_percent ?? undefined"
              aria-valuemin="0"
              aria-valuemax="100"
            >
              <span :style="{ width: `${meterValue(host.metrics.memory_usage_percent, host.metrics.status)}%` }" />
            </div>
            <span class="metric-detail">
              <template v-if="host.metrics.memory_total_bytes !== null">
                {{ t('monitoring.memoryUsedTotal', { used: bytes(host.metrics.memory_used_bytes), total: bytes(host.metrics.memory_total_bytes) }) }}
              </template>
              <template v-else>—</template>
            </span>
          </div>
        </div>
        <div class="instance-scroll">
          <table>
            <thead>
              <tr>
                <th>{{ t('monitoring.instance') }}</th>
                <th>{{ t('monitoring.role') }}</th>
                <th>PID</th>
                <th>{{ t('monitoring.rss') }}</th>
                <th>{{ t('monitoring.memoryPercent') }}</th>
                <th>{{ t('monitoring.status') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="instance in host.instances" :key="instance.reg_id">
                <template v-for="sample in [instanceSample(instance.metrics)]" :key="instance.reg_id">
                <td>
                  <div class="instance-address">
                    <span :title="instance.address">{{ instance.address }}</span>
                    <span v-if="instance.current" class="current-label">{{ t('monitoring.currentInstance') }}</span>
                  </div>
                </td>
                <td>{{ instance.role }}</td>
                <td>{{ instance.pid }}</td>
                <td>{{ sample.rss }}</td>
                <td>{{ sample.memoryPercent }}</td>
                <td :class="{ 'stale-text': sample.showStaleWarning }">
                  <div>{{ sample.statusLabel }}</div>
                  <div v-if="sample.showStaleWarning" class="sample-time">
                    {{ sample.sampledAt }}
                  </div>
                </td>
                </template>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </div>
  </el-dialog>
</template>

<style scoped>
.monitoring-head {
  display: flex;
  align-items: center;
  gap: 12px;
  min-height: 72px;
  padding: 12px 16px 12px 24px;
  border-bottom: 1px solid var(--el-border-color-lighter);
}
.head-copy {
  flex: 1;
  min-width: 160px;
}
.head-copy h2 {
  margin: 0;
  font-size: 1.05em;
}
.head-copy p {
  margin: 5px 0 0;
  color: var(--el-text-color-secondary);
  font-size: 0.78em;
}
.auto-refresh,
.updated-at {
  flex-shrink: 0;
  color: var(--el-text-color-secondary);
  font-size: 0.78em;
}
.head-button {
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--el-text-color-primary);
  cursor: pointer;
}
.head-button:hover:not(:disabled) {
  background: var(--el-fill-color);
}
.head-button:disabled {
  cursor: default;
  opacity: 0.5;
}
.head-divider {
  width: 1px;
  height: 22px;
  background: var(--el-border-color);
}
.monitoring-body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 20px 24px 24px;
}
.warning {
  margin-bottom: 16px;
  padding: 10px 12px;
  border-radius: 8px;
  background: var(--el-color-warning-light-9);
  color: var(--el-color-warning-dark-2);
  font-size: 0.85em;
}
.state {
  padding: 48px 16px;
  text-align: center;
  color: var(--el-text-color-secondary);
}
.retry-button {
  padding: 6px 16px;
  border: 1px solid var(--el-border-color);
  border-radius: 6px;
  background: transparent;
  color: inherit;
  cursor: pointer;
}
.host-card {
  padding: 20px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 12px;
  background: var(--el-bg-color);
}
.host-card + .host-card {
  margin-top: 16px;
}
.host-heading {
  display: flex;
  align-items: center;
  gap: 10px;
}
.host-heading h3 {
  min-width: 0;
  margin: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 1em;
}
.current-label {
  flex-shrink: 0;
  padding: 2px 6px;
  border-radius: 4px;
  background: var(--el-color-primary-light-9);
  color: var(--el-color-primary);
  font-size: 0.75em;
  white-space: nowrap;
}
.instance-count {
  margin-left: auto;
  flex-shrink: 0;
  color: var(--el-text-color-secondary);
  font-size: 0.8em;
}
.sample-status {
  margin: 8px 0 0;
  color: var(--el-text-color-secondary);
  font-size: 0.78em;
}
.stale,
.stale-text {
  color: var(--el-color-warning);
}
.sample-time {
  margin-top: 4px;
  font-size: 0.9em;
}
.host-metrics {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 32px;
  margin: 22px 0;
}
.metric {
  display: grid;
  grid-template-columns: 1fr auto;
  gap: 8px 16px;
}
.metric-label,
.metric-detail {
  color: var(--el-text-color-secondary);
  font-size: 0.82em;
}
.metric strong {
  font-size: 1.3em;
  font-variant-numeric: tabular-nums;
}
.metric-detail {
  grid-column: 1 / -1;
}
.meter {
  grid-column: 1 / -1;
  height: 6px;
  overflow: hidden;
  border-radius: 3px;
  background: var(--el-fill-color-dark);
}
.meter span {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: var(--el-color-primary);
  transition: width 0.25s ease;
}
.instance-scroll {
  max-height: 320px;
  overflow: auto;
}
table {
  width: 100%;
  min-width: 760px;
  border-collapse: collapse;
  font-size: 0.82em;
}
th,
td {
  padding: 10px 12px;
  border-bottom: 1px solid var(--el-border-color-extra-light);
  text-align: left;
  white-space: nowrap;
}
th {
  color: var(--el-text-color-secondary);
  font-weight: 500;
}
td {
  font-variant-numeric: tabular-nums;
}
.instance-address {
  display: flex;
  align-items: center;
  gap: 8px;
  max-width: 320px;
}
.instance-address > span:first-child {
  overflow: hidden;
  text-overflow: ellipsis;
}
@media (max-width: 760px) {
  .monitoring-head {
    flex-wrap: wrap;
    gap: 8px;
    padding-left: 16px;
  }
  .head-copy {
    flex-basis: calc(100% - 100px);
  }
  .auto-refresh {
    order: 5;
  }
  .updated-at {
    order: 6;
    margin-left: auto;
  }
  .monitoring-body {
    padding: 16px;
  }
  .host-card {
    padding: 16px;
  }
  .host-metrics {
    grid-template-columns: 1fr;
    gap: 20px;
  }
}
</style>

<style>
.el-overlay-dialog:has(> .monitoring-dialog) {
  display: flex;
  align-items: center;
  overflow: hidden;
}
.monitoring-dialog {
  display: flex;
  flex-direction: column;
  width: calc(100vw - 48px);
  max-width: 1180px;
  height: calc(100dvh - 100px);
  margin: 50px auto;
  padding: 0;
  overflow: hidden;
  border-radius: 16px;
}
.monitoring-dialog .el-dialog__header {
  display: none;
}
.monitoring-dialog .el-dialog__body {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-height: 0;
  padding: 0;
}
@media (max-width: 760px) {
  .monitoring-dialog {
    width: calc(100vw - 32px) !important;
    height: calc(100dvh - 32px);
    margin: 16px auto;
  }
}
</style>
