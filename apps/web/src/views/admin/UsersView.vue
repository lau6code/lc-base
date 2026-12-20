<script setup lang="ts">
/** 用户管理页（管理员）；不能删自己、不能移除最后一个管理员等规则由后端判定并显示原因。 */
import {
  ElButton,
  ElInput,
  ElMessage,
  ElMessageBox,
  ElPagination,
  ElOption,
  ElSelect,
  ElTable,
  ElTableColumn,
  ElTag,
} from 'element-plus'
import {
  CircleCheck,
  CircleClose,
  Delete,
  Edit,
  Key,
  Lock,
  Plus,
  Refresh,
  Remove,
  Search,
  Unlock,
} from '@element-plus/icons-vue'
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { errorMessageFrom } from '@/api/errorMessages'
import { listRoles } from '@/api/roles'
import { deleteUser, listUsers, resetUserLoginFailures, resetUserMFA, revokeTokens, updateUser } from '@/api/users'
import DeleteConfirmDialog from '@/components/dialogs/DeleteConfirmDialog.vue'
import IconButton from '@/components/IconButton.vue'
import PageHeader from '@/components/layout/PageHeader.vue'
import ResetPasswordDialog from '@/components/dialogs/ResetPasswordDialog.vue'
import UserFormDialog from '@/components/dialogs/UserFormDialog.vue'
import { useAuthStore } from '@/stores/auth'
import type { Role, TwoFAPolicy, User } from '@/types'
import { formatClockTime, formatDateTime } from '@/utils/datetime'

const { t } = useI18n()
const auth = useAuthStore()

const users = ref<User[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const keyword = ref('')
const loading = ref(false)
const loadError = ref('')

const roles = ref<Role[]>([])

const formVisible = ref(false)
/** 正在编辑的用户；null = 新建。 */
const editing = ref<User | null>(null)

const resetting = ref<User | null>(null)

const deleting = ref<User | null>(null)
const deleteBusy = ref(false)

const rowBusy = ref<string>('')

const isSelf = (user: User) => auth.user?.id === user.id

/** 角色列显示名称，查不到时回退显示键。 */
function roleName(key: string): string {
  return roles.value.find((role) => role.key === key)?.name ?? key
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const res = await listUsers(page.value, pageSize.value, keyword.value)
    users.value = res.items
    total.value = res.total
  } catch (err) {
    loadError.value = errorMessageFrom(err)
  } finally {
    loading.value = false
  }
}

async function loadRoles() {
  try {
    const res = await listRoles()
    roles.value = res.items
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  }
}

function search() {
  page.value = 1
  void load()
}

function openCreate() {
  editing.value = null
  formVisible.value = true
}

function openEdit(user: User) {
  editing.value = user
  formVisible.value = true
}

/** 空串在 ElSelect 等于没选，界面用 inherit 代表跟随全局，存后端换回空串。 */
const policyToView = (policy: TwoFAPolicy): string => (policy === '' ? 'inherit' : policy)
const policyToApi = (view: string): TwoFAPolicy => (view === 'inherit' ? '' : (view as TwoFAPolicy))

/** 策略立即生效；失败时重拉列表回到真实值。 */
async function changeTwoFAPolicy(user: User, view: string) {
  rowBusy.value = `twofa-${user.id}`
  try {
    await updateUser(user.id, { twofa_policy: policyToApi(view) })
    ElMessage.success(t('users.twoFAPolicyUpdated'))
    await load()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
    await load()
  } finally {
    rowBusy.value = ''
  }
}

async function confirmToggleDisabled(user: User) {
  const disabling = !user.disabled
  try {
    await ElMessageBox.confirm(
      disabling ? t('users.disableMessage') : t('users.enableMessage'),
      disabling ? t('users.disableTitle') : t('users.enableTitle'),
      {
        type: 'warning',
        confirmButtonText: t('common.ok'),
        cancelButtonText: t('common.cancel'),
        closeOnClickModal: false,
      },
    )
  } catch {
    return
  }

  rowBusy.value = `disabled-${user.id}`
  try {
    await updateUser(user.id, { disabled: disabling })
    ElMessage.success(t('users.updated'))
    await load()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    rowBusy.value = ''
  }
}

/** 重置认证器绑定；后端同时吊销会话与令牌，用户须重新登录并绑定。 */
async function confirmResetMFA(user: User) {
  try {
    await ElMessageBox.confirm(t('users.resetMFAMessage'), t('users.resetMFATitle'), {
      type: 'warning',
      confirmButtonText: t('common.ok'),
      cancelButtonText: t('common.cancel'),
      closeOnClickModal: false,
    })
  } catch {
    return
  }

  rowBusy.value = `mfa-${user.id}`
  try {
    await resetUserMFA(user.id)
    ElMessage.success(t('users.resetMFADone'))
    await load()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    rowBusy.value = ''
  }
}

/** 锁定状态取列表响应里 login_locked_until 的快照。 */
const isLoginLocked = (user: User): boolean => (user.login_locked_until ?? 0) * 1000 > Date.now()

async function confirmResetLoginFailures(user: User) {
  try {
    await ElMessageBox.confirm(
      t('users.resetLoginFailuresMessage'),
      t('users.resetLoginFailuresTitle'),
      {
        type: 'warning',
        confirmButtonText: t('common.ok'),
        cancelButtonText: t('common.cancel'),
        closeOnClickModal: false,
      },
    )
  } catch {
    return
  }

  rowBusy.value = `login-fail-${user.id}`
  try {
    await resetUserLoginFailures(user.id)
    ElMessage.success(t('users.resetLoginFailuresDone'))
    await load()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    rowBusy.value = ''
  }
}

async function confirmRevokeTokens(user: User) {
  try {
    await ElMessageBox.confirm(t('users.revokeTokensMessage'), t('users.revokeTokensTitle'), {
      type: 'warning',
      confirmButtonText: t('common.ok'),
      cancelButtonText: t('common.cancel'),
      closeOnClickModal: false,
    })
  } catch {
    return
  }

  rowBusy.value = `revoke-${user.id}`
  try {
    const res = await revokeTokens(user.id)
    ElMessage.success(t('users.revokedTokens', { count: res.revoked }))
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    rowBusy.value = ''
  }
}

async function confirmDelete() {
  if (!deleting.value) return
  deleteBusy.value = true
  try {
    await deleteUser(deleting.value.id)
    ElMessage.success(t('users.deleted'))
    deleting.value = null
    await load()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    deleteBusy.value = false
  }
}

onMounted(async () => {
  await Promise.all([load(), loadRoles()])
})
</script>

<template>
  <div class="users-view">
    <PageHeader :title="t('route.users')" :description="t('users.subtitle')">
      <IconButton :label="t('common.refresh')" :icon="Refresh" size="small" @click="load" />
      <ElButton type="primary" :icon="Plus" @click="openCreate">{{ t('users.create') }}</ElButton>
    </PageHeader>

    <div class="users-view__toolbar">
      <ElInput
        v-model="keyword"
        class="users-view__search"
        clearable
        :placeholder="t('users.searchPlaceholder')"
        @keyup.enter="search"
        @clear="search"
      />
      <IconButton :label="t('common.search')" :icon="Search" size="small" @click="search" />
      <span class="users-view__total">{{ t('users.total', { count: total }) }}</span>
    </div>

    <p v-if="loadError" class="users-view__error">{{ loadError }}</p>

    <ElTable :data="users" v-loading="loading" border>
      <ElTableColumn prop="username" :label="t('users.username')" min-width="140">
        <template #default="{ row }">
          {{ row.username }}
          <ElTag v-if="isSelf(row as User)" size="small" type="info">{{ t('users.self') }}</ElTag>
        </template>
      </ElTableColumn>
      <ElTableColumn prop="display_name" :label="t('users.displayName')" min-width="140" />
      <ElTableColumn prop="email" :label="t('users.email')" min-width="180" />
      <ElTableColumn :label="t('users.source')" width="100">
        <template #default="{ row }">
          {{ row.source === 'ldap' ? t('users.sourceLdap') : t('users.sourceLocal') }}
        </template>
      </ElTableColumn>
      <ElTableColumn :label="t('users.roles')" min-width="140">
        <template #default="{ row }">
          <ElTag v-for="roleKey in row.roles" :key="roleKey" size="small" class="users-view__role">
            {{ roleName(roleKey) }}
          </ElTag>
        </template>
      </ElTableColumn>
      <ElTableColumn :label="t('users.twoFactor')" width="180">
        <template #default="{ row }">
          <ElSelect
            :model-value="policyToView((row as User).twofa_policy)"
            size="small"
            :disabled="rowBusy === `twofa-${row.id}`"
            @change="(value: string) => changeTwoFAPolicy(row as User, value)"
          >
            <ElOption value="inherit" :label="t('users.twoFAPolicy.inherit')" />
            <ElOption value="mfa" :label="t('users.twoFAPolicy.mfa')" />
            <ElOption value="email" :label="t('users.twoFAPolicy.email')" />
            <ElOption value="disabled" :label="t('users.twoFAPolicy.disabled')" />
          </ElSelect>
        </template>
      </ElTableColumn>
      <ElTableColumn :label="t('users.status')" width="180">
        <template #default="{ row }">
          <ElTag :type="row.disabled ? 'danger' : 'success'" size="small">
            {{ row.disabled ? t('common.disabled') : t('common.enabled') }}
          </ElTag>
          <ElTag
            v-if="isLoginLocked(row as User)"
            type="warning"
            size="small"
            class="users-view__login-locked"
          >
            {{ t('users.loginLockedUntil', { time: formatClockTime((row as User).login_locked_until ?? 0) }) }}
          </ElTag>
        </template>
      </ElTableColumn>
      <ElTableColumn prop="created_by_name" :label="t('users.createdBy')" width="110" show-overflow-tooltip />
      <ElTableColumn :label="t('users.createdAt')" width="180">
        <template #default="{ row }">{{ formatDateTime(row.created_at) }}</template>
      </ElTableColumn>
      <ElTableColumn prop="updated_by_name" :label="t('users.updatedBy')" width="110" show-overflow-tooltip />
      <ElTableColumn :label="t('users.updatedAt')" width="180">
        <template #default="{ row }">{{ formatDateTime(row.updated_at) }}</template>
      </ElTableColumn>
      <ElTableColumn :label="t('common.actions')" width="210" fixed="right">
        <template #default="{ row }">
          <div class="users-view__actions">
            <IconButton
              :label="t('common.edit')"
              :icon="Edit"
              size="small"
              @click="openEdit(row as User)"
            />
            <!-- 不能禁用/启用自己（后端 400）：自己的行不显示按钮。 -->
            <IconButton
              v-if="!isSelf(row as User)"
              :label="row.disabled ? t('users.enable') : t('users.disable')"
              :icon="row.disabled ? CircleCheck : CircleClose"
              size="small"
              :loading="rowBusy === `disabled-${row.id}`"
              @click="confirmToggleDisabled(row as User)"
            />
            <!-- LDAP 用户口令由 LDAP 管理，本系统不能改。 -->
            <IconButton
              v-if="row.source !== 'ldap'"
              :label="t('users.resetPassword')"
              :icon="Key"
              size="small"
              @click="resetting = row as User"
            />
            <!-- 未绑定认证器的用户不显示重置按钮。 -->
            <IconButton
              v-if="row.mfa_bound_at"
              :label="t('users.resetMFA')"
              :icon="Lock"
              size="small"
              :loading="rowBusy === `mfa-${row.id}`"
              @click="confirmResetMFA(row as User)"
            />
            <!-- 不能重置自己的登录失败计数（后端 400）；其他行始终显示，因为锁定状态是缓存快照。 -->
            <IconButton
              v-if="!isSelf(row as User)"
              :label="t('users.resetLoginFailures')"
              :icon="Unlock"
              size="small"
              :loading="rowBusy === `login-fail-${row.id}`"
              @click="confirmResetLoginFailures(row as User)"
            />
            <IconButton
              :label="t('users.revokeTokens')"
              :icon="Remove"
              size="small"
              :loading="rowBusy === `revoke-${row.id}`"
              @click="confirmRevokeTokens(row as User)"
            />
            <!-- 不能删除自己（后端 400）。 -->
            <IconButton
              v-if="!isSelf(row as User)"
              :label="t('common.delete')"
              :icon="Delete"
              size="small"
              type="danger"
              @click="deleting = row as User"
            />
          </div>
        </template>
      </ElTableColumn>
      <template #empty>{{ t('users.empty') }}</template>
    </ElTable>

    <ElPagination
      v-model:current-page="page"
      v-model:page-size="pageSize"
      class="users-view__pager"
      layout="prev, pager, next, sizes, total"
      :page-sizes="[10, 20, 50, 100]"
      :total="total"
      @current-change="load"
      @size-change="search"
    />

    <UserFormDialog v-model="formVisible" :editing="editing" :roles="roles" @saved="load" />

    <ResetPasswordDialog :user="resetting" @close="resetting = null" />

    <DeleteConfirmDialog
      :model-value="deleting !== null"
      :title="t('users.deleteTitle')"
      :message="t('users.deleteMessage')"
      :loading="deleteBusy"
      @update:model-value="(value: boolean) => { if (!value) deleting = null }"
      @confirm="confirmDelete"
    />
  </div>
</template>

<style scoped>
.users-view__toolbar {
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

.users-view__search {
  max-width: 320px;
}

.users-view__total {
  margin-left: auto;
  color: var(--app-ink-muted);
  font-size: 13px;
}

.users-view__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.users-view__role {
  margin-right: 4px;
}

.users-view__login-locked {
  display: flex;
  width: fit-content;
  margin-top: 4px;
}

.users-view__pager {
  margin-top: 12px;
  justify-content: flex-end;
}

.users-view__actions {
  display: inline-flex;
  flex-wrap: nowrap;
  align-items: center;
  white-space: nowrap;
}
</style>
