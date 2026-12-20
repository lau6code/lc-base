<script setup lang="ts">
import { Download, Refresh, Tickets } from '@element-plus/icons-vue'
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { downloadOpsLog, listOpsLogFiles, logStreamUrl } from '@/api/ops'
import { errorMessageFrom } from '@/api/errorMessages'
import type { LogFile, LogLine } from '@/types'
import { formatDateTime } from '@/utils/datetime'

const { t } = useI18n()

/** 界面保留行数上限，防止长时间开着弹窗耗尽内存。 */
const maxLines = 500

const dialogVisible = ref(false)
const lines = ref<LogLine[]>([])
const files = ref<LogFile[]>([])
const filesEnabled = ref(true)
const streamError = ref('')
const filesError = ref('')
const loadingFiles = ref(false)
const downloading = ref('')
const follow = ref(true)

let source: EventSource | null = null

const logBox = ref<HTMLDivElement>()

function connect() {
  source?.close()
  // 每次打开都从服务端缓冲重新拉取，不续传上次位置。
  lines.value = []
  source = new EventSource(logStreamUrl())
  source.addEventListener('line', (event) => {
    const line = JSON.parse((event as MessageEvent).data) as LogLine
    // 重连时服务端会重放旧行：序号不新于最后一行的丢弃。
    const last = lines.value[lines.value.length - 1]
    if (last && line.seq <= last.seq) return
    lines.value.push(line)
    if (lines.value.length > maxLines) {
      lines.value.splice(0, lines.value.length - maxLines)
    }
    if (follow.value) scrollToBottom()
  })
  source.addEventListener('missed', () => {
    // 服务端提示补不齐时告知用户，不假装日志连续。
    streamError.value = t('ops.logMissed')
  })
  source.onerror = () => {
    streamError.value = t('ops.logStreamBroken')
  }
}

function disconnect() {
  source?.close()
  source = null
}

function scrollToBottom() {
  const box = logBox.value
  if (box) box.scrollTop = box.scrollHeight
}

async function loadFiles() {
  loadingFiles.value = true
  filesError.value = ''
  try {
    const res = await listOpsLogFiles()
    files.value = res.files
    filesEnabled.value = res.enabled
  } catch (err) {
    filesError.value = errorMessageFrom(err)
    files.value = []
  } finally {
    loadingFiles.value = false
  }
}

async function download(file: LogFile) {
  downloading.value = file.name
  try {
    const { blob, headers } = await downloadOpsLog(file.name)
    const name = filenameFromDisposition(headers.get('Content-Disposition')) ?? file.name
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = name
    link.click()
    URL.revokeObjectURL(url)
  } catch (err) {
    filesError.value = errorMessageFrom(err)
  } finally {
    downloading.value = ''
  }
}

/** 取 Content-Disposition 文件名；取不到用调用方给的名字。 */
function filenameFromDisposition(header: string | null): string | null {
  if (!header) return null
  const utf8 = /filename\*=UTF-8''([^;]+)/i.exec(header)
  if (utf8) return decodeURIComponent(utf8[1])
  const plain = /filename="([^"]+)"/i.exec(header)
  return plain ? plain[1] : null
}

function clearLines() {
  lines.value = []
}

onMounted(() => {
  void loadFiles()
})

onBeforeUnmount(() => {
  disconnect()
})
</script>

<template>
  <section class="ops-logs app-panel">
    <header class="ops-logs__head">
      <h2 class="ops-logs__title">
        <span class="ops-logs__mark" aria-hidden="true"></span>
        {{ t('ops.logsTitle') }}
      </h2>
      <el-button type="primary" :icon="Tickets" @click="dialogVisible = true">
        {{ t('ops.logView') }}
      </el-button>
    </header>
    <p class="ops-logs__subtitle">{{ t('ops.logsDescription') }}</p>

    <h3 class="ops-logs__files-title">{{ t('ops.logFiles') }}</h3>
    <div class="ops-logs__files-actions">
      <el-button size="small" :icon="Refresh" :loading="loadingFiles" @click="loadFiles">
        {{ t('common.refresh') }}
      </el-button>
    </div>
    <p v-if="filesError" class="ops-logs__error">{{ filesError }}</p>
    <p v-if="!filesEnabled" class="ops-logs__subtitle">{{ t('ops.logFilesDisabled') }}</p>
    <p v-else-if="files.length === 0" class="ops-logs__subtitle">{{ t('ops.logNoFiles') }}</p>
    <ul v-else class="ops-logs__files">
      <li v-for="file in files" :key="file.name" class="ops-logs__file">
        <code class="app-mono ops-logs__file-name">{{ file.name }}</code>
        <span class="ops-logs__file-meta">
          {{ formatDateTime(file.modified_at) }} · {{ (file.size_bytes / 1024).toFixed(1) }} KB
        </span>
        <el-button
          size="small"
          :icon="Download"
          :loading="downloading === file.name"
          @click="download(file)"
        >
          {{ t('ops.logDownload') }}
        </el-button>
      </li>
    </ul>

    <el-dialog
      v-model="dialogVisible"
      :title="t('ops.logsTitle')"
      width="70%"
      :close-on-click-modal="false"
      @open="connect"
      @closed="disconnect"
    >
      <div class="ops-logs__dialog-actions">
        <el-switch v-model="follow" size="small" :active-text="t('ops.logFollow')" />
        <el-button size="small" :icon="Refresh" @click="clearLines">
          {{ t('ops.logClear') }}
        </el-button>
      </div>
      <p v-if="streamError" class="ops-logs__error">{{ streamError }}</p>
      <div ref="logBox" class="ops-logs__stream">
        <p v-if="lines.length === 0" class="ops-logs__empty">{{ t('ops.logEmpty') }}</p>
        <p v-for="line in lines" :key="line.seq" class="ops-logs__line">
          <span class="ops-logs__seq">#{{ line.seq }}</span>
          <span class="ops-logs__text">{{ line.text }}</span>
        </p>
      </div>
    </el-dialog>
  </section>
</template>

<style scoped>
.ops-logs {
  margin-bottom: 18px;
}

.ops-logs__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.ops-logs__title {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0;
  color: var(--app-ink);
  font-size: 16px;
  font-weight: 650;
}

.ops-logs__mark {
  width: 3px;
  height: 16px;
  border-radius: 2px;
  background: var(--app-signal);
}

.ops-logs__subtitle {
  margin: 6px 0 0;
  color: var(--app-ink-muted);
  font-size: 13px;
}

.ops-logs__error {
  margin: 10px 0 0;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.ops-logs__dialog-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 10px;
}

.ops-logs__stream {
  height: 420px;
  padding: 10px 12px;
  overflow: auto;
  border: 1px solid var(--app-line-soft);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
}

.ops-logs__empty {
  margin: 0;
  color: var(--app-ink-muted);
  font-size: 13px;
}

.ops-logs__line {
  margin: 0;
  font-family: var(--app-font-mono);
  font-size: 12.5px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-all;
}

.ops-logs__seq {
  margin-right: 8px;
  color: var(--app-ink-faint);
}

.ops-logs__files-title {
  margin: 20px 0 8px;
  font-size: 13px;
  font-weight: 600;
}

.ops-logs__files-actions {
  margin-bottom: 8px;
}

.ops-logs__files {
  margin: 0;
  padding: 0;
  list-style: none;
}

.ops-logs__file {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 6px 0;
  border-bottom: 1px solid var(--app-border-color-lighter, var(--el-border-color-lighter));
}

.ops-logs__file-name {
  flex: 1;
  color: var(--app-ink-regular);
}

.ops-logs__file-meta {
  color: var(--app-ink-muted);
  font-size: 12px;
}
</style>
