<script lang="ts">
export type TokenExpiryMode = 'system' | 'never' | 'custom'

export interface TokenExpiryValue {
  mode: TokenExpiryMode
  /** 失效时间（unix 秒），仅 mode === 'custom' 时有效。 */
  expiresAt: number | null
}
</script>

<script setup lang="ts">
/** 失效策略选择器：「永久」必须显式选，默认系统默认 TTL。 */
import { ElDatePicker, ElRadio, ElRadioGroup } from 'element-plus'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = withDefaults(
  defineProps<{
    modelValue: TokenExpiryValue
    disabled?: boolean
  }>(),
  { disabled: false },
)

const emit = defineEmits<{
  'update:modelValue': [value: TokenExpiryValue]
}>()

const { t } = useI18n()

/** 日期选择器用 Date、后端要 unix 秒，换算只在这里。 */
const pickedDate = computed<Date | null>(() =>
  props.modelValue.expiresAt === null ? null : new Date(props.modelValue.expiresAt * 1000),
)

function onModeChange(mode: TokenExpiryMode) {
  // 切走指定时间要清空，避免 never_expires 与 expires_at 同时提交报 400。
  const expiresAt = mode === 'custom' ? props.modelValue.expiresAt : null
  emit('update:modelValue', { mode, expiresAt })
}

function onDateChange(date: Date | null) {
  if (!date) {
    emit('update:modelValue', { mode: 'custom', expiresAt: null })
    return
  }
  emit('update:modelValue', { mode: 'custom', expiresAt: Math.floor(date.getTime() / 1000) })
}
</script>

<template>
  <div class="token-expiry">
    <ElRadioGroup
      :model-value="modelValue.mode"
      :disabled="disabled"
      @update:model-value="(value: string | number | boolean | undefined) => onModeChange(value as TokenExpiryMode)"
    >
      <ElRadio value="system">{{ t('token.expirySystem') }}</ElRadio>
      <ElRadio value="never">{{ t('token.expiryNever') }}</ElRadio>
      <ElRadio value="custom">{{ t('token.expiryCustom') }}</ElRadio>
    </ElRadioGroup>

    <div v-if="modelValue.mode === 'custom'" class="token-expiry__picker">
      <ElDatePicker
        :model-value="pickedDate"
        type="datetime"
        :disabled="disabled"
        :placeholder="t('token.expiryCustom')"
        @update:model-value="(value: Date | null) => onDateChange(value)"
      />
    </div>

    <p class="token-expiry__hint">
      <template v-if="modelValue.mode === 'never'">{{ t('token.expiryNeverHint') }}</template>
      <template v-else-if="modelValue.mode === 'custom'">{{ t('token.expiryCustomHint') }}</template>
      <template v-else>{{ t('token.expirySystemHint') }}</template>
    </p>
  </div>
</template>

<style scoped>
.token-expiry__picker {
  margin-top: 8px;
}

.token-expiry__hint {
  margin: 8px 0 0;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
</style>
