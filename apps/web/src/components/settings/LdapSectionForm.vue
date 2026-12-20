<script setup lang="ts">
import {
  ElForm,
  ElFormItem,
  ElInput,
  ElInputNumber,
  ElSwitch,
  type FormInstance,
  type FormRules,
} from 'element-plus'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import type { SetupLdapForm } from '@/composables/useSetupWizard'

const section = defineModel<SetupLdapForm>({ required: true })
const props = withDefaults(defineProps<{ pinned?: (key: string) => boolean }>(), {
  pinned: () => false,
})

const { t } = useI18n()
const formRef = ref<FormInstance>()

const ldapEnabled = computed(() => section.value.enabled)

/** 规则文案随语言切换换对象；必须用绑定形式 :validate-on-rule-change="false"（裸写传字符串不生效），否则空表单冒必填错误。 */
const rules = computed<FormRules>(() => ({
  url: [
    {
      validator: (_rule, value, callback) => {
        if (section.value.enabled && !String(value ?? '').trim()) {
          callback(new Error(t('setup.ldap.urlRequired')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  user_segment: [
    {
      validator: (_rule, value, callback) => {
        if (!section.value.enabled) {
          callback()
          return
        }
        const seg = String(value ?? '')
        // 用户名模板必须且只含一个 {0} 占位符。
        const count = seg.split('{0}').length - 1
        if (count !== 1) {
          callback(new Error(t('setup.ldap.userSegmentInvalid')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  // 启用 LDAP 时测试账号/口令必填，用于真实认证测试。
  test_username: [
    {
      validator: (_rule, value, callback) => {
        if (section.value.enabled && !String(value ?? '').trim()) {
          callback(new Error(t('setup.ldap.testUsernameRequired')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  test_password: [
    {
      validator: (_rule, value, callback) => {
        if (section.value.enabled && !String(value ?? '')) {
          callback(new Error(t('setup.ldap.testPasswordRequired')))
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
    <el-form-item :label="t('setup.ldap.enabled')" prop="enabled">
      <el-switch v-model="section.enabled" :disabled="props.pinned('ldap.enabled')" />
    </el-form-item>
    <!-- 关闭时细节字段不渲染，避免提交未修改的值。 -->
    <template v-if="ldapEnabled">
      <el-form-item :label="t('setup.ldap.url')" prop="url">
        <el-input v-model="section.url" :disabled="props.pinned('ldap.url')" />
      </el-form-item>
      <el-form-item :label="t('setup.ldap.dc')" prop="dc">
        <el-input v-model="section.dc" :disabled="props.pinned('ldap.dc')" />
      </el-form-item>
      <el-form-item :label="t('setup.ldap.userSegment')" prop="user_segment">
        <el-input v-model="section.user_segment" :disabled="props.pinned('ldap.user_segment')" />
      </el-form-item>
      <el-form-item :label="t('setup.ldap.startTls')" prop="start_tls">
        <el-switch v-model="section.start_tls" :disabled="props.pinned('ldap.start_tls')" />
      </el-form-item>
      <el-form-item :label="t('setup.ldap.allowCreate')" prop="allow_create">
        <el-switch v-model="section.allow_create" :disabled="props.pinned('ldap.allow_create')" />
      </el-form-item>
      <el-form-item :label="t('setup.ldap.timeoutSec')" prop="timeout_sec">
        <el-input-number
          v-model="section.timeout_sec"
          :min="1"
          :max="60"
          :disabled="props.pinned('ldap.timeout_sec')"
        />
      </el-form-item>
      <!-- 测试账号/口令用于真实认证，不写进配置。 -->
      <el-form-item :label="t('setup.ldap.testUsername')" prop="test_username">
        <el-input v-model="section.test_username" autocomplete="off" />
      </el-form-item>
      <el-form-item :label="t('setup.ldap.testPassword')" prop="test_password">
        <el-input
          v-model="section.test_password"
          type="password"
          show-password
          autocomplete="new-password"
        />
      </el-form-item>
    </template>
  </el-form>
</template>
