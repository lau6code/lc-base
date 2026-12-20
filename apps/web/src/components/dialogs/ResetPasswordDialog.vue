<script setup lang="ts">
import { ElButton, ElDialog, ElForm, ElFormItem, ElInput, ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { Key } from '@element-plus/icons-vue'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import { resetPassword } from '@/api/users'
import type { User } from '@/types'
import { envelopeFor, messageFor } from '@/utils/userPassword'

const props = defineProps<{
  /** 要重置口令的用户；null = 对话框关闭。 */
  user: User | null
}>()

const emit = defineEmits<{
  close: []
}>()

const { t } = useI18n()

const formRef = ref<FormInstance>()
const submitting = ref(false)
const form = reactive({ password: '' })

/** 口令长度按字节判（后端 8..72 字节）。 */
function passwordBytes(value: string): number {
  return new TextEncoder().encode(value).length
}

const rules = computed<FormRules>(() => ({
  password: [
    {
      validator: (_rule, value: string, callback: (error?: Error) => void) => {
        if (!value) {
          callback(new Error(t('users.passwordRequired')))
          return
        }
        const bytes = passwordBytes(value)
        if (bytes < 8 || bytes > 72) {
          callback(new Error(t('users.passwordInvalid')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
}))

watch(
  () => props.user,
  (user) => {
    if (!user) return
    form.password = ''
    formRef.value?.clearValidate()
  },
)

async function submit() {
  if (!formRef.value || !props.user) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  submitting.value = true
  try {
    const envelope = await envelopeFor(props.user.username, form.password)
    await resetPassword(props.user.id, { envelope })
    ElMessage.success(t('users.resetDone'))
    emit('close')
  } catch (err) {
    // LDAP 账号、管理员账号由后端判定拒绝，原因原样显示。
    ElMessage.error(messageFor(err))
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <ElDialog
    :model-value="user !== null"
    :title="t('users.resetPasswordTitle')"
    width="420px"
    :close-on-click-modal="false"
    @update:model-value="(value: boolean) => { if (!value) emit('close') }"
  >
    <p class="users-view__hint">{{ t('users.resetPasswordMessage') }}</p>
    <ElForm
      ref="formRef"
      :model="form"
      :rules="rules"
      label-width="90px"
      :validate-on-rule-change="false"
      @submit.prevent="submit"
    >
      <ElFormItem :label="t('users.newPassword')" prop="password">
        <ElInput v-model="form.password" type="password" show-password autocomplete="new-password" />
      </ElFormItem>
    </ElForm>
    <template #footer>
      <ElButton :disabled="submitting" @click="emit('close')">
        {{ t('common.cancel') }}
      </ElButton>
      <ElButton type="primary" :icon="Key" :loading="submitting" @click="submit">
        {{ t('common.confirm') }}
      </ElButton>
    </template>
  </ElDialog>
</template>

<style scoped>
.users-view__hint {
  margin: 0 0 12px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
</style>
