<script setup lang="ts">
import {
  ElForm,
  ElFormItem,
  ElInput,
  ElInputNumber,
  ElOption,
  ElSelect,
  type FormInstance,
  type FormRules,
} from 'element-plus'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import type { SetupCache } from '@/types'

const section = defineModel<SetupCache>({ required: true })
const props = withDefaults(defineProps<{ pinned?: (key: string) => boolean }>(), {
  pinned: () => false,
})

const { t } = useI18n()
const formRef = ref<FormInstance>()

const redisSelected = computed(() => section.value.driver === 'redis')

/** 规则文案随语言切换换对象；必须用绑定形式 :validate-on-rule-change="false"（裸写传字符串不生效），否则空表单冒必填错误。 */
const rules = computed<FormRules>(() => ({
  driver: [{ required: true, message: t('setup.cache.driverRequired'), trigger: 'change' }],
  'redis.host': [
    {
      validator: (_rule, value, callback) => {
        if (section.value.driver === 'redis' && !String(value ?? '').trim()) {
          callback(new Error(t('setup.cache.hostRequired')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  'redis.port': [
    {
      validator: (_rule, value, callback) => {
        if (section.value.driver !== 'redis') {
          callback()
          return
        }
        const v = String(value ?? '').trim()
        // 端口范围与后端一致：1..65535 整数。
        if (!/^\d+$/.test(v) || Number(v) < 1 || Number(v) > 65535) {
          callback(new Error(t('setup.cache.portInvalid')))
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
    <el-form-item :label="t('setup.cache.driver')" prop="driver">
      <el-select v-model="section.driver" :disabled="props.pinned('cache.driver')">
        <el-option value="local" label="Local" />
        <el-option value="redis" label="Redis" />
      </el-select>
    </el-form-item>
    <el-form-item v-if="section.driver === 'local'" :label="t('setup.cache.maxEntries')" prop="local.max_entries">
      <el-input-number
        v-model="section.local.max_entries"
        :min="0"
        :value-on-clear="null"
        :disabled="props.pinned('cache.local.max_entries')"
      />
    </el-form-item>
    <template v-if="redisSelected">
      <el-form-item :label="t('setup.cache.host')" prop="redis.host">
        <el-input v-model="section.redis.host" :disabled="props.pinned('cache.redis.host')" />
      </el-form-item>
      <el-form-item :label="t('setup.cache.port')" prop="redis.port">
        <el-input v-model="section.redis.port" :disabled="props.pinned('cache.redis.port')" />
      </el-form-item>
      <el-form-item :label="t('setup.cache.password')" prop="redis.password">
        <el-input
          v-model="section.redis.password"
          type="password"
          show-password
          :disabled="props.pinned('cache.redis.password')"
        />
      </el-form-item>
      <el-form-item :label="t('setup.cache.prefix')" prop="redis.prefix">
        <el-input v-model="section.redis.prefix" :disabled="props.pinned('cache.redis.prefix')" />
      </el-form-item>
      <el-form-item :label="t('setup.cache.db')" prop="redis.db">
        <el-input-number
          v-model="section.redis.db"
          :min="0"
          :value-on-clear="null"
          :disabled="props.pinned('cache.redis.db')"
        />
      </el-form-item>
    </template>
  </el-form>
</template>
