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

import type { SetupStorage } from '@/types'

const section = defineModel<SetupStorage>({ required: true })
const props = withDefaults(defineProps<{ pinned?: (key: string) => boolean }>(), {
  pinned: () => false,
})

const { t } = useI18n()
const formRef = ref<FormInstance>()

const s3Selected = computed(() => section.value.driver === 's3')

const localStorageSelected = computed(() => section.value.driver === 'local')

/** 规则文案随语言切换换对象；必须用绑定形式 :validate-on-rule-change="false"（裸写传字符串不生效），否则空表单冒必填错误。 */
const rules = computed<FormRules>(() => ({
  driver: [{ required: true, message: t('setup.storage.driverRequired'), trigger: 'change' }],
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
    <el-form-item :label="t('setup.storage.driver')" prop="driver">
      <el-select v-model="section.driver" :disabled="props.pinned('storage.driver')">
        <el-option value="local" label="Local" />
        <el-option value="db" label="Database" />
        <el-option value="s3" label="S3" />
      </el-select>
    </el-form-item>
    <el-form-item v-if="localStorageSelected" :label="t('setup.storage.root')" prop="local.root">
      <el-input v-model="section.local.root" :disabled="props.pinned('storage.local.root')" />
    </el-form-item>
    <template v-if="s3Selected">
      <el-form-item :label="t('setup.storage.endpoint')" prop="s3.endpoint">
        <el-input v-model="section.s3.endpoint" :disabled="props.pinned('storage.s3.endpoint')" />
      </el-form-item>
      <el-form-item :label="t('setup.storage.region')" prop="s3.region">
        <el-input v-model="section.s3.region" :disabled="props.pinned('storage.s3.region')" />
      </el-form-item>
      <el-form-item :label="t('setup.storage.bucket')" prop="s3.bucket">
        <el-input v-model="section.s3.bucket" :disabled="props.pinned('storage.s3.bucket')" />
      </el-form-item>
      <el-form-item :label="t('setup.storage.pathStyle')" prop="s3.path_style">
        <el-switch v-model="section.s3.path_style" :disabled="props.pinned('storage.s3.path_style')" />
      </el-form-item>
      <el-form-item :label="t('setup.storage.accessKey')" prop="s3.access_key">
        <el-input v-model="section.s3.access_key" :disabled="props.pinned('storage.s3.access_key')" />
      </el-form-item>
      <el-form-item :label="t('setup.storage.secretKey')" prop="s3.secret_key">
        <el-input
          v-model="section.s3.secret_key"
          type="password"
          show-password
          :disabled="props.pinned('storage.s3.secret_key')"
        />
      </el-form-item>
    </template>
  </el-form>
</template>
