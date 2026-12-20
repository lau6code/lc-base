<script setup lang="ts">
import { ElMessage, ElMessageBox } from 'element-plus'
import { CopyDocument, Edit, Refresh, RefreshLeft } from '@element-plus/icons-vue'
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { exportConfig, listConfigBackups, rollbackConfig } from '@/api/config'
import { errorMessageFrom } from '@/api/errorMessages'
import { waitUntilReady } from '@/api/health'
import IconButton from '@/components/IconButton.vue'

const { t } = useI18n()

const editing = ref(false)

const backups = ref<string[]>([])
const configError = ref('')
const backingUp = ref(false)
const rollingBack = ref('')
/** 回滚成功、等待实例重启；期间禁用操作。 */
const restarting = ref(false)

async function loadBackups() {
  configError.value = ''
  try {
    const res = await listConfigBackups()
    backups.value = res.backups
  } catch (err) {
    // 备份列表读取失败时仍可备份，但要显示失败原因，不能假装没有备份。
    configError.value = errorMessageFrom(err)
  }
}

onMounted(loadBackups)

async function onBackup() {
  backingUp.value = true
  configError.value = ''
  try {
    await exportConfig()
    ElMessage.success(t('config.backedUp'))
    await loadBackups()
  } catch (err) {
    configError.value = errorMessageFrom(err)
  } finally {
    backingUp.value = false
  }
}

async function onRollback(path: string) {
  try {
    await ElMessageBox.confirm(t('config.rollbackMessage', { path }), t('config.rollbackTitle'), {
      type: 'warning',
      confirmButtonText: t('common.ok'),
      cancelButtonText: t('common.cancel'),
      closeOnClickModal: false,
    })
  } catch {
    return
  }

  rollingBack.value = path
  configError.value = ''
  try {
    const res = await rollbackConfig(path)
    if (res.restarting) {
      // 回滚会重启实例：等它恢复后再刷新列表。
      restarting.value = true
      ElMessage.success(t('config.rolledBackRestarting'))
      await waitUntilReady()
      restarting.value = false
      ElMessage.success(t('config.restartDone'))
    } else {
      ElMessage.success(t('config.rolledBack'))
    }
    await loadBackups()
  } catch (err) {
    // 路径非法回 400 显示后端原因；重启超时需说明回滚本身已成功。
    configError.value = errorMessageFrom(err)
  } finally {
    rollingBack.value = ''
    restarting.value = false
  }
}
</script>

<template>
  <section class="ops-config app-panel">
    <header class="ops-config__head">
      <h2 class="ops-config__title">
        <span class="ops-config__mark" aria-hidden="true"></span>
        {{ t('config.title') }}
      </h2>
      <div class="ops-config__actions">
        <IconButton
          :label="`${t('common.edit')} · ${t('config.title')}`"
          :icon="Edit"
          size="small"
          @click="editing = !editing"
        />
      </div>
    </header>
    <p class="ops-config__subtitle">{{ t('config.description') }}</p>

    <p v-if="configError" class="ops-config__error">{{ configError }}</p>
    <p v-if="restarting" class="ops-config__subtitle">{{ t('config.restarting') }}</p>

    <div class="ops-config__actions-row">
      <IconButton
        :label="t('common.refresh')"
        :icon="Refresh"
        :disabled="restarting"
        @click="loadBackups"
      />
      <IconButton
        v-if="editing"
        :label="t('config.backup')"
        :icon="CopyDocument"
        type="primary"
        :loading="backingUp"
        :disabled="restarting"
        @click="onBackup"
      />
    </div>

    <h3 class="ops-config__backups-title">{{ t('config.backups') }}</h3>
    <p v-if="backups.length === 0" class="ops-config__subtitle">
      {{ t('config.noBackups') }}
    </p>
    <ul v-else class="ops-config__backups">
      <li v-for="path in backups" :key="path" class="ops-config__backup">
        <code class="app-mono ops-config__item-key">{{ path }}</code>
        <IconButton
          v-if="editing"
          :label="t('config.rollback')"
          :icon="RefreshLeft"
          size="small"
          :loading="rollingBack === path"
          :disabled="restarting"
          @click="onRollback(path)"
        />
      </li>
    </ul>
  </section>
</template>

<style scoped>
.ops-config {
  margin-bottom: 18px;
}

.ops-config__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 4px;
}

.ops-config__actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.ops-config__title {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0 0 4px;
  color: var(--app-ink);
  font-size: 16px;
  font-weight: 650;
  letter-spacing: -0.01em;
}

.ops-config__mark {
  width: 3px;
  height: 16px;
  border-radius: 2px;
  background: var(--app-signal);
}

.ops-config__subtitle {
  margin: 4px 0 0;
  color: var(--app-ink-muted);
  font-size: 13px;
}

.ops-config__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.ops-config__actions-row {
  display: flex;
  gap: 8px;
  margin-bottom: 16px;
}

.ops-config__backups-title {
  margin: 0 0 8px;
  font-size: 13px;
  font-weight: 600;
}

.ops-config__backups {
  margin: 0;
  padding: 0;
  list-style: none;
}

.ops-config__backup {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 0;
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.ops-config__item-key {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}
</style>
