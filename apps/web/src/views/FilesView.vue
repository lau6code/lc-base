<script setup lang="ts">
/** 文件页：上传/列表/下载/删除 + 存储管理；删除权限后端也会 403 拦截。 */
import {
  ElButton,
  ElDialog,
  ElForm,
  ElFormItem,
  ElInput,
  ElMessage,
  ElMessageBox,
  ElOption,
  ElPagination,
  ElSelect,
  ElSwitch,
  ElTable,
  ElTableColumn,
  ElUpload,
  type FormInstance,
  type UploadFile,
} from 'element-plus'
import { Delete, Download, Refresh, Switch, Upload } from '@element-plus/icons-vue'
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import { ApiError } from '@/api/client'
import { errorMessageFrom } from '@/api/errorMessages'
import { deleteFile, downloadFile, listFiles, uploadFile } from '@/api/files'
import { migrateStorage, purgeOrphans, storageStatus, testStorageTarget } from '@/api/storage'
import DeleteConfirmDialog from '@/components/dialogs/DeleteConfirmDialog.vue'
import IconButton from '@/components/IconButton.vue'
import PageHeader from '@/components/layout/PageHeader.vue'
import { useAuthStore } from '@/stores/auth'
import type { FileItem, StorageMigrateFailureDetails } from '@/types'
import { formatDateTime } from '@/utils/datetime'

const { t } = useI18n()
const auth = useAuthStore()

const files = ref<FileItem[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const loading = ref(false)
const loadError = ref('')

const picked = ref<File | null>(null)
const uploading = ref(false)

const deleting = ref<FileItem | null>(null)
const deleteBusy = ref(false)

const status = ref<{ driver: string; local_root: string; file_count: number } | null>(null)
const statusError = ref('')
const migrating = ref(false)
const migrateVisible = ref(false)
const migrateFormRef = ref<FormInstance>()
const migrateSubmitting = ref(false)
const migrateForm = reactive({
  target: '',
  root: '',
  endpoint: '',
  region: '',
  bucket: '',
  accessKey: '',
  secretKey: '',
  pathStyle: false,
})
const purging = ref(false)

/** 迁移失败时后端原始诊断文本（原文展示）。 */
const migrateErrorDetail = ref('')
/** 迁移失败时的计数（本地化）；空串 = 当前无失败。 */
const migrateErrorCounts = ref('')

/** s3 连接测试状态（idle/testing/passed/failed）。 */
const migrateTestState = ref<'idle' | 'testing' | 'passed' | 'failed'>('idle')
const migrateTestError = ref('')

const DRIVERS = ['local', 'db', 's3'] as const

/** s3 必须先测通才允许迁移。 */
const canMigrate = computed(
  () => migrateForm.target !== 's3' || migrateTestState.value === 'passed',
)

const canDelete = (row: FileItem) => auth.isAdmin || row.created_by === auth.user?.id


function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const res = await listFiles(page.value, pageSize.value)
    files.value = res.items
    total.value = res.total
  } catch (err) {
    loadError.value = errorMessageFrom(err)
  } finally {
    loading.value = false
  }
}

async function loadStatus() {
  if (!auth.isAdmin) return
  statusError.value = ''
  try {
    status.value = await storageStatus()
  } catch (err) {
    statusError.value = errorMessageFrom(err)
  }
}

function onPick(file: UploadFile) {
  picked.value = file.raw ?? null
}

async function upload() {
  if (!picked.value) {
    ElMessage.error(t('files.noFileChosen'))
    return
  }
  uploading.value = true
  try {
    await uploadFile(picked.value)
    ElMessage.success(t('files.uploaded'))
    picked.value = null
    await load()
    await loadStatus()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    uploading.value = false
  }
}

async function download(row: FileItem) {
  try {
    await downloadFile(row.id)
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  }
}

async function confirmDelete() {
  if (!deleting.value) return
  deleteBusy.value = true
  try {
    await deleteFile(deleting.value.id)
    ElMessage.success(t('files.deleted'))
    deleting.value = null
    await load()
    await loadStatus()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    deleteBusy.value = false
  }
}

function openMigrate() {
  migrateForm.target = ''
  migrateForm.root = ''
  migrateForm.endpoint = ''
  migrateForm.region = ''
  migrateForm.bucket = ''
  migrateForm.accessKey = ''
  migrateForm.secretKey = ''
  migrateForm.pathStyle = true
  migrateTestState.value = 'idle'
  migrateTestError.value = ''
  migrateErrorDetail.value = ''
  migrateErrorCounts.value = ''
  migrateVisible.value = true
  migrateFormRef.value?.clearValidate()
}

// 选对象存储时默认路径风格，MinIO 等自建对象存储大多如此。
watch(
  () => migrateForm.target,
  (target) => {
    if (target === 's3') {
      migrateForm.pathStyle = true
    }
    // 默认根目录由服务端计算；用户已填则不覆盖。
    if (target === 'local' && !migrateForm.root.trim()) {
      migrateForm.root = status.value?.local_root ?? ''
    }
  },
)

// 参数一改，之前的连接测试结果作废。
watch(
  migrateForm,
  () => {
    migrateTestState.value = 'idle'
    migrateTestError.value = ''
  },
  { deep: true },
)

const migrateRules = computed(() => ({
  target: [{ required: true, message: t('storage.migrateTargetRequired'), trigger: 'change' }],
  root: [
    {
      validator: (_rule: unknown, value: string, callback: (error?: Error) => void) => {
        if (migrateForm.target === 'local' && !value.trim()) {
          callback(new Error(t('storage.localRootRequired')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
}))

function s3Target(): NonNullable<Parameters<typeof migrateStorage>[0]['s3']> {
  return {
    endpoint: migrateForm.endpoint,
    region: migrateForm.region,
    bucket: migrateForm.bucket,
    access_key: migrateForm.accessKey,
    secret_key: migrateForm.secretKey,
    path_style: migrateForm.pathStyle,
  }
}

async function testMigrateTarget() {
  migrateTestState.value = 'testing'
  migrateTestError.value = ''
  try {
    await testStorageTarget({ target_driver: 's3', s3: s3Target() })
    migrateTestState.value = 'passed'
    ElMessage.success(t('storage.testPassed'))
  } catch (err) {
    migrateTestState.value = 'failed'
    migrateTestError.value = errorMessageFrom(err)
    ElMessage.error(migrateTestError.value)
  }
}

/** 把后端迁移计数转成本地化文案；拿不到计数要说明，不能静默不显示。 */
function storageFailureCounts(details: unknown): string {
  if (typeof details !== 'object' || details === null) {
    return t('storage.migrateFailedNoCounts')
  }
  const counts = details as StorageMigrateFailureDetails
  const hasMigrated = typeof counts.migrated === 'number'
  const hasFailed = typeof counts.failed === 'number'
  if (!hasMigrated && !hasFailed) {
    return t('storage.migrateFailedNoCounts')
  }
  const migrated = hasMigrated ? counts.migrated : 0
  const failed = hasFailed ? counts.failed : 0
  if (typeof counts.bytes !== 'number') {
    return t('storage.migrateFailedCountsNoBytes', { migrated, failed })
  }
  return t('storage.migrateFailedCounts', {
    migrated,
    failed,
    bytes: formatSize(counts.bytes),
  })
}

async function submitMigrate() {
  if (!migrateFormRef.value) return
  const valid = await migrateFormRef.value.validate().catch(() => false)
  if (!valid) return

  if (!canMigrate.value) {
    ElMessage.error(t('storage.testRequired'))
    return
  }

  if (status.value && migrateForm.target === status.value.driver) {
    // 目标与当前后端相同会回 400，先拦下。
    ElMessage.error(t('storage.targetRequired'))
    return
  }

  try {
    await ElMessageBox.confirm(t('storage.migrateConfirm'), t('storage.migrateTitle'), {
      type: 'warning',
      confirmButtonText: t('common.ok'),
      cancelButtonText: t('common.cancel'),
      closeOnClickModal: false,
    })
  } catch {
    return
  }

  migrateSubmitting.value = true
  try {
    const payload: Parameters<typeof migrateStorage>[0] = { target_driver: migrateForm.target }
    if (migrateForm.target === 'local') {
      payload.local = { root: migrateForm.root }
    } else if (migrateForm.target === 's3') {
      payload.s3 = s3Target()
    }
    const res = await migrateStorage(payload)
    if (!res.switched) {
      // switched=false：后端未切换，旧后端仍在生效。
      ElMessage.warning(t('storage.migrateNotSwitched'))
    } else {
      ElMessage.success(t('storage.migrateDone', { count: res.migrated, bytes: res.bytes }))
    }
    migrateVisible.value = false
    await loadStatus()
    await load()
  } catch (err) {
    // 后端中文原文只作诊断展示，不塞进本地化模板，避免英文界面漏中文。
    if (err instanceof ApiError && err.code === 'storage_migrate_failed') {
      ElMessage.error(errorMessageFrom(err))
      migrateErrorDetail.value = err.message
      migrateErrorCounts.value = storageFailureCounts(err.details)
    } else {
      ElMessage.error(errorMessageFrom(err))
    }
  } finally {
    migrateSubmitting.value = false
  }
}

async function runPurge() {
  try {
    await ElMessageBox.confirm(t('storage.purgeMessage'), t('storage.purgeTitle'), {
      type: 'warning',
      confirmButtonText: t('common.ok'),
      cancelButtonText: t('common.cancel'),
      closeOnClickModal: false,
    })
  } catch {
    return
  }

  purging.value = true
  try {
    const res = await purgeOrphans()
    ElMessage.success(
      t('storage.purgeDone', { scanned: res.scanned, deleted: res.deleted, skipped: res.skipped }),
    )
    await loadStatus()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    purging.value = false
  }
}

onMounted(async () => {
  await Promise.all([load(), loadStatus()])
})
</script>

<template>
  <div class="files-view">
    <PageHeader :title="t('route.files')" :description="t('files.subtitle')">
      <IconButton :label="t('common.refresh')" :icon="Refresh" size="small" @click="load" />
    </PageHeader>

    <div class="files-view__upload">
      <ElUpload :auto-upload="false" :show-file-list="false" :on-change="onPick">
        <IconButton :label="t('files.chooseFile')" :icon="Upload" size="small" />
      </ElUpload>
      <span class="files-view__picked">
        {{ picked ? picked.name : t('files.noFileChosen') }}
      </span>
      <ElButton type="primary" :icon="Upload" :loading="uploading" @click="upload">
        {{ uploading ? t('files.uploading') : t('files.upload') }}
      </ElButton>
      <span class="files-view__total">{{ t('files.total', { count: total }) }}</span>
    </div>

    <p v-if="loadError" class="files-view__error">{{ loadError }}</p>

    <ElTable :data="files" v-loading="loading" border>
      <ElTableColumn prop="filename" :label="t('files.filename')" min-width="200" />
      <ElTableColumn prop="content_type" :label="t('files.contentType')" min-width="160" />
      <ElTableColumn :label="t('files.size')" width="110">
        <template #default="{ row }">{{ formatSize(row.size_bytes) }}</template>
      </ElTableColumn>
      <ElTableColumn prop="backend" :label="t('files.backend')" width="110" />
      <ElTableColumn prop="created_by_name" :label="t('files.createdBy')" width="110" show-overflow-tooltip />
      <ElTableColumn :label="t('files.createdAt')" width="180">
        <template #default="{ row }">{{ formatDateTime(row.created_at) }}</template>
      </ElTableColumn>
      <ElTableColumn prop="updated_by_name" :label="t('files.updatedBy')" width="110" show-overflow-tooltip />
      <ElTableColumn :label="t('files.updatedAt')" width="180">
        <template #default="{ row }">{{ formatDateTime(row.updated_at) }}</template>
      </ElTableColumn>
      <ElTableColumn :label="t('common.actions')" width="120" fixed="right">
        <template #default="{ row }">
          <IconButton
            :label="t('files.download')"
            :icon="Download"
            size="small"
            @click="download(row as FileItem)"
          />
          <IconButton
            v-if="canDelete(row as FileItem)"
            :label="t('common.delete')"
            :icon="Delete"
            size="small"
            type="danger"
            @click="deleting = row as FileItem"
          />
        </template>
      </ElTableColumn>
      <template #empty>{{ t('files.empty') }}</template>
    </ElTable>

    <ElPagination
      v-model:current-page="page"
      v-model:page-size="pageSize"
      class="files-view__pager"
      layout="prev, pager, next, sizes, total"
      :page-sizes="[10, 20, 50, 100]"
      :total="total"
      @current-change="load"
      @size-change="load"
    />

    <!-- 存储管理仅管理员可见（后端也 403 拦）。 -->
    <section v-if="auth.isAdmin" class="files-view__storage app-panel">
      <h2 class="files-view__storage-title">
        <span class="files-view__storage-mark" aria-hidden="true"></span>
        {{ t('storage.title') }}
      </h2>
      <p class="files-view__storage-desc">{{ t('storage.description') }}</p>

      <p v-if="statusError" class="files-view__error">{{ statusError }}</p>

      <dl v-if="status" class="files-view__status">
        <dt>{{ t('storage.driver') }}</dt>
        <dd>{{ status.driver }}</dd>
        <dt>{{ t('storage.fileCount') }}</dt>
        <dd>{{ status.file_count }}</dd>
      </dl>

      <div class="files-view__storage-actions">
        <IconButton
          :label="t('storage.migrate')"
          :icon="Switch"
          size="small"
          :loading="migrating"
          @click="openMigrate"
        />
        <IconButton
          :label="t('storage.purge')"
          :icon="Delete"
          size="small"
          type="warning"
          :loading="purging"
          @click="runPurge"
        />
      </div>
    </section>

    <ElDialog v-model="migrateVisible" :title="t('storage.migrateTitle')" width="520px" :close-on-click-modal="false">
      <ElForm
        ref="migrateFormRef"
        :model="migrateForm"
        :rules="migrateRules"
        label-width="110px"
        :validate-on-rule-change="false"
        @submit.prevent="submitMigrate"
      >
        <ElFormItem :label="t('storage.migrateTarget')" prop="target">
          <ElSelect v-model="migrateForm.target" class="files-view__field">
            <ElOption v-for="driver in DRIVERS" :key="driver" :label="driver" :value="driver" />
          </ElSelect>
        </ElFormItem>
        <template v-if="migrateForm.target === 'local'">
          <ElFormItem :label="t('storage.localRoot')" prop="root">
            <ElInput v-model="migrateForm.root" />
          </ElFormItem>
        </template>
        <template v-else-if="migrateForm.target === 's3'">
          <ElFormItem :label="t('storage.endpoint')">
            <ElInput v-model="migrateForm.endpoint" />
          </ElFormItem>
          <ElFormItem :label="t('storage.region')">
            <ElInput v-model="migrateForm.region" />
          </ElFormItem>
          <ElFormItem :label="t('storage.bucket')">
            <ElInput v-model="migrateForm.bucket" />
          </ElFormItem>
          <ElFormItem :label="t('storage.accessKey')">
            <ElInput v-model="migrateForm.accessKey" />
          </ElFormItem>
          <ElFormItem :label="t('storage.secretKey')">
            <ElInput v-model="migrateForm.secretKey" type="password" show-password />
          </ElFormItem>
          <ElFormItem :label="t('storage.pathStyle')">
            <ElSwitch v-model="migrateForm.pathStyle" />
          </ElFormItem>
          <div class="files-view__test-row">
            <ElButton :loading="migrateTestState === 'testing'" @click="testMigrateTarget">
              {{ t('storage.testConnection') }}
            </ElButton>
            <span v-if="migrateTestState === 'passed'" class="files-view__test-pass">
              {{ t('storage.testPassed') }}
            </span>
          </div>
        </template>
      </ElForm>
      <p v-if="migrateForm.target === 's3' && !canMigrate" class="files-view__test-hint">
        {{ migrateTestError || t('storage.testRequired') }}
      </p>
      <div v-if="migrateErrorCounts" class="files-view__migrate-error">
        <p class="files-view__migrate-error-counts">{{ migrateErrorCounts }}</p>
        <p v-if="migrateErrorDetail" class="files-view__migrate-error-detail app-mono">
          {{ migrateErrorDetail }}
        </p>
      </div>
      <template #footer>
        <ElButton :disabled="migrateSubmitting" @click="migrateVisible = false">
          {{ t('common.cancel') }}
        </ElButton>
        <ElButton type="primary" :loading="migrateSubmitting" :disabled="!canMigrate" @click="submitMigrate">
          {{ t('common.confirm') }}
        </ElButton>
      </template>
    </ElDialog>

    <DeleteConfirmDialog
      :model-value="deleting !== null"
      :title="t('files.deleteTitle')"
      :message="t('files.deleteMessage')"
      :loading="deleteBusy"
      @update:model-value="(value: boolean) => { if (!value) deleting = null }"
      @confirm="confirmDelete"
    />
  </div>
</template>

<style scoped>
.files-view__upload {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 12px;
  padding: 10px 12px;
  border: 1px solid var(--app-line-soft);
  border-radius: var(--app-radius);
  background: var(--app-surface);
  box-shadow: var(--app-shadow-sm);
}

.files-view__picked {
  color: var(--app-ink-muted);
  font-size: 13px;
}

.files-view__total {
  margin-left: auto;
  color: var(--app-ink-muted);
  font-size: 13px;
}

.files-view__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.files-view__pager {
  margin-top: 12px;
  justify-content: flex-end;
}

.files-view__storage {
  margin-top: 32px;
  padding-top: 16px;
  border-top: 1px solid var(--app-line-soft);
}

.files-view__storage-title {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0 0 4px;
  color: var(--app-ink);
  font-size: 16px;
  font-weight: 650;
  letter-spacing: -0.01em;
}

.files-view__storage-mark {
  width: 3px;
  height: 16px;
  border-radius: 2px;
  background: var(--app-signal);
}

.files-view__storage-desc {
  margin: 0 0 12px;
  color: var(--app-ink-muted);
  font-size: 13px;
}

.files-view__status {
  display: grid;
  grid-template-columns: max-content 1fr;
  gap: 4px 16px;
  margin: 0 0 12px;
  font-size: 13px;
}

.files-view__status dt {
  color: var(--el-text-color-secondary);
}

.files-view__status dd {
  margin: 0;
}

.files-view__storage-actions {
  display: flex;
  gap: 8px;
}

.files-view__field {
  width: 100%;
}

.files-view__test-row {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 18px;
}

.files-view__test-pass {
  margin-left: 12px;
  color: var(--el-color-success);
  font-size: 13px;
}

.files-view__test-hint {
  margin: 0 0 8px;
  color: var(--el-color-warning);
  font-size: 13px;
}

.files-view__migrate-error {
  margin: 0 0 8px;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
}

.files-view__migrate-error-counts {
  margin: 0;
  color: var(--el-color-error);
  font-size: 13px;
}

.files-view__migrate-error-detail {
  margin: 6px 0 0;
  color: var(--app-ink-muted);
  font-size: 12px;
  word-break: break-word;
}
</style>
