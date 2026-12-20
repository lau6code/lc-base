<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { EChartsOption } from 'echarts'
import * as echarts from 'echarts/core'
import { LineChart, type LineSeriesOption } from 'echarts/charts'
import {
  GridComponent,
  TooltipComponent,
} from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'

import { fetchOpsMetrics, type OpsRange } from '@/api/ops'
import { errorMessageFrom } from '@/api/errorMessages'
import { useThemeStore } from '@/stores/theme'
import type { MetricPoint, OpsMetrics } from '@/types'

echarts.use([LineChart, GridComponent, TooltipComponent, CanvasRenderer])

const { t } = useI18n()
const theme = useThemeStore()

const ranges: OpsRange[] = ['1h', '3h', '6h', '12h', '1d', '3d', '7d']
const range = ref<OpsRange>('1h')
const metrics = ref<OpsMetrics | null>(null)
const loadError = ref('')
const loading = ref(false)

const cpuChartEl = ref<HTMLDivElement>()
const memChartEl = ref<HTMLDivElement>()
let cpuChart: echarts.ECharts | null = null
let memChart: echarts.ECharts | null = null

function formatMiB(bytes: number): string {
  return `${(bytes / 1024 / 1024).toFixed(1)} MiB`
}

function formatUptime(seconds: number): string {
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  if (days > 0) return t('ops.uptimeDays', { days, hours })
  if (hours > 0) return t('ops.uptimeHours', { hours, minutes })
  return t('ops.uptimeMinutes', { minutes })
}

const current = computed(() => metrics.value?.current ?? null)
const hasPoints = computed(() => (metrics.value?.series.points.length ?? 0) > 0)

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    metrics.value = await fetchOpsMetrics(range.value)
    renderChart()
  } catch (err) {
    // 读取失败要显示原因，不能画成没有数据。
    loadError.value = errorMessageFrom(err)
    metrics.value = null
    renderChart()
  } finally {
    loading.value = false
  }
}

/** 图表配色跟随主题 CSS 变量。 */
function chartColors() {
  const styles = getComputedStyle(document.documentElement)
  const read = (name: string) => styles.getPropertyValue(name).trim().replace(/\s+/g, ' ')
  return {
    ink: read('--app-ink-regular'),
    line: read('--app-line'),
    signal: read('--app-signal'),
    amber: read('--app-amber'),
    mono: read('--app-font-mono'),
  }
}

function hexWithAlpha(hex: string, alpha: number): string {
  const value = hex.replace('#', '')
  const full = value.length === 3 ? value.split('').map((c) => c + c).join('') : value
  const red = parseInt(full.slice(0, 2), 16)
  const green = parseInt(full.slice(2, 4), 16)
  const blue = parseInt(full.slice(4, 6), 16)
  return `rgba(${red}, ${green}, ${blue}, ${alpha})`
}

function hudLineSeries(
  name: string,
  data: number[],
  color: string,
): LineSeriesOption {
  return {
    name,
    type: 'line',
    // 数据点少时显示 symbol，避免只有一两个采样时像空图。
    showSymbol: data.length <= 30,
    symbolSize: 5,
    itemStyle: { color },
    lineStyle: {
      color,
      width: 2.5,
      shadowBlur: 8,
      shadowColor: color,
    },
    areaStyle: {
      color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
        { offset: 0, color: hexWithAlpha(color, 0.28) },
        { offset: 1, color: hexWithAlpha(color, 0) },
      ]),
    },
    data,
  }
}

function chartFrame(colors: ReturnType<typeof chartColors>, points: MetricPoint[]): EChartsOption {
  return {
    grid: { left: 48, right: 24, top: 30, bottom: 32 },
    tooltip: { trigger: 'axis' },
    textStyle: { color: colors.ink, fontFamily: colors.mono },
    xAxis: {
      type: 'category',
      data: points.map((p) => formatAxisTime(p.sampled_at)),
      axisLine: { lineStyle: { color: colors.line } },
      axisLabel: { color: colors.ink },
    },
  }
}

function renderCpuChart() {
  if (!cpuChartEl.value) return
  if (!cpuChart) {
    cpuChart = echarts.init(cpuChartEl.value)
  }
  const colors = chartColors()
  const points = metrics.value?.series.points ?? []
  cpuChart.setOption({
    ...chartFrame(colors, points),
    yAxis: {
      type: 'value',
      name: '%',
      axisLine: { lineStyle: { color: colors.line } },
      axisLabel: { color: colors.ink },
      splitLine: { lineStyle: { color: colors.line } },
    },
    series: [
      hudLineSeries(
        t('ops.cpu'),
        points.map((p) => Number(p.cpu_percent.toFixed(2))),
        colors.signal,
      ),
    ],
  })
}

function renderMemChart() {
  if (!memChartEl.value) return
  if (!memChart) {
    memChart = echarts.init(memChartEl.value)
  }
  const colors = chartColors()
  const points = metrics.value?.series.points ?? []
  memChart.setOption({
    ...chartFrame(colors, points),
    yAxis: {
      type: 'value',
      name: 'MiB',
      axisLine: { lineStyle: { color: colors.line } },
      axisLabel: { color: colors.ink },
      splitLine: { lineStyle: { color: colors.line } },
    },
    series: [
      hudLineSeries(
        t('ops.memory'),
        points.map((p) => Number((p.mem_bytes / 1024 / 1024).toFixed(2))),
        colors.amber,
      ),
    ],
  })
}

function renderChart() {
  renderCpuChart()
  renderMemChart()
}

/** 坐标轴标签用本地时区时分；跨天补日期。 */
function formatAxisTime(seconds: number): string {
  const date = new Date(seconds * 1000)
  const time = `${String(date.getHours()).padStart(2, '0')}:${String(date.getMinutes()).padStart(2, '0')}`
  const day = `${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`
  return range.value === '1d' || range.value === '3d' || range.value === '7d' ? `${day} ${time}` : time
}

function resizeChart() {
  cpuChart?.resize()
  memChart?.resize()
}

watch(range, () => {
  void load()
})

watch(
  () => theme.current,
  () => renderChart(),
)

onMounted(() => {
  void load()
  window.addEventListener('resize', resizeChart)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', resizeChart)
  cpuChart?.dispose()
  cpuChart = null
  memChart?.dispose()
  memChart = null
})
</script>

<template>
  <section class="ops-metrics app-panel">
    <header class="ops-metrics__head">
      <h2 class="ops-metrics__title">
        <span class="ops-metrics__mark-group" aria-hidden="true">
          <span class="ops-metrics__mark"></span>
          <span class="ops-metrics__pulse"></span>
        </span>
        {{ t('ops.metricsTitle') }}
      </h2>
      <div class="ops-metrics__ranges">
        <button
          v-for="item in ranges"
          :key="item"
          type="button"
          class="ops-metrics__range"
          :class="{ 'is-active': range === item }"
          @click="range = item"
        >
          {{ t(`ops.range.${item}`) }}
        </button>
      </div>
    </header>
    <p class="ops-metrics__subtitle">{{ t('ops.metricsDescription') }}</p>

    <p v-if="loadError" class="ops-metrics__error">{{ loadError }}</p>
    <p v-else-if="!hasPoints" class="ops-metrics__empty">{{ t('ops.noSamples') }}</p>

    <div class="ops-metrics__cards">
      <div class="ops-metrics__card ops-metrics__card--cpu">
        <span class="ops-metrics__label">{{ t('ops.cpu') }}</span>
        <span class="ops-metrics__value ops-metrics__value--signal">
          {{ current?.cpu_percent != null ? current.cpu_percent.toFixed(1) : '—' }}
          <small v-if="current?.cpu_percent != null">%</small>
        </span>
      </div>
      <div class="ops-metrics__card ops-metrics__card--memory">
        <span class="ops-metrics__label">{{ t('ops.memory') }}</span>
        <span class="ops-metrics__value ops-metrics__value--amber">
          {{ current ? formatMiB(current.mem_bytes) : '—' }}
        </span>
      </div>
      <div class="ops-metrics__card">
        <span class="ops-metrics__label">{{ t('ops.uptime') }}</span>
        <span class="ops-metrics__value">
          {{ metrics ? formatUptime(metrics.uptime_seconds) : '—' }}
        </span>
      </div>
      <div class="ops-metrics__card">
        <span class="ops-metrics__label">{{ t('ops.sampling') }}</span>
        <span class="ops-metrics__value">
          <small>{{ t('ops.samplingEvery', { seconds: metrics?.interval_seconds ?? 0 }) }}</small>
        </span>
      </div>
    </div>

    <div class="ops-metrics__charts">
      <div class="ops-metrics__chart-block">
        <span class="ops-metrics__label">{{ t('ops.cpu') }}</span>
        <div ref="cpuChartEl" class="ops-metrics__chart"></div>
      </div>
      <div class="ops-metrics__chart-block">
        <span class="ops-metrics__label">{{ t('ops.memory') }}</span>
        <div ref="memChartEl" class="ops-metrics__chart"></div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.ops-metrics {
  position: relative;
  overflow: hidden;
  margin-bottom: 18px;
}

.ops-metrics::before {
  content: '';
  position: absolute;
  inset: 0;
  background: linear-gradient(rgb(11 110 119 / 3%) 1px, transparent 1px);
  background-size: 100% 4px;
  opacity: 0.5;
  pointer-events: none;
}

.ops-metrics__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.ops-metrics__title {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0;
  color: var(--app-ink);
  font-size: 16px;
  font-weight: 650;
}

.ops-metrics__mark-group {
  display: flex;
  align-items: center;
  gap: 8px;
}

.ops-metrics__mark {
  width: 3px;
  height: 16px;
  border-radius: 2px;
  background: var(--app-signal);
}

.ops-metrics__pulse {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--app-signal);
  box-shadow: 0 0 6px var(--app-signal);
  animation: ops-metrics-pulse 2s ease-in-out infinite;
}

@keyframes ops-metrics-pulse {
  0%,
  100% {
    transform: scale(1);
    opacity: 1;
  }
  50% {
    transform: scale(1.5);
    opacity: 0.4;
  }
}

.ops-metrics__ranges {
  display: flex;
  gap: 4px;
}

.ops-metrics__range {
  position: relative;
  overflow: hidden;
  padding: 4px 10px;
  border: 1px solid var(--app-line);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface);
  color: var(--app-ink-muted);
  font-family: var(--app-font-mono);
  font-size: 12px;
  cursor: pointer;
}

.ops-metrics__range.is-active {
  border-color: var(--app-signal);
  background: var(--app-signal-soft);
  color: var(--app-signal);
  font-weight: 600;
}

.ops-metrics__range.is-active::before {
  content: '';
  position: absolute;
  top: 0;
  left: 0;
  width: 100%;
  height: 2px;
  background: var(--app-signal);
  opacity: 0.5;
}

.ops-metrics__subtitle {
  margin: 6px 0 0;
  color: var(--app-ink-muted);
  font-size: 13px;
}

.ops-metrics__error {
  margin: 10px 0 0;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.ops-metrics__empty {
  margin: 10px 0 0;
  color: var(--app-ink-muted);
  font-size: 13px;
}

.ops-metrics__cards {  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 10px;
  margin-top: 16px;
}

.ops-metrics__card {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 4px;
  overflow: hidden;
  padding: 10px 12px;
  border: 1px solid var(--app-line-soft);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
}

.ops-metrics__card::before,
.ops-metrics__card::after {
  content: '';
  position: absolute;
  width: 6px;
  height: 6px;
  opacity: 0.6;
}

.ops-metrics__card::before {
  top: 0;
  right: 0;
  border-top: 2px solid var(--app-signal);
  border-right: 2px solid var(--app-signal);
}

.ops-metrics__card::after {
  bottom: 0;
  left: 0;
  border-bottom: 2px solid var(--app-signal);
  border-left: 2px solid var(--app-signal);
}

.ops-metrics__value--signal {
  color: var(--app-signal);
  text-shadow: 0 0 8px color-mix(in srgb, var(--app-signal) 45%, transparent);
}

.ops-metrics__value--amber {
  color: var(--app-amber);
  text-shadow: 0 0 8px color-mix(in srgb, var(--app-amber) 45%, transparent);
}

.ops-metrics__label {
  color: var(--app-ink-muted);
  font-family: var(--app-font-mono);
  font-size: 11px;
  letter-spacing: 0.08em;
  text-transform: uppercase;
}

.ops-metrics__value {
  color: var(--app-ink);
  font-family: var(--app-font-mono);
  font-size: 18px;
  font-weight: 600;
}

.ops-metrics__value small {
  color: var(--app-ink-muted);
  font-size: 12px;
  font-weight: 400;
}

.ops-metrics__charts {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
  margin-top: 16px;
}

/* 子项 min-width:0，防止 echarts 固定宽度 canvas 把列撑出面板。 */
.ops-metrics__chart-block {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
}

.ops-metrics__chart {
  height: 280px;
}
</style>
