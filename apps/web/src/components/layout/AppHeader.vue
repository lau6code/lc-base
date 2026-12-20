<script setup lang="ts">
import { Document, Key, Lock, SwitchButton } from '@element-plus/icons-vue'
import {
  ElButton,
  ElDialog,
  ElDropdown,
  ElDropdownItem,
  ElDropdownMenu,
  ElForm,
  ElFormItem,
  ElInput,
  ElMessage,
  type FormInstance,
  type FormRules,
} from 'element-plus'
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'

import { errorMessageFrom, passwordTransportMessage } from '@/api/errorMessages'
import { changePassword } from '@/api/auth'
import { buildEnvelope, fetchPubKey, PasswordCryptoError } from '@/api/passwordTransport'
import { useAuthStore } from '@/stores/auth'
import { useSystemStore } from '@/stores/system'
import type { User } from '@/types'

import AvatarDialog from '../dialogs/AvatarDialog.vue'
import LocaleSwitcher from './LocaleSwitcher.vue'
import ThemeSwitcher from './ThemeSwitcher.vue'
import TokensPanel from '../token/TokensPanel.vue'
import UserAvatar from '../user/UserAvatar.vue'

const { t } = useI18n()
const router = useRouter()
const auth = useAuthStore()
const system = useSystemStore()

const currentUser = computed(() => auth.user?.display_name || auth.user?.username || '')

/** 标题读不到时显示原因而非空白。 */
const brandText = computed(() => system.title || t('app.titleUnavailable'))

const versionText = computed(() => system.version)
const docsUrl = computed(() => system.docsUrl)

onMounted(() => {
  void system.loadVersion()
})

/** 是否 LDAP 账号取后端 source 字段，不靠用户名形态猜。 */
const isLDAPUser = computed(() => auth.user?.source === 'ldap')

const avatarVisible = ref(false)

function onAvatarUpdated(user: User | null) {
  if (user) {
    auth.setUser(user)
  }
}

const tokensVisible = ref(false)

const passwordDialogVisible = ref(false)
const formRef = ref<FormInstance>()
const submitting = ref(false)
const form = reactive({ oldPassword: '', newPassword: '', confirmPassword: '' })

watch(passwordDialogVisible, (open) => {
  if (!open) return
  form.oldPassword = ''
  form.newPassword = ''
  form.confirmPassword = ''
  formRef.value?.clearValidate()
})

const rules = computed<FormRules>(() => ({
  oldPassword: [{ required: true, message: t('password.required'), trigger: 'blur' }],
  newPassword: [{ required: true, message: t('password.required'), trigger: 'blur' }],
  confirmPassword: [
    { required: true, message: t('password.required'), trigger: 'blur' },
    {
      validator: (_rule, value: string, callback: (error?: Error) => void) => {
        if (value !== form.newPassword) {
          callback(new Error(t('password.mismatch')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
}))

async function onChangePassword() {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  const username = auth.user?.username
  if (!username) {
    // 没有用户名就构造不出信封，直接报错。
    ElMessage.error(t('password.failed'))
    return
  }

  submitting.value = true
  try {
    const key = await fetchPubKey()
    const envelope = await buildEnvelope(key, username, form.newPassword, form.oldPassword)
    const res = await changePassword(envelope)
    passwordDialogVisible.value = false
    // 改密会吊销全部令牌，需如实告知吊销数量。
    ElMessage.success(t('password.revokedTokens', { count: res.revoked_tokens }))
  } catch (err) {
    if (err instanceof PasswordCryptoError) {
      ElMessage.error(passwordTransportMessage(err.code, err.params))
      return
    }
    ElMessage.error(errorMessageFrom(err))
  } finally {
    submitting.value = false
  }
}

const loggingOut = ref(false)

async function onLogout() {
  loggingOut.value = true
  try {
    await auth.logout()
    await router.push({ name: 'login' })
  } catch (err) {
    // 退出失败时报错，不假装已退出。
    ElMessage.error(errorMessageFrom(err))
  } finally {
    loggingOut.value = false
  }
}
</script>

<template>
  <header class="app-header">
    <div class="app-header__brand">
      <svg class="app-header__mark" viewBox="0 0 24 24" aria-hidden="true">
        <rect x="3" y="17" width="18" height="3" rx="1" />
        <rect x="6" y="11" width="12" height="3" rx="1" />
        <rect x="9" y="5" width="6" height="3" rx="1" />
      </svg>
      <span class="app-header__title">{{ brandText }}</span>
    </div>

    <div class="app-header__right">
      <span v-if="versionText" class="app-header__version" :title="t('header.version')">
        {{ versionText }}
      </span>
      <a
        v-if="docsUrl"
        class="app-icon-trigger app-header__docs"
        :href="docsUrl"
        target="_blank"
        rel="noopener noreferrer"
        :title="t('header.docs')"
        :aria-label="t('header.docs')"
      >
        <el-icon class="app-icon-trigger__icon"><Document /></el-icon>
      </a>
      <ThemeSwitcher />
      <LocaleSwitcher />

      <button
        type="button"
        class="app-header__avatar"
        :title="t('avatar.title')"
        :aria-label="t('avatar.title')"
        @click="avatarVisible = true"
      >
        <UserAvatar :user="auth.user" :size="30" />
      </button>

      <!-- placement 必须 bottom-end：默认 bottom 会把弹层居中，右半截冲出视口。 -->
      <ElDropdown trigger="click" placement="bottom-end" popper-class="app-menu-popper app-user-menu">
        <span class="app-header__user">
          <span class="app-header__user-name">{{ currentUser }}</span>
          <span class="app-header__caret" aria-hidden="true">▾</span>
        </span>
        <template #dropdown>
          <ElDropdownMenu>
            <ElDropdownItem v-if="!isLDAPUser" :icon="Lock" @click="passwordDialogVisible = true">
              {{ t('header.changePassword') }}
            </ElDropdownItem>
            <ElDropdownItem :icon="Key" @click="tokensVisible = true">
              {{ t('header.tokens') }}
            </ElDropdownItem>
            <ElDropdownItem
              class="app-user-menu__danger"
              divided
              :icon="SwitchButton"
              :disabled="loggingOut"
              @click="onLogout"
            >
              {{ t('header.logout') }}
            </ElDropdownItem>
          </ElDropdownMenu>
        </template>
      </ElDropdown>
    </div>
  </header>

  <AvatarDialog v-model="avatarVisible" :user="auth.user" @updated="onAvatarUpdated" />

  <!-- 令牌表格列多，宽度适配宽屏且不超视口。 -->
  <ElDialog
    v-model="tokensVisible"
    :title="t('header.tokens')"
    width="min(1200px, 94vw)"
    :close-on-click-modal="false"
  >
    <TokensPanel v-if="tokensVisible" />
  </ElDialog>

  <ElDialog
    v-model="passwordDialogVisible"
    :title="t('password.title')"
    width="420px"
    :close-on-click-modal="false"
  >
    <ElForm
      ref="formRef"
      :model="form"
      :rules="rules"
      label-width="110px"
      :validate-on-rule-change="false"
      @submit.prevent="onChangePassword"
    >
      <ElFormItem :label="t('password.oldPassword')" prop="oldPassword">
        <ElInput v-model="form.oldPassword" type="password" show-password />
      </ElFormItem>
      <ElFormItem :label="t('password.newPassword')" prop="newPassword">
        <ElInput v-model="form.newPassword" type="password" show-password />
      </ElFormItem>
      <ElFormItem :label="t('password.confirmPassword')" prop="confirmPassword">
        <ElInput v-model="form.confirmPassword" type="password" show-password />
      </ElFormItem>
    </ElForm>
    <template #footer>
      <ElButton :disabled="submitting" @click="passwordDialogVisible = false">
        {{ t('common.cancel') }}
      </ElButton>
      <ElButton type="primary" :loading="submitting" @click="onChangePassword">
        {{ t('password.submit') }}
      </ElButton>
    </template>
  </ElDialog>
</template>

<style scoped>
.app-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  height: 60px;
  padding: 0 18px;
  border-bottom: 1px solid var(--app-rail-line);
  background: var(--app-rail-bg);
  color: var(--app-rail-ink);
}

.app-header__brand {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.app-header__mark {
  width: 20px;
  height: 20px;
  flex-shrink: 0;
  fill: var(--app-signal);
}

.app-header__title {
  overflow: hidden;
  color: var(--app-rail-ink);
  font-size: 15px;
  font-weight: 600;
  letter-spacing: 0.01em;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.app-header__right {
  display: flex;
  align-items: center;
  gap: 8px;
}

.app-header__version {
  padding: 3px 7px;
  border: 1px solid var(--app-rail-line);
  border-radius: 999px;
  color: var(--app-rail-ink-muted);
  font-family: var(--app-font-mono);
  font-size: 11px;
  line-height: 1;
}

.app-header__docs {
  text-decoration: none;
}

.app-header__avatar {
  display: flex;
  padding: 0;
  border: none;
  background: none;
  cursor: pointer;
  border-radius: 50%;
}

.app-header__user {
  display: flex;
  align-items: center;
  gap: 6px;
  max-width: 200px;
  padding: 5px 8px;
  border-radius: var(--app-radius-sm);
  color: var(--app-rail-ink);
  font-family: var(--app-font-mono);
  font-size: 13px;
  cursor: pointer;
  outline: none;
  transition: background-color 0.18s ease;
}

.app-header__user:hover {
  background: rgb(255 255 255 / 8%);
}

.app-header__user-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.app-header__caret {
  color: var(--app-rail-ink-muted);
  font-size: 11px;
}

.app-header__right :deep(.el-button.icon-button),
.app-header__right :deep(.app-icon-trigger) {
  border-color: transparent;
  background: transparent;
  color: var(--app-rail-ink-muted);
}

.app-header__right :deep(.el-button.icon-button:hover),
.app-header__right :deep(.app-icon-trigger:hover) {
  border-color: transparent;
  background: rgb(255 255 255 / 8%);
  color: var(--app-rail-ink);
}
</style>
