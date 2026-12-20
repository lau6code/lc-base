<script setup lang="ts">
import { ElAlert, ElButton } from 'element-plus'
import { useI18n } from 'vue-i18n'

import { useAuthStore } from '@/stores/auth'

import AppHeader from './AppHeader.vue'
import AppSidebar from './AppSidebar.vue'

const { t } = useI18n()
const auth = useAuthStore()

/** 重新问一次「我是谁」：服务恢复后能自己找回登录态。 */
async function retryProbe() {
  await auth.fetchMe()
}
</script>

<template>
  <div class="app-shell">
    <ElAlert
      v-if="auth.probeError"
      class="app-shell__notice"
      type="error"
      :title="auth.probeError"
      :description="t('auth.probeFailedHint')"
      :closable="false"
      show-icon
    >
      <template #default>
        <ElButton size="small" @click="retryProbe">{{ t('common.retry') }}</ElButton>
      </template>
    </ElAlert>
    <AppHeader />
    <div class="app-shell__body">
      <AppSidebar />
      <main class="app-shell__main app-blueprint">
        <slot />
      </main>
    </div>
  </div>
</template>

<style scoped>
.app-shell {
  display: flex;
  flex-direction: column;
  height: 100%;
}

.app-shell__notice {
  margin: 12px 24px 0;
  width: auto;
  border-radius: var(--app-radius-sm);
}

.app-shell__body {
  display: flex;
  flex: 1;
  min-height: 0;
}

.app-shell__main {
  flex: 1;
  min-width: 0;
  padding: 28px;
  overflow: auto;
}
</style>
