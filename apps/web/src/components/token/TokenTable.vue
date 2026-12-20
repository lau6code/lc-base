<script setup lang="ts">
import {
  ElButton,
  ElDialog,
  ElForm,
  ElFormItem,
  ElMessage,
  ElTable,
  ElTableColumn,
  ElTag,
} from 'element-plus'
import { Delete, Edit } from '@element-plus/icons-vue'
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { errorMessageFrom } from '@/api/errorMessages'
import { deleteToken, patchToken } from '@/api/tokens'
import type { UserToken } from '@/types'
import { formatDateTime } from '@/utils/datetime'

import DeleteConfirmDialog from '../dialogs/DeleteConfirmDialog.vue'
import IconButton from '../IconButton.vue'
import TokenExpiryField, { type TokenExpiryValue } from './TokenExpiryField.vue'

withDefaults(
  defineProps<{
    tokens: UserToken[]
    loading?: boolean
  }>(),
  { loading: false },
)

const emit = defineEmits<{
  changed: []
}>()

const { t } = useI18n()

const editing = ref<UserToken | null>(null)
const editingExpiry = reactive<TokenExpiryValue>({ mode: 'system', expiresAt: null })
const saving = ref(false)

const revoking = ref<UserToken | null>(null)
const revokingBusy = ref(false)


function openExpiry(row: UserToken) {
  editing.value = row
  // 系统默认与指定时间都存具体 expires_at；按实际值回填，改回默认选 system。
  editingExpiry.mode = row.expires_at === null ? 'never' : 'custom'
  editingExpiry.expiresAt = row.expires_at
}

async function saveExpiry() {
  const row = editing.value
  if (!row) return
  if (editingExpiry.mode === 'custom' && editingExpiry.expiresAt === null) {
    ElMessage.error(t('token.expiryRequired'))
    return
  }

  const payload: { never_expires?: boolean; expires_at?: number } = {}
  if (editingExpiry.mode === 'never') {
    payload.never_expires = true
  } else if (editingExpiry.mode === 'custom') {
    payload.expires_at = editingExpiry.expiresAt as number
  } else {
    // 系统默认：never_expires=false 且不给 expires_at。
    payload.never_expires = false
  }

  saving.value = true
  try {
    await patchToken(row.id, payload)
    editing.value = null
    emit('changed')
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    saving.value = false
  }
}

async function confirmRevoke() {
  const row = revoking.value
  if (!row) return
  revokingBusy.value = true
  try {
    await deleteToken(row.id)
    revoking.value = null
    emit('changed')
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    revokingBusy.value = false
  }
}
</script>

<template>
  <!-- 各列最小宽度合计 1090px，窄视口下横向滚动。 -->
  <ElTable v-loading="loading" :data="tokens" :empty-text="t('token.empty')">
    <ElTableColumn prop="name" :label="t('token.name')" min-width="120" />
    <ElTableColumn :label="t('token.prefix')" min-width="110">
      <template #default="{ row }">
        <span class="app-mono">{{ (row as UserToken).token_prefix }}</span>
      </template>
    </ElTableColumn>
    <ElTableColumn :label="t('token.scope')" min-width="90">
      <template #default="{ row }">
        <ElTag :type="(row as UserToken).scope === 'readonly' ? 'info' : 'warning'" disable-transitions>
          {{ (row as UserToken).scope === 'readonly' ? t('token.scopeReadonly') : t('token.scopeReadwrite') }}
        </ElTag>
      </template>
    </ElTableColumn>
    <ElTableColumn :label="t('token.expiresAt')" min-width="160">
      <template #default="{ row }">
        <span v-if="row.expires_at === null">{{ t('token.neverExpires') }}</span>
        <span v-else>{{ formatDateTime(row.expires_at as number) }}</span>
      </template>
    </ElTableColumn>
    <ElTableColumn :label="t('token.lastUsedAt')" min-width="160">
      <template #default="{ row }">
        <span v-if="row.last_used_at === null">{{ t('common.never') }}</span>
        <span v-else>{{ formatDateTime(row.last_used_at as number) }}</span>
      </template>
    </ElTableColumn>
    <ElTableColumn :label="t('token.createdAt')" min-width="160">
      <template #default="{ row }">
        {{ formatDateTime(row.created_at as number) }}
      </template>
    </ElTableColumn>
    <ElTableColumn :label="t('token.updatedAt')" min-width="160">
      <template #default="{ row }">
        {{ formatDateTime(row.updated_at as number) }}
      </template>
    </ElTableColumn>
    <ElTableColumn :label="t('common.actions')" min-width="130">
      <template #default="{ row }">
        <div class="token-table__actions">
          <IconButton
            :label="t('common.edit')"
            :icon="Edit"
            type="primary"
            size="small"
            @click="openExpiry(row as UserToken)"
          />
          <IconButton
            :label="t('token.revoke')"
            :icon="Delete"
            type="danger"
            size="small"
            @click="revoking = row as UserToken"
          />
        </div>
      </template>
    </ElTableColumn>
  </ElTable>

  <ElDialog
    :model-value="editing !== null"
    :title="t('token.expiry')"
    width="480px"
    :close-on-click-modal="false"
    @update:model-value="(value: boolean) => { if (!value) editing = null }"
  >
    <ElForm label-width="90px" @submit.prevent>
      <ElFormItem :label="t('token.expiry')">
        <!-- 不能 v-model 到 reactive() const，显式合并子组件新值。 -->
        <TokenExpiryField
          :model-value="editingExpiry"
          :disabled="saving"
          @update:model-value="(value: TokenExpiryValue) => Object.assign(editingExpiry, value)"
        />
      </ElFormItem>
    </ElForm>
    <template #footer>
      <ElButton :disabled="saving" @click="editing = null">{{ t('common.cancel') }}</ElButton>
      <ElButton type="primary" :loading="saving" @click="saveExpiry">{{ t('common.save') }}</ElButton>
    </template>
  </ElDialog>

  <DeleteConfirmDialog
    :model-value="revoking !== null"
    :title="t('token.revokeTitle')"
    :message="t('token.revokeMessage')"
    :loading="revokingBusy"
    @update:model-value="(value: boolean) => { if (!value) revoking = null }"
    @confirm="confirmRevoke"
  />
</template>

<style scoped>
/* IconButton 根节点是 tooltip 里的 span，行内动作自行排版。 */
.token-table__actions {
  display: flex;
  align-items: center;
  gap: 4px;
}
</style>
