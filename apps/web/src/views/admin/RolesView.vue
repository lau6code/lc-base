<script setup lang="ts">
/** 角色页（只读）：基座不提供角色增删改接口。 */
import { ElTable, ElTableColumn, ElTag } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { errorMessageFrom } from '@/api/errorMessages'
import { listRoles } from '@/api/roles'
import IconButton from '@/components/IconButton.vue'
import PageHeader from '@/components/layout/PageHeader.vue'
import type { Role } from '@/types'
import { formatDateTime } from '@/utils/datetime'

const { t } = useI18n()

const roles = ref<Role[]>([])
const loading = ref(false)
const loadError = ref('')

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const res = await listRoles()
    roles.value = res.items
  } catch (err) {
    loadError.value = errorMessageFrom(err)
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="roles-view">
    <PageHeader :title="t('route.roles')" :description="t('roles.subtitle')">
      <IconButton :label="t('common.refresh')" :icon="Refresh" size="small" @click="load" />
    </PageHeader>

    <p v-if="loadError" class="roles-view__error">{{ loadError }}</p>

    <ElTable :data="roles" v-loading="loading" border>
      <ElTableColumn prop="key" :label="t('roles.key')" width="160" />
      <ElTableColumn prop="name" :label="t('roles.name')" min-width="160" />
      <ElTableColumn prop="description" :label="t('roles.description')" min-width="240" />
      <ElTableColumn :label="t('roles.builtin')" width="100">
        <template #default="{ row }">
          <ElTag v-if="row.builtin" size="small" type="info">{{ t('common.yes') }}</ElTag>
          <span v-else>{{ t('common.no') }}</span>
        </template>
      </ElTableColumn>
      <ElTableColumn prop="user_count" :label="t('roles.userCount')" width="140" />
      <ElTableColumn prop="created_by_name" :label="t('roles.createdBy')" width="110" show-overflow-tooltip />
      <ElTableColumn :label="t('roles.createdAt')" width="180">
        <template #default="{ row }">{{ formatDateTime(row.created_at) }}</template>
      </ElTableColumn>
      <ElTableColumn prop="updated_by_name" :label="t('roles.updatedBy')" width="110" show-overflow-tooltip />
      <ElTableColumn :label="t('roles.updatedAt')" width="180">
        <template #default="{ row }">{{ formatDateTime(row.updated_at) }}</template>
      </ElTableColumn>
      <template #empty>{{ t('roles.empty') }}</template>
    </ElTable>
  </div>
</template>

<style scoped>
.roles-view__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}
</style>
