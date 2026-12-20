<script setup lang="ts">
/** 登录页：口令只走加密信封，不降级成明文；二次认证未过时不签发会话。 */
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import type { FormInstance, FormRules } from 'element-plus'
import { ArrowLeft, CircleCheck, Document, Key, Lock, Message } from '@element-plus/icons-vue'
import { useI18n } from 'vue-i18n'
import QRCode from 'qrcode'

import { errorMessageFrom, passwordTransportMessage } from '@/api/errorMessages'
import { confirmPasswordReset, requestPasswordReset } from '@/api/auth'
import {
  fetchPasswordTransport,
  PasswordCryptoError,
  PasswordTransportError,
} from '@/api/passwordTransport'
import { confirmMfaSetup, getMfaSetup, verifyMfaCode } from '@/api/twofactor'
import IconButton from '@/components/IconButton.vue'
import LocaleSwitcher from '@/components/layout/LocaleSwitcher.vue'
import ThemeSwitcher from '@/components/layout/ThemeSwitcher.vue'
import { useAuthStore } from '@/stores/auth'
import { useSystemStore } from '@/stores/system'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const system = useSystemStore()
const { t } = useI18n()

const versionText = computed(() => system.version)
const docsUrl = computed(() => system.docsUrl)

const formRef = ref<FormInstance>()
const resetFormRef = ref<FormInstance>()
const submitting = ref(false)
/** 提交失败原因（已本地化）；空串 = 无失败。 */
const submitError = ref('')
/** 预检失败原因；非空时点登录前提示。 */
const transportError = ref('')

const step = ref<'credentials' | 'verify' | 'setup' | 'resetRequest' | 'resetConfirm'>('credentials')
const challengeToken = ref('')
const setupToken = ref('')
const channel = ref<'mfa' | 'email'>('mfa')
const setupSecret = ref('')
const qrCodeDataUrl = ref('')

/** SMTP 配置完整时才显示「忘记口令？」入口。 */
const passwordResetAvailable = ref(false)

const form = reactive({
  username: '',
  password: '',
  code: '',
})

const resetForm = reactive({
  username: '',
  code: '',
  password: '',
  confirmPassword: '',
})

// rules 随语言切换换对象；必须配 validate-on-rule-change=false，否则空表单冒必填错误。
const rules = computed<FormRules>(() => ({
  username: [{ required: true, message: t('login.usernameRequired'), trigger: 'blur' }],
  password: [{ required: true, message: t('login.passwordRequired'), trigger: 'blur' }],
  code: [{ required: true, message: t('login.codeRequired'), trigger: 'blur' }],
}))

const resetRules = computed<FormRules>(() => ({
  username: [{ required: true, message: t('passwordReset.usernameRequired'), trigger: 'blur' }],
  code: [{ required: true, message: t('passwordReset.codeRequired'), trigger: 'blur' }],
  password: [{ required: true, message: t('passwordReset.newPasswordRequired'), trigger: 'blur' }],
  confirmPassword: [{ required: true, message: t('passwordReset.confirmPasswordRequired'), trigger: 'blur' }],
}))

/** 只接受站内相对路径，避免开放重定向。 */
const redirect = computed(() => {
  const target = route.query.redirect
  return typeof target === 'string' && target.startsWith('/') ? target : '/'
})

function messageFor(err: unknown): string {
  if (err instanceof PasswordTransportError || err instanceof PasswordCryptoError) {
    return passwordTransportMessage(err.code, err.params)
  }
  return errorMessageFrom(err)
}

onMounted(async () => {
  if (auth.user) {
    await router.replace(redirect.value)
    return
  }
  void system.loadVersion()
  try {
    const transport = await fetchPasswordTransport()
    passwordResetAvailable.value = transport.key.password_reset_available === true
    transportError.value =
      transport.mode === 'plaintext' ? passwordTransportMessage('plaintextRejected') : ''
  } catch (err) {
    console.warn('[login] 预检口令传输模式失败', err)
    transportError.value = messageFor(err)
  }
})

async function submitCredentials(): Promise<void> {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  submitting.value = true
  submitError.value = ''
  try {
    const res = await auth.login({ username: form.username, password: form.password })
    if (res.status === 'mfa_setup_required' && res.setup_token) {
      setupToken.value = res.setup_token
      await loadSetupInfo(res.setup_token)
      step.value = 'setup'
      return
    }
    if (res.status === 'mfa_required' && res.challenge_token) {
      challengeToken.value = res.challenge_token
      channel.value = res.channel === 'email' ? 'email' : 'mfa'
      step.value = 'verify'
      return
    }
    ElMessage.success(t('login.success'))
    await router.push(redirect.value)
  } catch (err) {
    console.warn('[login] 登录失败', err)
    submitError.value = messageFor(err)
    ElMessage.error(submitError.value)
  } finally {
    submitting.value = false
  }
}

async function loadSetupInfo(token: string): Promise<void> {
  submitError.value = ''
  try {
    const info = await getMfaSetup(token)
    setupSecret.value = info.secret
    qrCodeDataUrl.value = await QRCode.toDataURL(info.otpauth_uri, { width: 220, margin: 1 })
  } catch (err) {
    console.warn('[login] 取绑定信息失败', err)
    submitError.value = messageFor(err)
  }
}

async function submitCode(): Promise<void> {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  submitting.value = true
  submitError.value = ''
  try {
    const res = await verifyMfaCode(challengeToken.value, form.code)
    if (res.user) {
      auth.acceptAuthenticatedUser(res.user)
    }
    ElMessage.success(t('login.success'))
    await router.push(redirect.value)
  } catch (err) {
    console.warn('[login] 二次认证失败', err)
    submitError.value = messageFor(err)
    ElMessage.error(submitError.value)
  } finally {
    submitting.value = false
  }
}

async function submitSetup(): Promise<void> {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  submitting.value = true
  submitError.value = ''
  try {
    const res = await confirmMfaSetup(setupToken.value, form.code)
    if (res.user) {
      auth.acceptAuthenticatedUser(res.user)
    }
    ElMessage.success(t('login.success'))
    await router.push(redirect.value)
  } catch (err) {
    console.warn('[login] 绑定认证器失败', err)
    submitError.value = messageFor(err)
    ElMessage.error(submitError.value)
  } finally {
    submitting.value = false
  }
}

function backToCredentials(): void {
  step.value = 'credentials'
  form.code = ''
  submitError.value = ''
}

function startPasswordReset(): void {
  step.value = 'resetRequest'
  resetForm.username = form.username
  resetForm.code = ''
  resetForm.password = ''
  resetForm.confirmPassword = ''
  submitError.value = ''
}

/** 服务端恒回 200，不能据此判断账号是否存在，只提示已发送。 */
async function submitResetRequest(): Promise<void> {
  if (!resetFormRef.value) return
  const valid = await resetFormRef.value.validate().catch(() => false)
  if (!valid) return

  submitting.value = true
  submitError.value = ''
  try {
    await requestPasswordReset(resetForm.username)
    ElMessage.success(t('passwordReset.codeSent'))
    step.value = 'resetConfirm'
  } catch (err) {
    console.warn('[login] 申请重置验证码失败', err)
    submitError.value = messageFor(err)
    ElMessage.error(submitError.value)
  } finally {
    submitting.value = false
  }
}

async function submitResetConfirm(): Promise<void> {
  if (!resetFormRef.value) return
  const valid = await resetFormRef.value.validate().catch(() => false)
  if (!valid) return

  if (resetForm.password !== resetForm.confirmPassword) {
    submitError.value = t('passwordReset.mismatch')
    ElMessage.error(submitError.value)
    return
  }

  submitting.value = true
  submitError.value = ''
  try {
    await confirmPasswordReset(resetForm.username, resetForm.code, resetForm.password)
    ElMessage.success(t('passwordReset.success'))
    form.username = resetForm.username
    form.password = ''
    form.code = ''
    resetForm.code = ''
    resetForm.password = ''
    resetForm.confirmPassword = ''
    step.value = 'credentials'
  } catch (err) {
    console.warn('[login] 重置口令失败', err)
    submitError.value = messageFor(err)
    ElMessage.error(submitError.value)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="login">
    <div class="login__panel">
      <div class="login__top">
        <span class="login__brand">
          <svg class="login__mark" viewBox="0 0 24 24" aria-hidden="true">
            <rect x="3" y="17" width="18" height="3" rx="1" />
            <rect x="6" y="11" width="12" height="3" rx="1" />
            <rect x="9" y="5" width="6" height="3" rx="1" />
          </svg>
          <span class="app-eyebrow">{{ t('route.login') }}</span>
        </span>
        <span class="login__switchers">
          <span v-if="versionText" class="login__version" :title="t('header.version')">
            {{ versionText }}
          </span>
          <a
            v-if="docsUrl"
            class="app-icon-trigger login__docs"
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
        </span>
      </div>
      <h1 class="login__title">{{ t('login.title') }}</h1>
      <p class="login__subtitle">{{ t('login.subtitle') }}</p>

      <el-alert
        v-if="transportError"
        class="login__alert"
        type="warning"
        :title="transportError"
        show-icon
        :closable="false"
      />
      <el-alert
        v-if="submitError"
        class="login__alert"
        type="error"
        :title="submitError"
        show-icon
        :closable="false"
      />

      <el-card class="login__card" shadow="never">
        <el-form
          v-if="step === 'credentials'"
          ref="formRef"
          :model="form"
          :rules="rules"
          :validate-on-rule-change="false"
          label-position="top"
          @submit.prevent
        >
          <el-form-item :label="t('login.username')" prop="username">
            <el-input
              v-model="form.username"
              autocomplete="username"
              :placeholder="t('login.usernamePlaceholder')"
            />
          </el-form-item>
          <el-form-item :label="t('login.password')" prop="password">
            <el-input
              v-model="form.password"
              type="password"
              autocomplete="current-password"
              show-password
              :placeholder="t('login.passwordPlaceholder')"
              @keyup.enter="submitCredentials"
            />
          </el-form-item>
          <el-button
            type="primary"
            class="login__submit"
            :icon="Lock"
            :loading="submitting"
            @click="submitCredentials"
          >
            {{ t('login.submit') }}
          </el-button>
          <div v-if="passwordResetAvailable" class="login__forgot">
            <el-link type="primary" @click="startPasswordReset">
              {{ t('login.forgotPassword') }}
            </el-link>
          </div>
        </el-form>

        <el-form
          v-else-if="step === 'verify'"
          ref="formRef"
          :model="form"
          :rules="rules"
          :validate-on-rule-change="false"
          label-position="top"
          @submit.prevent
        >
          <p class="login__hint">
            {{ channel === 'email' ? t('login.emailCodeSent') : t('login.mfaRequired') }}
          </p>
          <el-form-item :label="t('login.code')" prop="code">
            <el-input
              v-model="form.code"
              autocomplete="one-time-code"
              inputmode="numeric"
              maxlength="6"
              :placeholder="t('login.codePlaceholder')"
              @keyup.enter="submitCode"
            />
          </el-form-item>
          <el-button type="primary" class="login__submit" :icon="Key" :loading="submitting" @click="submitCode">
            {{ t('login.verify') }}
          </el-button>
          <div class="login__back">
            <IconButton :label="t('login.backToLogin')" :icon="ArrowLeft" @click="backToCredentials" />
          </div>
        </el-form>

        <div v-else-if="step === 'setup'">
          <p class="login__hint">{{ t('login.mfaSetupHint') }}</p>
          <img v-if="qrCodeDataUrl" class="login__qr" :src="qrCodeDataUrl" alt="QR" />
          <el-form
            ref="formRef"
            :model="form"
            :rules="rules"
            :validate-on-rule-change="false"
            label-position="top"
            @submit.prevent
          >
            <el-form-item :label="t('login.mfaSecret')">
              <el-input :model-value="setupSecret" readonly />
            </el-form-item>
            <el-form-item :label="t('login.code')" prop="code">
              <el-input
                v-model="form.code"
                autocomplete="one-time-code"
                inputmode="numeric"
                maxlength="6"
                :placeholder="t('login.codePlaceholder')"
                @keyup.enter="submitSetup"
              />
            </el-form-item>
            <el-button
              type="primary"
              class="login__submit"
              :icon="CircleCheck"
              :loading="submitting"
              @click="submitSetup"
            >
              {{ t('login.bindAndLogin') }}
            </el-button>
            <div class="login__back">
              <IconButton :label="t('login.backToLogin')" :icon="ArrowLeft" @click="backToCredentials" />
            </div>
          </el-form>
        </div>

        <el-form
          v-else-if="step === 'resetRequest'"
          ref="resetFormRef"
          :model="resetForm"
          :rules="resetRules"
          :validate-on-rule-change="false"
          label-position="top"
          @submit.prevent
        >
          <p class="login__hint">{{ t('passwordReset.requestHint') }}</p>
          <el-form-item :label="t('passwordReset.username')" prop="username">
            <el-input
              v-model="resetForm.username"
              autocomplete="username"
              :placeholder="t('passwordReset.usernamePlaceholder')"
              @keyup.enter="submitResetRequest"
            />
          </el-form-item>
          <el-button
            type="primary"
            class="login__submit"
            :icon="Message"
            :loading="submitting"
            @click="submitResetRequest"
          >
            {{ t('passwordReset.sendCode') }}
          </el-button>
          <div class="login__back">
            <IconButton :label="t('login.backToLogin')" :icon="ArrowLeft" @click="backToCredentials" />
          </div>
        </el-form>

        <el-form
          v-else-if="step === 'resetConfirm'"
          ref="resetFormRef"
          :model="resetForm"
          :rules="resetRules"
          :validate-on-rule-change="false"
          label-position="top"
          @submit.prevent
        >
          <p class="login__hint">{{ t('passwordReset.confirmHint') }}</p>
          <el-form-item :label="t('passwordReset.code')" prop="code">
            <el-input
              v-model="resetForm.code"
              autocomplete="one-time-code"
              inputmode="numeric"
              maxlength="6"
              :placeholder="t('passwordReset.codePlaceholder')"
              @keyup.enter="submitResetConfirm"
            />
          </el-form-item>
          <el-form-item :label="t('passwordReset.newPassword')" prop="password">
            <el-input
              v-model="resetForm.password"
              type="password"
              autocomplete="new-password"
              show-password
              :placeholder="t('passwordReset.newPasswordPlaceholder')"
            />
          </el-form-item>
          <el-form-item :label="t('passwordReset.confirmPassword')" prop="confirmPassword">
            <el-input
              v-model="resetForm.confirmPassword"
              type="password"
              autocomplete="new-password"
              show-password
              :placeholder="t('passwordReset.confirmPasswordPlaceholder')"
              @keyup.enter="submitResetConfirm"
            />
          </el-form-item>
          <el-button
            type="primary"
            class="login__submit"
            :icon="CircleCheck"
            :loading="submitting"
            @click="submitResetConfirm"
          >
            {{ t('passwordReset.submit') }}
          </el-button>
          <div class="login__back">
            <IconButton :label="t('login.backToLogin')" :icon="ArrowLeft" @click="backToCredentials" />
          </div>
        </el-form>
      </el-card>
    </div>

  </div>
</template>

<style scoped>
/* border-box：避免 min-height:100% + padding 撑出滚动条。 */
.login {
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  justify-content: center;
  max-width: 420px;
  min-height: 100%;
  margin: 0 auto;
  padding: 48px 16px;
}

.login__panel {
  padding: 28px 24px 24px;
  border: 1px solid var(--app-line-soft);
  border-radius: var(--app-radius);
  background: var(--app-surface);
  box-shadow: var(--app-shadow-sm);
}

.login__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 18px;
}

.login__brand {
  display: flex;
  align-items: center;
  gap: 8px;
}

.login__mark {
  width: 18px;
  height: 18px;
  fill: var(--app-signal);
}

.login__title {
  margin: 0 0 4px;
  font-size: 22px;
  letter-spacing: 0.01em;
}

.login__subtitle {
  margin: 0 0 16px;
  color: var(--app-ink-muted);
}

.login__alert {
  margin-bottom: 16px;
}

.login__card {
  margin-bottom: 0;
  border: none;
  background: transparent;
  box-shadow: none;
}

.login__hint {
  margin: 0 0 12px;
  color: var(--app-ink-muted);
}

.login__qr {
  display: block;
  margin: 0 auto 16px;
}

.login__submit {
  width: 100%;
}

.login__back {
  display: flex;
  margin-top: 8px;
}

.login__forgot {
  display: flex;
  justify-content: center;
  margin-top: 12px;
}

.login__switchers {
  display: flex;
  align-items: center;
  gap: 6px;
}

.login__version {
  padding: 3px 7px;
  border: 1px solid var(--app-line-soft);
  border-radius: 999px;
  color: var(--app-ink-muted);
  font-family: var(--app-font-mono);
  font-size: 11px;
  line-height: 1;
}

.login__docs {
  text-decoration: none;
}
</style>
