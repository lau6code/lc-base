<script setup lang="ts">
import {
  ElButton,
  ElDatePicker,
  ElInput,
  ElPagination,
  ElTable,
  ElTableColumn,
  ElTag,
} from 'element-plus'
import { Refresh, Search } from '@element-plus/icons-vue'
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { listAudits } from '@/api/audit'
import { errorMessageFrom } from '@/api/errorMessages'
import PageHeader from '@/components/layout/PageHeader.vue'
import type { OperationAudit } from '@/types'
import { formatDateTime } from '@/utils/datetime'

const { t } = useI18n()

const items = ref<OperationAudit[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const username = ref('')
const displayName = ref('')
const path = ref('')
const dateRange = ref<[Date, Date] | null>(null)
const loading = ref(false)
const loadError = ref('')

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const res = await listAudits({
      page: page.value,
      pageSize: pageSize.value,
      username: username.value.trim(),
      displayName: displayName.value.trim(),
      path: path.value.trim(),
      from: dateRange.value ? Math.floor(dateRange.value[0].getTime() / 1000) : undefined,
      to: dateRange.value ? Math.floor(dateRange.value[1].getTime() / 1000) : undefined,
    })
    items.value = res.items
    total.value = res.total
  } catch (err) {
    loadError.value = errorMessageFrom(err)
  } finally {
    loading.value = false
  }
}

function search() {
  page.value = 1
  void load()
}

onMounted(load)
</script>

<template>
  <div class="audit-view">
    <PageHeader :title="t('route.operationAudit')" :description="t('audit.subtitle')">
      <ElButton :icon="Refresh" :loading="loading" size="small" @click="load">
        {{ t('common.refresh') }}
      </ElButton>
    </PageHeader>

    <div class="audit-view__toolbar">
      <ElInput
        v-model="username"
        :placeholder="t('audit.usernamePlaceholder')"
        clearable
        class="audit-view__input"
        @keyup.enter="search"
      />
      <ElInput
        v-model="displayName"
        :placeholder="t('audit.displayNamePlaceholder')"
        clearable
        class="audit-view__input"
        @keyup.enter="search"
      />
      <ElInput
        v-model="path"
        :placeholder="t('audit.pathPlaceholder')"
        clearable
        class="audit-view__input"
        @keyup.enter="search"
      />
      <ElDatePicker
        v-model="dateRange"
        type="datetimerange"
        :placeholder="t('audit.timeRangePlaceholder')"
        :start-placeholder="t('audit.timeRangePlaceholder')"
        :end-placeholder="t('audit.timeRangePlaceholder')"
        clearable
      />
      <ElButton type="primary" :icon="Search" @click="search">
        {{ t('common.search') }}
      </ElButton>
    </div>

    <p v-if="loadError" class="audit-view__error">{{ loadError }}</p>

    <ElTable :data="items" v-loading="loading" border>
      <ElTableColumn :label="t('audit.time')" width="180">
        <template #default="{ row }">{{ formatDateTime(row.created_at) }}</template>
      </ElTableColumn>
      <ElTableColumn prop="actor_username" :label="t('audit.actor')" width="140" show-overflow-tooltip />
      <ElTableColumn prop="actor_display_name" :label="t('audit.displayName')" width="140" show-overflow-tooltip />
      <ElTableColumn :label="t('audit.method')" width="100">
        <template #default="{ row }">
          <ElTag size="small" type="info">{{ row.method }}</ElTag>
        </template>
      </ElTableColumn>
      <ElTableColumn prop="path" :label="t('audit.requestPath')" min-width="260" show-overflow-tooltip />
      <ElTableColumn :label="t('audit.statusCode')" width="110">
        <template #default="{ row }">
          <ElTag size="small" :type="row.status_code < 400 ? 'success' : 'danger'">
            {{ row.status_code }}
          </ElTag>
        </template>
      </ElTableColumn>
      <ElTableColumn prop="client_ip" :label="t('audit.clientIp')" width="150" show-overflow-tooltip />
      <template #empty>{{ t('audit.empty') }}</template>
    </ElTable>

    <ElPagination
      v-model:current-page="page"
      v-model:page-size="pageSize"
      class="audit-view__pager"
      layout="prev, pager, next, sizes, total"
      :page-sizes="[10, 20, 50, 100]"
      :total="total"
      @current-change="load"
      @size-change="search"
    />
  </div>
</template>

<style scoped>
.audit-view__toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
  padding: 10px 12px;
  border: 1px solid var(--app-line-soft);
  border-radius: var(--app-radius);
  background: var(--app-surface);
}

.audit-view__input {
  width: 180px;
}

.audit-view__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.audit-view__pager {
  margin-top: 12px;
  justify-content: flex-end;
}
</style>
