<script setup lang="ts">
import { ElButton, ElMessage, ElMessageBox } from 'element-plus'
import { Message } from '@element-plus/icons-vue'
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { ApiError } from '@/api/client'
import { errorMessageFrom } from '@/api/errorMessages'
import { sendMailTest } from '@/api/twofactor'

const props = defineProps<{
  disabledReason?: string
}>()

const { t } = useI18n()

const mailTestError = ref('')
const mailTestDetail = ref('')
const mailTestOk = ref(false)
const mailTesting = ref(false)

async function onSendMailTest() {
  mailTestError.value = ''
  mailTestDetail.value = ''
  mailTestOk.value = false
  let to = ''
  try {
    const { value } = await ElMessageBox.prompt(t('settings.mailTestTo'), t('settings.mailTest'), {
      inputPlaceholder: t('settings.mailTestToPlaceholder'),
      confirmButtonText: t('common.ok'),
      cancelButtonText: t('common.cancel'),
      closeOnClickModal: false,
    })
    to = value.trim()
  } catch {
    return
  }
  // 收件地址可留空（发给发件人自己），是否可发由后端判断。
  mailTesting.value = true
  try {
    await sendMailTest(to)
    mailTestOk.value = true
    ElMessage.success(t('settings.mailTestSent'))
  } catch (err) {
    console.warn('[settings] 发送测试邮件失败', err)
    mailTestError.value = errorMessageFrom(err)
    // 后端原因在 details 里，需展示出来而非只说发送失败。
    mailTestDetail.value = err instanceof ApiError ? err.detail : ''
  } finally {
    mailTesting.value = false
  }
}
</script>

<template>
  <div class="settings-view__group-extra">
    <div v-if="mailTestError" class="settings-view__error">
      <p class="settings-view__error-text">{{ mailTestError }}</p>
      <p v-if="mailTestDetail" class="settings-view__error-detail app-mono">{{ mailTestDetail }}</p>
    </div>
    <p v-else-if="mailTestOk" class="settings-view__ok">{{ t('settings.mailTestSent') }}</p>

    <div class="settings-view__config-actions">
      <ElButton
        type="primary"
        :icon="Message"
        :loading="mailTesting"
        :disabled="disabledReason !== undefined"
        @click="onSendMailTest"
      >
        {{ t('settings.mailTest') }}
      </ElButton>
      <span v-if="disabledReason" class="settings-view__hint">{{ disabledReason }}</span>
    </div>
  </div>
</template>

<style scoped>
.settings-view__group-extra {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--app-line-soft);
}

.settings-view__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.settings-view__error-text {
  margin: 0;
}

.settings-view__error-detail {
  margin: 6px 0 0;
  color: var(--app-ink-regular);
  word-break: break-word;
}

.settings-view__ok {
  margin: 0 0 12px;
  color: var(--el-color-success);
  font-size: 13px;
}

.settings-view__config-actions {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 16px;
}

.settings-view__hint {
  color: var(--app-ink-muted);
  font-size: 13px;
}
</style>
