<script setup lang="ts">
import { ElAlert } from 'element-plus'
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { errorMessageFrom } from '@/api/errorMessages'
import { getTwoFactorImpact } from '@/api/twofactor'
import type { TwoFactorImpact } from '@/types'

const { t } = useI18n()

const impact = ref<TwoFactorImpact | null>(null)
const impactError = ref('')

async function loadImpact() {
  impactError.value = ''
  try {
    impact.value = await getTwoFactorImpact()
  } catch (err) {
    console.warn('[settings] 读二次认证影响面失败', err)
    impactError.value = errorMessageFrom(err)
  }
}

onMounted(loadImpact)
</script>

<template>
  <div class="settings-view__group-extra">
    <p v-if="impactError" class="settings-view__error">{{ impactError }}</p>
    <el-alert
      v-else-if="impact"
      type="warning"
      :title="t('settings.noEmailUsers', { count: impact.users_without_email })"
      show-icon
      :closable="false"
    />
  </div>
</template>

<style scoped>
.settings-view__group-extra {
  margin-top: 12px;
}

.settings-view__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-radius: 4px;
  background: var(--el-color-error-light-9);
  color: var(--el-color-error);
  font-size: 13px;
}
</style>
