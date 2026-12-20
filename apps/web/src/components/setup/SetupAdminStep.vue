<script setup lang="ts">
/** 初始化向导管理员步骤：管理员账号与外部访问 URL。 */
import { ElForm, ElFormItem, ElInput, type FormInstance, type FormRules } from 'element-plus'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import type { SetupForm } from '@/composables/useSetupWizard'

const admin = defineModel<SetupForm['admin']>('admin', { required: true })
const publicUrl = defineModel<string>('publicUrl', { required: true })
defineProps<{ pinned: (key: string) => boolean }>()

const { t } = useI18n()
const formRef = ref<FormInstance>()

/** 规则文案随语言切换换对象；必须用绑定形式 :validate-on-rule-change="false"（裸写传字符串不生效），否则空表单冒必填错误。 */
const rules = computed<FormRules>(() => ({
  username: [
    { required: true, message: t('setup.admin.usernameRequired'), trigger: 'blur' },
    {
      validator: (_rule, value, callback) => {
        const v = String(value ?? '').trim()
        if (!/^[A-Za-z0-9][A-Za-z0-9_.-]*$/.test(v) || v.length < 3 || v.length > 64) {
          callback(new Error(t('setup.admin.usernameInvalid')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  display_name: [
    { required: true, message: t('setup.admin.displayNameRequired'), trigger: 'blur' },
    {
      validator: (_rule, value, callback) => {
        const v = String(value ?? '').trim()
        if (v.length < 1 || v.length > 64) {
          callback(new Error(t('setup.admin.displayNameInvalid')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  email: [
    {
      validator: (_rule, value, callback) => {
        const v = String(value ?? '').trim()
        if (v !== '' && (!v.includes('@') || /\s/.test(v))) {
          callback(new Error(t('setup.admin.emailInvalid')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  password: [
    { required: true, message: t('setup.admin.passwordRequired'), trigger: 'blur' },
    {
      validator: (_rule, value, callback) => {
        if (new TextEncoder().encode(String(value ?? '')).length < 8) {
          callback(new Error(t('setup.admin.passwordTooShort')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
}))

defineExpose({
  /** 校验通过返回 true；异常不向上抛。 */
  validate: async () => {
    if (!formRef.value) return true
    return formRef.value.validate().catch(() => false)
  },
})
</script>

<template>
  <el-card class="setup__step" shadow="never">
    <template #header>{{ t('setup.steps.admin') }}</template>
    <el-form
      ref="formRef"
      :model="admin"
      :rules="rules"
      label-width="160px"
      :validate-on-rule-change="false"
    >
      <el-form-item :label="t('setup.admin.username')" prop="username">
        <el-input v-model="admin.username" />
      </el-form-item>
      <el-form-item :label="t('setup.admin.displayName')" prop="display_name">
        <el-input v-model="admin.display_name" />
      </el-form-item>
      <el-form-item :label="t('setup.admin.email')" prop="email">
        <el-input v-model="admin.email" />
      </el-form-item>
      <el-form-item :label="t('setup.admin.password')" prop="password">
        <el-input v-model="admin.password" type="password" show-password />
      </el-form-item>
      <el-form-item :label="t('setup.publicUrl')">
        <el-input v-model="publicUrl" :disabled="pinned('core.public_url')" />
      </el-form-item>
    </el-form>
  </el-card>
</template>

<style scoped>
.setup__step {
  border-radius: var(--app-radius);
}
</style>
