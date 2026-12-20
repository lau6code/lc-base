<script setup lang="ts">
/** 备份配置调整页：只写备份配置，五段配置字段与初始化向导一致；每个目标整组提交。 */
import { ElAlert, ElButton, ElForm, ElFormItem, ElMessage, ElMessageBox, ElOption, ElSelect } from 'element-plus'
import { Key } from '@element-plus/icons-vue'
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import { listConfigBackups } from '@/api/config'
import { ApiError } from '@/api/client'
import {
  cacheSectionWire,
  credentialSections,
  databaseSectionWire,
  ldapSectionWire,
  listCredentialTargets,
  mailSectionWire,
  migrateCredentialData,
  storageSectionWire,
  testCredentialSection,
  writeCredentialSection,
  type CredentialTarget,
  type CredentialTargetKind,
  type DatabaseMigrationResult,
  type StorageMigrationResult,
} from '@/api/credentials'
import { errorMessageFrom } from '@/api/errorMessages'
import PageHeader from '@/components/layout/PageHeader.vue'
import ResultFacts from '@/components/keytools/ResultFacts.vue'
import CacheSectionForm from '@/components/settings/CacheSectionForm.vue'
import DatabaseSectionForm from '@/components/settings/DatabaseSectionForm.vue'
import LdapSectionForm from '@/components/settings/LdapSectionForm.vue'
import MailSectionForm from '@/components/settings/MailSectionForm.vue'
import StorageSectionForm from '@/components/settings/StorageSectionForm.vue'
import type { SetupCache, SetupDatabase, SetupStorage, TargetTableCount } from '@/types'
import type { SetupLdapForm, SetupMailForm } from '@/composables/useSetupWizard'

interface SummaryLine {
  label: string
  value: string
}

const { t, locale } = useI18n()

const targets = ref<CredentialTarget[]>([])
const backups = ref<string[]>([])
const loadError = ref('')
const loading = ref(false)

const selectedBackup = ref('')
const selectedKind = ref<CredentialTargetKind>('database')

const databaseForm = reactive<SetupDatabase>({
  driver: 'sqlite',
  sqlite_path: '',
  host: '',
  port: '',
  username: '',
  password: '',
  name: '',
  schema: '',
  ssl_mode: '',
  table_prefix: '',
})
const cacheForm = reactive<SetupCache>({
  driver: 'local',
  local: { max_entries: null },
  redis: { host: '', port: '6379', password: '', prefix: '', db: null },
})
const storageForm = reactive<SetupStorage>({
  driver: 'local',
  local: { root: '' },
  s3: { endpoint: '', region: '', bucket: '', path_style: true, access_key: '', secret_key: '' },
})
const ldapForm = reactive<SetupLdapForm>({
  enabled: false,
  url: '',
  dc: '',
  user_segment: '',
  start_tls: false,
  allow_create: true,
  timeout_sec: 5,
  test_username: '',
  test_password: '',
})
const mailForm = reactive<SetupMailForm>({
  enabled: true,
  smtp_host: '',
  smtp_port: '587',
  smtp_username: '',
  smtp_password: '',
  smtp_security: 'starttls',
  from_address: '',
  test_recipient: '',
})

const databaseFormRef = ref<InstanceType<typeof DatabaseSectionForm>>()
const cacheFormRef = ref<InstanceType<typeof CacheSectionForm>>()
const storageFormRef = ref<InstanceType<typeof StorageSectionForm>>()
const ldapFormRef = ref<InstanceType<typeof LdapSectionForm>>()
const mailFormRef = ref<InstanceType<typeof MailSectionForm>>()

const submitError = ref('')
/** 后端原始诊断文本。 */
const submitDetail = ref('')
const working = ref(false)
const testing = ref(false)
/** 测试通过后才允许写入。 */
const testPassed = ref(false)
const writtenSummary = ref<SummaryLine[]>([])
const migrating = ref(false)
const migrationSummary = ref<SummaryLine[]>([])
/** 目标库已有数据的各表行数；空数组 = 没拿到诊断数据。 */
const targetTables = ref<TargetTableCount[]>([])
/** 目标库不空但没拿到各表行数，界面要说明，不能当作没有数据。 */
const targetCountsMissing = ref(false)
/** 设置表里已有值的键（表优先，文件改动不生效）。 */
const warnings = ref<string[]>([])
const writtenBackup = ref('')

const selectedTarget = computed(
  () => targets.value.find((item) => item.kind === selectedKind.value) ?? null,
)

const canMigrateData = computed(
  () => selectedKind.value === 'database' || selectedKind.value === 'storage',
)

const backupOptions = computed(() =>
  backups.value.map((path) => ({ path, label: path.split('/').pop() ?? path })),
)

const targetTableLines = computed<SummaryLine[]>(() =>
  targetTables.value.map((count) => ({ label: count.table, value: String(count.rows) })),
)

function targetLabel(kind: CredentialTargetKind): string {
  switch (kind) {
    case 'database':
      return t('keyTools.targetDatabase')
    case 'cache':
      return t('keyTools.targetCache')
    case 'storage':
      return t('keyTools.targetStorage')
    case 'ldap':
      return t('keyTools.targetLDAP')
    default:
      return t('keyTools.targetMail')
  }
}

async function validateCurrent(): Promise<boolean> {
  switch (selectedKind.value) {
    case 'database':
      return (await databaseFormRef.value?.validate()) ?? true
    case 'cache':
      return (await cacheFormRef.value?.validate()) ?? true
    case 'storage':
      return (await storageFormRef.value?.validate()) ?? true
    case 'ldap':
      return (await ldapFormRef.value?.validate()) ?? true
    default:
      return (await mailFormRef.value?.validate()) ?? true
  }
}

/** 当前段请求体；口令在这里换成加密信封。 */
async function currentWire() {
  const bindLabel = selectedTarget.value?.bind_label ?? ''
  switch (selectedKind.value) {
    case 'database':
      return databaseSectionWire(bindLabel, databaseForm)
    case 'cache':
      return cacheSectionWire(bindLabel, cacheForm)
    case 'storage':
      return storageSectionWire(bindLabel, storageForm)
    case 'ldap':
      return ldapSectionWire(bindLabel, ldapForm)
    default:
      return mailSectionWire(bindLabel, mailForm)
  }
}

/** 邮件段实测要真发一封测试邮件，收件地址只用于这次探测。 */
function recipient(): string {
  return selectedKind.value === 'mail' ? mailForm.test_recipient.trim() : ''
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const [targetRes, backupRes] = await Promise.all([
      listCredentialTargets(),
      listConfigBackups(),
    ])
    targets.value = targetRes.targets
    backups.value = backupRes.backups
    if (targetRes.targets.length > 0) {
      selectedKind.value = targetRes.targets[0].kind
    }
    if (backupRes.backups.length > 0) {
      selectedBackup.value = backupRes.backups[0]
    }
  } catch (err) {
    loadError.value = errorMessageFrom(err)
  } finally {
    loading.value = false
  }
}

/** 读备份现值填表单；口令不回显，留空沿用备份现值。 */
async function loadSections() {
  if (!selectedBackup.value) return
  loadError.value = ''
  try {
    const { sections } = await credentialSections(selectedBackup.value)
    databaseForm.driver = sections.database.driver
    databaseForm.sqlite_path = sections.database.sqlite_path
    databaseForm.host = sections.database.host
    databaseForm.port = sections.database.port
    databaseForm.username = sections.database.username
    databaseForm.name = sections.database.name
    databaseForm.schema = sections.database.schema
    databaseForm.ssl_mode = sections.database.ssl_mode
    databaseForm.table_prefix = sections.database.table_prefix
    databaseForm.password = ''

    cacheForm.driver = sections.cache.driver
    cacheForm.local.max_entries = sections.cache.local.max_entries
    cacheForm.redis.host = sections.cache.redis.host
    cacheForm.redis.port = sections.cache.redis.port
    cacheForm.redis.prefix = sections.cache.redis.prefix
    cacheForm.redis.db = sections.cache.redis.db
    cacheForm.redis.password = ''

    storageForm.driver = sections.storage.driver
    storageForm.local.root = sections.storage.local.root
    storageForm.s3.endpoint = sections.storage.s3.endpoint
    storageForm.s3.region = sections.storage.s3.region
    storageForm.s3.bucket = sections.storage.s3.bucket
    storageForm.s3.path_style = sections.storage.s3.path_style
    storageForm.s3.access_key = ''
    storageForm.s3.secret_key = ''

    ldapForm.enabled = sections.ldap.enabled
    ldapForm.url = sections.ldap.url
    ldapForm.dc = sections.ldap.dc
    ldapForm.user_segment = sections.ldap.user_segment
    ldapForm.start_tls = sections.ldap.start_tls
    ldapForm.allow_create = sections.ldap.allow_create
    ldapForm.timeout_sec = sections.ldap.timeout_sec ?? 5
    ldapForm.test_username = ''
    ldapForm.test_password = ''

    mailForm.enabled = true
    mailForm.smtp_host = sections.mail.smtp_host
    mailForm.smtp_port = sections.mail.smtp_port
    mailForm.smtp_username = sections.mail.smtp_username
    mailForm.smtp_security = sections.mail.smtp_security
    mailForm.from_address = sections.mail.from_address
    mailForm.smtp_password = ''
    mailForm.test_recipient = ''
  } catch (err) {
    loadError.value = errorMessageFrom(err)
  }
}

function errorDetail(err: unknown): string {
  return err instanceof ApiError ? err.detail : ''
}

/** 从 details 取目标库各表行数；没给或形状不对返回空数组，界面据此说明没拿到行数。 */
function targetTableCounts(err: unknown): TargetTableCount[] {
  if (!(err instanceof ApiError) || !Array.isArray(err.details)) return []
  return err.details
    .filter(
      (item) =>
        typeof item === 'object' &&
        item !== null &&
        typeof (item as { table?: unknown }).table === 'string' &&
        typeof (item as { rows?: unknown }).rows === 'number',
    )
    .map((item) => ({
      table: (item as { table: string }).table,
      rows: (item as { rows: number }).rows,
    }))
}

function describeTables(counts: TargetTableCount[]): string {
  const separator = locale.value.startsWith('zh') ? '、' : ', '
  return counts
    .map((count) => t('keyTools.tableRows', { table: count.table, rows: count.rows }))
    .join(separator)
}

/**
 * 测试连接：按「备份现值 + 表单新参数」实测，不写回备份。
 */
async function testConnection() {
  submitError.value = ''
  submitDetail.value = ''
  if (!selectedBackup.value) {
    submitError.value = t('keyTools.noBackup')
    return
  }
  if (!(await validateCurrent())) return
  testing.value = true
  testPassed.value = false
  try {
    await testCredentialSection(
      selectedBackup.value,
      selectedKind.value,
      await currentWire(),
      recipient(),
    )
    testPassed.value = true
    ElMessage.success(t('keyTools.testOk'))
  } catch (err) {
    submitError.value = errorMessageFrom(err)
    submitDetail.value = errorDetail(err)
  } finally {
    testing.value = false
  }
}

async function submit() {
  submitError.value = ''
  submitDetail.value = ''
  writtenSummary.value = []
  warnings.value = []
  writtenBackup.value = ''
  if (!testPassed.value) {
    submitError.value = t('keyTools.testFirst')
    return
  }
  if (!selectedBackup.value) {
    submitError.value = t('keyTools.noBackup')
    return
  }
  if (!(await validateCurrent())) return
  working.value = true
  try {
    const res = await writeCredentialSection(
      selectedBackup.value,
      selectedKind.value,
      await currentWire(),
      recipient(),
    )
    writtenBackup.value = res.backup
    writtenSummary.value = summaryLines()
    warnings.value = res.warnings ?? []
    testPassed.value = false
    ElMessage.success(t('keyTools.written'))
  } catch (err) {
    submitError.value = errorMessageFrom(err)
    submitDetail.value = errorDetail(err)
  } finally {
    working.value = false
  }
}

/** 每次请求都重新签封信封：nonce 一次性，复用会被服务端按重放拒绝。 */
async function migrateOnce(
  kind: 'database' | 'storage',
  force: boolean,
): Promise<DatabaseMigrationResult | StorageMigrationResult> {
  return migrateCredentialData(selectedBackup.value, kind, await currentWire(), force)
}

/** 把真实数据搬到备份配置指向的新目标（生效实例不动）；目标库非空时先回目标库不空，确认后带 force 同步。 */
async function migrateData() {
  submitError.value = ''
  submitDetail.value = ''
  migrationSummary.value = []
  if (!testPassed.value) {
    submitError.value = t('keyTools.testFirst')
    return
  }
  if (!selectedBackup.value) {
    submitError.value = t('keyTools.noBackup')
    return
  }
  if (!canMigrateData.value) return
  const kind = selectedKind.value
  if (kind !== 'database' && kind !== 'storage') return
  if (!(await validateCurrent())) return
  migrating.value = true
  try {
    try {
      migrationSummary.value = migrationLines(await migrateOnce(kind, false))
    } catch (err) {
      if (!(err instanceof ApiError) || err.code !== 'target_not_empty') throw err
      // 目标库已有数据时列出各表行数，让管理员知道要抹掉多少。
      const counts = targetTableCounts(err)
      targetTables.value = counts
      targetCountsMissing.value = counts.length === 0
      if (!(await confirmOverwrite(counts))) return
      migrationSummary.value = migrationLines(await migrateOnce(kind, true))
    }
    ElMessage.success(t('keyTools.migrateOk'))
  } catch (err) {
    submitError.value = errorMessageFrom(err)
    submitDetail.value = errorDetail(err)
  } finally {
    migrating.value = false
  }
}

/** 目标库已有数据时的确认：删表重建不可逆。 */
async function confirmOverwrite(counts: TargetTableCount[]): Promise<boolean> {
  const text =
    counts.length > 0
      ? t('keyTools.migrateConfirmWithCounts', { tables: describeTables(counts) })
      : t('keyTools.migrateConfirmNoCounts')
  try {
    await ElMessageBox.confirm(text, t('keyTools.migrateConfirmTitle'), {
      type: 'warning',
      confirmButtonText: t('common.confirm'),
      cancelButtonText: t('common.cancel'),
      closeOnClickModal: false,
    })
    return true
  } catch {
    // 取消就是取消，不是错误。
    return false
  }
}

function migrationLines(
  result: DatabaseMigrationResult | StorageMigrationResult,
): SummaryLine[] {
  if ('total_rows' in result) {
    const lines: SummaryLine[] = [
      { label: t('keyTools.migrateTarget'), value: result.target },
      { label: t('keyTools.migrateRows'), value: String(result.total_rows) },
    ]
    if (result.dropped_tables > 0) {
      lines.push({ label: t('keyTools.migrateDropped'), value: String(result.dropped_tables) })
    }
    for (const row of result.tables) {
      if (row.rows > 0) {
        lines.push({ label: row.table, value: String(row.rows) })
      }
    }
    return lines
  }
  return [
    { label: t('keyTools.migrateTarget'), value: result.driver },
    { label: t('keyTools.migrateObjects'), value: String(result.copied) },
    { label: t('keyTools.migrateBytes'), value: String(result.bytes) },
  ]
}

function summaryLines(): SummaryLine[] {
  switch (selectedKind.value) {
    case 'database': {
      const lines = [{ label: t('setup.database.driver'), value: databaseForm.driver }]
      if (databaseForm.driver === 'sqlite') {
        lines.push({ label: t('setup.database.sqlitePath'), value: databaseForm.sqlite_path })
        return lines
      }
      lines.push({ label: t('setup.database.host'), value: databaseForm.host })
      lines.push({ label: t('setup.database.username'), value: databaseForm.username })
      return lines
    }
    case 'cache': {
      const lines = [{ label: t('setup.cache.driver'), value: cacheForm.driver }]
      if (cacheForm.driver === 'redis') {
        lines.push({ label: t('setup.cache.host'), value: cacheForm.redis.host })
        lines.push({ label: t('setup.cache.port'), value: cacheForm.redis.port })
        return lines
      }
      lines.push({
        label: t('setup.cache.maxEntries'),
        value: String(cacheForm.local.max_entries ?? ''),
      })
      return lines
    }
    case 'storage': {
      const lines = [{ label: t('setup.storage.driver'), value: storageForm.driver }]
      if (storageForm.driver === 'local') {
        lines.push({ label: t('setup.storage.root'), value: storageForm.local.root })
      } else if (storageForm.driver === 's3') {
        lines.push({ label: t('setup.storage.bucket'), value: storageForm.s3.bucket })
      }
      return lines
    }
    case 'ldap':
      return [
        {
          label: t('setup.ldap.enabled'),
          value: ldapForm.enabled ? t('keyTools.on') : t('keyTools.off'),
        },
        { label: t('setup.ldap.url'), value: ldapForm.url },
        { label: t('setup.ldap.dc'), value: ldapForm.dc },
      ]
    default:
      return [
        { label: t('setup.mail.host'), value: mailForm.smtp_host },
        { label: t('setup.mail.port'), value: mailForm.smtp_port },
        { label: t('setup.mail.fromAddress'), value: mailForm.from_address },
      ]
  }
}

// 改目标 / 备份 / 任一表单字段后，先前的测试结果作废，必须重测。
watch(
  [selectedKind, selectedBackup, databaseForm, cacheForm, storageForm, ldapForm, mailForm],
  () => {
    testPassed.value = false
  },
  { deep: true },
)

// 换备份文件要重新读当前值。
watch(selectedBackup, loadSections)

onMounted(async () => {
  await load()
  await loadSections()
})
</script>

<template>
  <div class="key-tools-view">
    <PageHeader :title="t('route.keyTools')" :description="t('keyTools.subtitle')" />

    <ElAlert
      v-if="loadError"
      class="key-tools-view__alert"
      type="error"
      :title="loadError"
      :closable="false"
      show-icon
    />

    <section class="key-tools-view__panel app-panel">
      <header class="key-tools-view__panel-head">
        <h2 class="key-tools-view__panel-title">
          <span class="key-tools-view__mark" aria-hidden="true"></span>
          {{ t('keyTools.sectionTarget') }}
        </h2>
      </header>

      <ElForm label-position="top" class="key-tools-view__pickers">
        <ElFormItem :label="t('keyTools.target')">
          <ElSelect v-model="selectedKind" v-loading="loading">
            <ElOption
              v-for="target in targets"
              :key="target.kind"
              :value="target.kind"
              :label="targetLabel(target.kind)"
            />
          </ElSelect>
        </ElFormItem>
        <ElFormItem :label="t('keyTools.backup')">
          <ElSelect v-model="selectedBackup" v-loading="loading">
            <ElOption
              v-for="option in backupOptions"
              :key="option.path"
              :value="option.path"
              :label="option.label"
            />
          </ElSelect>
        </ElFormItem>
      </ElForm>

      <p v-if="selectedBackup" class="key-tools-view__path app-mono">{{ selectedBackup }}</p>

      <ElAlert
        v-if="!loading && backups.length === 0"
        class="key-tools-view__inline-alert"
        type="info"
        :title="t('keyTools.noBackups')"
        :closable="false"
        show-icon
      />
    </section>

    <section class="key-tools-view__panel app-panel">
      <header class="key-tools-view__panel-head">
        <h2 class="key-tools-view__panel-title">
          <span class="key-tools-view__mark" aria-hidden="true"></span>
          {{ t('keyTools.sectionConn') }}
        </h2>
        <span class="key-tools-view__chip app-mono">{{ targetLabel(selectedKind) }}</span>
      </header>

      <div class="key-tools-view__section">
        <DatabaseSectionForm
          v-if="selectedKind === 'database'"
          ref="databaseFormRef"
          v-model="databaseForm"
        />
        <CacheSectionForm
          v-else-if="selectedKind === 'cache'"
          ref="cacheFormRef"
          v-model="cacheForm"
        />
        <StorageSectionForm
          v-else-if="selectedKind === 'storage'"
          ref="storageFormRef"
          v-model="storageForm"
        />
        <LdapSectionForm
          v-else-if="selectedKind === 'ldap'"
          ref="ldapFormRef"
          v-model="ldapForm"
        />
        <MailSectionForm
          v-else
          ref="mailFormRef"
          v-model="mailForm"
          :show-enabled="false"
        />
      </div>

      <p class="key-tools-view__secret">{{ t('keyTools.secretHint') }}</p>
    </section>

    <ElAlert
      v-if="submitError"
      class="key-tools-view__alert"
      type="error"
      :title="submitError"
      :closable="false"
      show-icon
    />
    <p v-if="submitDetail" class="key-tools-view__detail app-mono">{{ submitDetail }}</p>

    <section v-if="targetTables.length > 0" class="key-tools-view__panel app-panel">
      <header class="key-tools-view__panel-head">
        <h2 class="key-tools-view__panel-title">
          <span class="key-tools-view__mark" aria-hidden="true"></span>
          {{ t('keyTools.targetTablesTitle') }}
        </h2>
      </header>
      <ResultFacts :lines="targetTableLines" />
    </section>
    <p v-if="targetCountsMissing" class="key-tools-view__note">
      {{ t('keyTools.targetCountsMissing') }}
    </p>

    <section class="key-tools-view__bar app-panel">
      <p
        class="key-tools-view__status"
        :class="{ 'key-tools-view__status--passed': testPassed }"
      >
        <span class="key-tools-view__dot" aria-hidden="true"></span>
        {{ testPassed ? t('keyTools.testOk') : t('keyTools.statusPending') }}
      </p>
      <div class="key-tools-view__buttons">
        <ElButton :loading="testing" @click="testConnection">
          {{ t('keyTools.test') }}
        </ElButton>
        <ElButton
          v-if="canMigrateData"
          :loading="migrating"
          :disabled="!testPassed || testing || working"
          @click="migrateData"
        >
          {{ t('keyTools.migrateData') }}
        </ElButton>
        <ElButton
          type="primary"
          :icon="Key"
          :loading="working"
          :disabled="!testPassed || testing"
          @click="submit"
        >
          {{ t('keyTools.write') }}
        </ElButton>
      </div>
    </section>

    <section v-if="migrationSummary.length > 0" class="key-tools-view__panel app-panel">
      <header class="key-tools-view__panel-head">
        <h2 class="key-tools-view__panel-title">
          <span class="key-tools-view__mark" aria-hidden="true"></span>
          {{ t('keyTools.migrateResult') }}
        </h2>
      </header>
      <ResultFacts :lines="migrationSummary" />
      <p class="key-tools-view__note">{{ t('keyTools.migrateHint') }}</p>
    </section>

    <section v-if="writtenSummary.length > 0" class="key-tools-view__panel app-panel">
      <header class="key-tools-view__panel-head">
        <h2 class="key-tools-view__panel-title">
          <span class="key-tools-view__mark" aria-hidden="true"></span>
          {{ t('keyTools.sectionResult') }}
        </h2>
      </header>
      <ResultFacts :lines="writtenSummary" />
      <p class="key-tools-view__note">{{ t('keyTools.hint') }}</p>
      <p class="key-tools-view__note">
        {{ t('keyTools.hintRollback', { path: writtenBackup }) }}
      </p>
      <div v-if="warnings.length > 0" class="key-tools-view__warnings">
        <span class="key-tools-view__warning-title app-eyebrow">
          {{ t('keyTools.warningTitle') }}
        </span>
        <p v-for="key in warnings" :key="key" class="key-tools-view__note">
          {{ t('keyTools.warningShadowed', { key }) }}
        </p>
      </div>
    </section>
  </div>
</template>

<style scoped>
.key-tools-view {
  max-width: 900px;
}

.key-tools-view__panel {
  margin-bottom: 16px;
}

.key-tools-view__panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 14px;
}

.key-tools-view__panel-title {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0;
  color: var(--app-ink);
  font-size: 16px;
  font-weight: 650;
  letter-spacing: -0.01em;
}

.key-tools-view__mark {
  width: 3px;
  height: 16px;
  border-radius: 2px;
  background: var(--app-signal);
}

.key-tools-view__chip {
  padding: 2px 8px;
  border-radius: var(--app-radius-sm);
  background: var(--app-signal-soft);
  color: var(--app-signal);
  font-size: 11.5px;
  white-space: nowrap;
}

.key-tools-view__pickers {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 0 16px;
}

.key-tools-view__path {
  margin: 0;
  color: var(--app-ink-muted);
  font-size: 12px;
  word-break: break-all;
}

.key-tools-view__inline-alert {
  margin-top: 12px;
}

.key-tools-view__section {
  max-width: 760px;
}

.key-tools-view__secret {
  margin: 16px 0 0;
  padding: 8px 12px;
  border-left: 3px solid var(--app-signal);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--app-ink-regular);
  font-size: 12px;
}

.key-tools-view__bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px 16px;
  margin-bottom: 16px;
}

.key-tools-view__status {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0;
  color: var(--app-ink-muted);
  font-size: 13px;
}

.key-tools-view__dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--app-ink-faint);
}

.key-tools-view__status--passed {
  color: var(--el-color-success);
}

.key-tools-view__status--passed .key-tools-view__dot {
  background: var(--el-color-success);
}

.key-tools-view__buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.key-tools-view__alert {
  margin-bottom: 16px;
}

.key-tools-view__detail {
  margin: 0 0 16px;
  color: var(--app-ink-muted);
  font-size: 12px;
  word-break: break-all;
}

.key-tools-view__note {
  margin: 10px 0 0;
  color: var(--app-ink-muted);
  font-size: 12px;
}

.key-tools-view__warnings {
  margin-top: 12px;
  padding: 10px 12px;
  border-left: 3px solid var(--el-color-warning);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
}

.key-tools-view__warning-title {
  margin-bottom: 2px;
}
</style>
