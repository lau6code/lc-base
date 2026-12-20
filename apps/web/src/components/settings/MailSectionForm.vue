<script setup lang="ts">
import {
  ElForm,
  ElFormItem,
  ElInput,
  ElOption,
  ElSelect,
  ElSwitch,
  type FormInstance,
  type FormRules,
} from 'element-plus'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import type { SetupMailForm } from '@/composables/useSetupWizard'

const section = defineModel<SetupMailForm>({ required: true })
const props = withDefaults(
  defineProps<{
    pinned?: (key: string) => boolean
    /** 是否显示启用开关：向导可整段关闭邮件，备份配置页没有启用位。 */
    showEnabled?: boolean
  }>(),
  { pinned: () => false, showEnabled: true },
)

const { t } = useI18n()
const formRef = ref<FormInstance>()

const mailEnabled = computed(() => section.value.enabled)

/** 规则文案随语言切换换对象；必须用绑定形式 :validate-on-rule-change="false"（裸写传字符串不生效），否则空表单冒必填错误。 */
const rules = computed<FormRules>(() => ({
  smtp_host: [
    {
      validator: (_rule, value, callback) => {
        if (section.value.enabled && !String(value ?? '').trim()) {
          callback(new Error(t('setup.mail.hostRequired')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  smtp_port: [
    {
      validator: (_rule, value, callback) => {
        if (!section.value.enabled) {
          callback()
          return
        }
        const port = String(value ?? '').trim()
        const n = Number(port)
        if (!/^\d+$/.test(port) || n < 1 || n > 65535) {
          callback(new Error(t('setup.mail.portInvalid')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  from_address: [
    {
      validator: (_rule, value, callback) => {
        if (!section.value.enabled) {
          callback()
          return
        }
        const recipient = String(value ?? '').trim()
        if (!recipient) {
          callback(new Error(t('setup.mail.fromRequired')))
          return
        }
        if (!recipient.includes('@') || /\s/.test(recipient)) {
          callback(new Error(t('setup.mail.recipientInvalid')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  test_recipient: [
    {
      validator: (_rule, value, callback) => {
        if (!section.value.enabled) {
          callback()
          return
        }
        const recipient = String(value ?? '').trim()
        if (!recipient) {
          callback(new Error(t('setup.mail.recipientRequired')))
          return
        }
        if (!recipient.includes('@') || /\s/.test(recipient)) {
          callback(new Error(t('setup.mail.recipientInvalid')))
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
  <el-form
    ref="formRef"
    :model="section"
    :rules="rules"
    label-width="160px"
    :validate-on-rule-change="false"
  >
    <el-form-item v-if="props.showEnabled" :label="t('setup.mail.enabled')" prop="enabled">
      <el-switch v-model="section.enabled" />
    </el-form-item>
    <!-- 关闭时细节字段不渲染，避免提交未修改的值。 -->
    <template v-if="mailEnabled">
      <el-form-item :label="t('setup.mail.host')" prop="smtp_host">
        <el-input v-model="section.smtp_host" :disabled="props.pinned('mail.smtp_host')" />
      </el-form-item>
      <el-form-item :label="t('setup.mail.port')" prop="smtp_port">
        <el-input v-model="section.smtp_port" :disabled="props.pinned('mail.smtp_port')" />
      </el-form-item>
      <el-form-item :label="t('setup.mail.username')" prop="smtp_username">
        <el-input v-model="section.smtp_username" :disabled="props.pinned('mail.smtp_username')" />
      </el-form-item>
      <el-form-item :label="t('setup.mail.password')" prop="smtp_password">
        <el-input
          v-model="section.smtp_password"
          type="password"
          show-password
          autocomplete="new-password"
          :disabled="props.pinned('mail.smtp_password')"
        />
      </el-form-item>
      <el-form-item :label="t('setup.mail.security')" prop="smtp_security">
        <el-select v-model="section.smtp_security" :disabled="props.pinned('mail.smtp_security')">
          <el-option :label="t('setup.mail.securityNone')" value="none" />
          <el-option :label="t('setup.mail.securityStartTls')" value="starttls" />
          <el-option :label="t('setup.mail.securityTls')" value="tls" />
        </el-select>
      </el-form-item>
      <el-form-item :label="t('setup.mail.fromAddress')" prop="from_address">
        <el-input v-model="section.from_address" :disabled="props.pinned('mail.from_address')" />
      </el-form-item>
      <!-- 测试收件人只用于测试连接，不写进配置。 -->
      <el-form-item :label="t('setup.mail.testRecipient')" prop="test_recipient">
        <el-input v-model="section.test_recipient" autocomplete="off" />
      </el-form-item>
    </template>
  </el-form>
</template>
