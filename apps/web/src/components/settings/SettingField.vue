<script setup lang="ts">
import {
  ElInput,
  ElInputNumber,
  ElOption,
  ElSelect,
  ElSwitch,
} from 'element-plus'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import type { SettingView } from '@/types'
import { formatDateTime } from '@/utils/datetime'

/** 字节单位设置项：控件显示 KB/MB/GB，草稿与提交值仍是字节。 */
const byteUnitKeys = new Set(['core.max_upload_bytes', 'core.max_json_body_bytes'])

const byteUnits = [
  { label: 'KB', factor: 1024 },
  { label: 'MB', factor: 1024 * 1024 },
  { label: 'GB', factor: 1024 * 1024 * 1024 },
] as const

const props = defineProps<{
  setting: SettingView
  editing: boolean
  /** 当前编辑中的值；不传时用 setting.value。 */
  modelValue?: unknown
}>()

const emit = defineEmits<{
  'update:modelValue': [value: unknown]
}>()

const { t } = useI18n()

/** 只读标记只看项本身，不随页面默认只读给每项都挂。 */
const editable = computed(() => props.setting.editable)

const disabled = computed(() => !editable.value || !props.editing)

/** 密文项后端不回值；留空提交=不改，清空凭据走恢复默认。 */
const isSecret = computed(() => props.setting.secret === true)

const rawValue = computed(() =>
  props.modelValue === undefined ? props.setting.value : props.modelValue,
)

const boolValue = computed(() => rawValue.value === true)
const intValue = computed(() => {
  const value = Number(rawValue.value)
  return Number.isFinite(value) ? value : undefined
})
const stringValue = computed(() => String(rawValue.value ?? ''))
const stringArrayValue = computed<string[]>(() =>
  Array.isArray(rawValue.value) ? (rawValue.value as string[]) : [],
)

const min = computed(() => {
  const value = props.setting.constraints?.min
  return typeof value === 'number' ? value : undefined
})
const max = computed(() => {
  const value = props.setting.constraints?.max
  return typeof value === 'number' ? value : undefined
})

const isByteUnitField = computed(() => byteUnitKeys.has(props.setting.key))

/** 字节项当前单位：初始取能整除当前值的最大档，换档不改草稿字节值。 */
const byteUnit = ref<string>(byteUnits[0].label)

const byteFactor = computed(
  () => byteUnits.find((u) => u.label === byteUnit.value)?.factor ?? byteUnits[0].factor,
)

const byteValue = computed(() => {
  const value = Number(rawValue.value)
  return Number.isFinite(value) ? value : undefined
})

/** 换算出的单位数值不做舍入，显示的就是真实值。 */
const byteNumber = computed(() => {
  if (byteValue.value === undefined) return undefined
  return byteValue.value / byteFactor.value
})

watch(
  () => [props.setting.key, rawValue.value] as const,
  ([key, value]) => {
    if (!byteUnitKeys.has(key) || typeof value !== 'number' || !Number.isFinite(value)) return
    for (const unit of [...byteUnits].reverse()) {
      if (value % unit.factor === 0 && value > 0) {
        byteUnit.value = unit.label
        return
      }
    }
  },
  { immediate: true },
)

function onByteUnitChange(label: unknown) {
  if (typeof label === 'string') byteUnit.value = label
}

function onByteNumberChange(value: number | undefined) {
  if (value === undefined) {
    emit('update:modelValue', null)
    return
  }
  emit('update:modelValue', Math.round(value * byteFactor.value))
}

/** 单位档下的输入边界；真正越界的字节值由后端校验拒绝。 */
const byteMin = computed(() =>
  min.value === undefined ? undefined : Math.floor(min.value / byteFactor.value),
)
const byteMax = computed(() =>
  max.value === undefined ? undefined : Math.floor(max.value / byteFactor.value),
)

const secretPlaceholder = computed(() => {
  if (!isSecret.value) return ''
  return props.setting.configured
    ? t('settingField.secretConfigured')
    : t('settingField.secretUnset')
})

const sourceLabelKey = computed(() => {
  switch (props.setting.source) {
    case 'env':
      return 'settingField.sourceEnv'
    case 'db':
      return 'settingField.sourceDb'
    case 'yaml':
      return 'settingField.sourceYaml'
    default:
      return 'settingField.sourceDefault'
  }
})

function onBoolChange(value: string | number | boolean) {
  emit('update:modelValue', Boolean(value))
}

function onIntChange(value: number | undefined) {
  emit('update:modelValue', value ?? null)
}

function onStringChange(value: string) {
  emit('update:modelValue', value)
}

function onEnumChange(value: unknown) {
  emit('update:modelValue', typeof value === 'string' ? value : '')
}

function onStringsChange(value: unknown) {
  emit('update:modelValue', Array.isArray(value) ? value : [])
}
</script>

<template>
  <div class="setting-field">
    <div class="setting-field__control">
      <ElSwitch
        v-if="setting.type === 'bool'"
        :model-value="boolValue"
        :disabled="disabled"
        @update:model-value="onBoolChange"
      />

      <div v-else-if="isByteUnitField" class="setting-field__byte">
        <ElInputNumber
          :model-value="byteNumber"
          :min="byteMin"
          :max="byteMax"
          :step="1"
          :disabled="disabled"
          @update:model-value="onByteNumberChange"
        />
        <ElSelect
          :model-value="byteUnit"
          :disabled="disabled"
          @update:model-value="onByteUnitChange"
        >
          <ElOption
            v-for="unit in byteUnits"
            :key="unit.label"
            :label="unit.label"
            :value="unit.label"
          />
        </ElSelect>
      </div>

      <ElInputNumber
        v-else-if="setting.type === 'int'"
        :model-value="intValue"
        :min="min"
        :max="max"
        :disabled="disabled"
        @update:model-value="onIntChange"
      />

      <ElSelect
        v-else-if="setting.type === 'string' && setting.enum && setting.enum.length > 0"
        :model-value="stringValue"
        :disabled="disabled"
        @update:model-value="onEnumChange"
      >
        <ElOption v-for="option in setting.enum" :key="option" :label="option" :value="option" />
      </ElSelect>

      <ElInput
        v-else-if="setting.type === 'string'"
        :model-value="stringValue"
        :type="isSecret ? 'password' : 'text'"
        :show-password="isSecret"
        :disabled="disabled"
        :placeholder="secretPlaceholder"
        @update:model-value="onStringChange"
      />

      <ElSelect
        v-else-if="setting.type === 'strings'"
        :model-value="stringArrayValue"
        multiple
        filterable
        allow-create
        default-first-option
        :disabled="disabled"
        @update:model-value="onStringsChange"
      >
        <ElOption v-for="option in stringArrayValue" :key="option" :label="option" :value="option" />
      </ElSelect>

      <div v-else class="setting-field__unsupported">
        <span>{{ t('settingField.unsupportedType') }}：</span>
        <code>{{ setting.type || '—' }}</code>
        <span>{{ JSON.stringify(rawValue) }}</span>
      </div>
    </div>

    <div class="setting-field__meta">
      <span class="setting-field__source">
        {{ t('settingField.source') }}：{{ t(sourceLabelKey) }}
        <template v-if="setting.env_var">（{{ setting.env_var }}）</template>
      </span>
      <span class="setting-field__tier">
        {{ setting.tier === 'T1' ? t('settingField.tierRestart') : t('settingField.tierHot') }}
      </span>
      <span v-if="!editable" class="setting-field__readonly">{{ t('settingField.readonly') }}</span>
      <span v-if="setting.updated_by_name" class="setting-field__updated-by">
        {{ t('settingField.updatedBy') }}：{{ setting.updated_by_name }}
      </span>
      <span v-if="setting.updated_at" class="setting-field__updated-at">
        {{ t('settingField.updatedAt') }}：{{ formatDateTime(setting.updated_at) }}
      </span>
    </div>

    <p v-if="setting.description" class="setting-field__description">{{ setting.description }}</p>
    <p v-if="setting.hint" class="setting-field__hint">{{ setting.hint }}</p>
    <p v-else-if="!editable && setting.source === 'env'" class="setting-field__hint">
      {{ t('settingField.envPinned') }}
    </p>
  </div>
</template>

<style scoped>
.setting-field__control {
  max-width: 420px;
}

.setting-field__control :deep(.el-input),
.setting-field__control :deep(.el-select) {
  width: 100%;
}

/* 字节项规则放在通用规则之后，靠顺序覆盖单位下拉的 width。 */
.setting-field__byte {
  display: flex;
  gap: 8px;
  align-items: center;
}

.setting-field__byte :deep(.el-input-number) {
  flex: 1 1 auto;
  width: auto;
  min-width: 0;
}

.setting-field__byte :deep(.el-select) {
  flex: 0 0 96px;
  width: 96px;
}

.setting-field__meta {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  margin-top: 4px;
  color: var(--app-ink-muted);
  font-size: 12px;
}

.setting-field__description,
.setting-field__hint {
  margin: 4px 0 0;
  color: var(--app-ink-muted);
  font-size: 12px;
}

.setting-field__unsupported {
  display: flex;
  gap: 6px;
  align-items: center;
  color: var(--el-color-warning);
  font-size: 13px;
}
</style>
