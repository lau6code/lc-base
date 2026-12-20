<script setup lang="ts">
import { ElMessage, ElMessageBox } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { restartInstance } from '@/api/ops'
import { errorMessageFrom } from '@/api/errorMessages'
import { waitUntilReady } from '@/api/health'

const { t } = useI18n()

const restarting = ref(false)
const restartError = ref('')

async function onRestart() {
  try {
    await ElMessageBox.confirm(t('ops.restartConfirm'), t('ops.restartTitle'), {
      type: 'warning',
      confirmButtonText: t('common.ok'),
      cancelButtonText: t('common.cancel'),
      closeOnClickModal: false,
    })
  } catch {
    return
  }

  restarting.value = true
  restartError.value = ''
  try {
    await restartInstance()
    ElMessage.success(t('ops.restarting'))
    // 实例恢复前其它操作不可用。
    await waitUntilReady()
    ElMessage.success(t('ops.restartDone'))
  } catch (err) {
    restartError.value = errorMessageFrom(err)
  } finally {
    restarting.value = false
  }
}
</script>

<template>
  <section class="ops-restart app-panel">
    <header class="ops-restart__head">
      <h2 class="ops-restart__title">
        <span class="ops-restart__mark" aria-hidden="true"></span>
        {{ t('ops.restartTitle') }}
      </h2>
    </header>
    <p class="ops-restart__subtitle">{{ t('ops.restartDescription') }}</p>

    <p v-if="restartError" class="ops-restart__error">{{ restartError }}</p>

    <el-button
      class="ops-restart__button"
      type="danger"
      :icon="Refresh"
      :loading="restarting"
      :disabled="restarting"
      @click="onRestart"
    >
      {{ t('ops.restartButton') }}
    </el-button>
  </section>
</template>

<style scoped>
.ops-restart__head {
  margin-bottom: 4px;
}

.ops-restart__title {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0 0 4px;
  color: var(--app-ink);
  font-size: 16px;
  font-weight: 650;
  letter-spacing: -0.01em;
}

.ops-restart__mark {
  width: 3px;
  height: 16px;
  border-radius: 2px;
  background: var(--app-amber);
}

.ops-restart__subtitle {
  margin: 4px 0 0;
  color: var(--app-ink-muted);
  font-size: 13px;
}

.ops-restart__error {
  margin: 10px 0 0;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.ops-restart__button {
  margin-top: 14px;
}
</style>
