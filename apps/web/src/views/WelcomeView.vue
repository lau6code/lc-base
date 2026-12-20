<script setup lang="ts">
/** 欢迎页：普通用户登录后的唯一落地页。 */
import { ElDescriptions, ElDescriptionsItem, ElTag } from 'element-plus'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import PageHeader from '@/components/layout/PageHeader.vue'
import { useAuthStore } from '@/stores/auth'
import { useSystemStore } from '@/stores/system'

const { t } = useI18n()
const auth = useAuthStore()
const system = useSystemStore()

const user = computed(() => auth.user)
const isAdmin = computed(() => auth.isAdmin)

/** 标题读不到时显示读取失败，不显示半截句子。 */
const welcomeSubtitle = computed(() =>
  system.title ? t('welcome.subtitle', { title: system.title }) : t('app.titleUnavailable'),
)

const roleNames: Record<string, string> = {
  admin: 'admin',
  user: 'user',
}
</script>

<template>
  <div class="welcome-view">
    <PageHeader :title="t('welcome.title')" :description="welcomeSubtitle" />

    <span class="app-eyebrow">{{ t('route.welcome') }}</span>

    <ElDescriptions v-if="user" :column="1" border class="welcome-view__card">
      <ElDescriptionsItem :label="t('welcome.username')">{{ user.username }}</ElDescriptionsItem>
      <ElDescriptionsItem :label="t('welcome.displayName')">
        {{ user.display_name }}
      </ElDescriptionsItem>
      <ElDescriptionsItem :label="t('welcome.email')">
        {{ user.email || '-' }}
      </ElDescriptionsItem>
      <ElDescriptionsItem :label="t('welcome.source')">
        {{ user.source === 'ldap' ? t('welcome.sourceLdap') : t('welcome.sourceLocal') }}
      </ElDescriptionsItem>
      <ElDescriptionsItem :label="t('welcome.roles')">
        <ElTag v-if="user.roles.length === 0" size="small" type="info">
          {{ t('welcome.noRoles') }}
        </ElTag>
        <ElTag v-for="role in user.roles" :key="role" size="small" class="welcome-view__role">
          {{ roleNames[role] ?? role }}
        </ElTag>
      </ElDescriptionsItem>
    </ElDescriptions>

    <p v-if="!isAdmin" class="welcome-view__hint">{{ t('welcome.noAdmin') }}</p>
  </div>
</template>

<style scoped>
.welcome-view__card {
  max-width: 640px;
  margin-bottom: 16px;
  border-radius: var(--app-radius);
  overflow: hidden;
}

.welcome-view__role {
  margin-right: 6px;
}

.welcome-view__hint {
  margin: 0;
  font-size: 13px;
  color: var(--el-text-color-secondary);
}
</style>
