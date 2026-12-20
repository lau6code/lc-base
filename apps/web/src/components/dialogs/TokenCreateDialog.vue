<script setup lang="ts">
import {
  ElButton,
  ElDialog,
  ElForm,
  ElFormItem,
  ElInput,
  ElMessage,
  ElRadio,
  ElRadioGroup,
  type FormInstance,
  type FormRules,
} from 'element-plus'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Plus } from '@element-plus/icons-vue'

import { errorMessageFrom } from '@/api/errorMessages'
import { createToken } from '@/api/tokens'
import type { CreateTokenResult, TokenScope } from '@/types'

import TokenExpiryField, { type TokenExpiryValue } from '../token/TokenExpiryField.vue'

const props = defineProps<{
  modelValue: boolean
}>()

const emit = defineEmits<{
  'update:modelValue': [visible: boolean]
  /** 令牌已创建（原始值只出现一次）。 */
  created: [result: CreateTokenResult]
}>()

const { t } = useI18n()

const formRef = ref<FormInstance>()
const submitting = ref(false)

// scope 初值留空：必须由用户显式选，不预选读写。
const form = reactive<{ name: string; scope: TokenScope | '' }>({ name: '', scope: '' })
const expiry = reactive<TokenExpiryValue>({ mode: 'system', expiresAt: null })

const visible = computed({
  get: () => props.modelValue,
  set: (value: boolean) => emit('update:modelValue', value),
})

// 每次打开都是一张空表单：上一次填的名字不该被带过来。
watch(
  () => props.modelValue,
  (open) => {
    if (!open) return
    form.name = ''
    form.scope = ''
    expiry.mode = 'system'
    expiry.expiresAt = null
    formRef.value?.clearValidate()
  },
)

const rules = computed<FormRules>(() => ({
  name: [{ required: true, message: t('token.nameRequired'), trigger: 'blur' }],
  scope: [{ required: true, message: t('token.scopeRequired'), trigger: 'change' }],
}))

async function onSubmit() {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  if (expiry.mode === 'custom' && expiry.expiresAt === null) {
    ElMessage.error(t('token.expiryRequired'))
    return
  }

  if (form.scope === '') return
  const payload: { name: string; scope: TokenScope; never_expires?: boolean; expires_at?: number } = {
    name: form.name,
    scope: form.scope,
  }
  if (expiry.mode === 'never') {
    payload.never_expires = true
  } else if (expiry.mode === 'custom') {
    payload.expires_at = expiry.expiresAt as number
  }

  submitting.value = true
  try {
    const result = await createToken(payload)
    emit('created', result)
    visible.value = false
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <ElDialog v-model="visible" :title="t('token.create')" width="480px" :close-on-click-modal="false">
    <ElForm
      ref="formRef"
      :model="form"
      :rules="rules"
      label-width="90px"
      :validate-on-rule-change="false"
      @submit.prevent="onSubmit"
    >
      <ElFormItem :label="t('token.name')" prop="name">
        <ElInput v-model="form.name" :placeholder="t('token.namePlaceholder')" />
      </ElFormItem>
      <ElFormItem :label="t('token.scope')" prop="scope">
        <ElRadioGroup v-model="form.scope" :disabled="submitting">
          <ElRadio value="readonly">{{ t('token.scopeReadonly') }}</ElRadio>
          <ElRadio value="readwrite">{{ t('token.scopeReadwrite') }}</ElRadio>
        </ElRadioGroup>
        <p class="token-scope__hint">
          <template v-if="form.scope === 'readonly'">{{ t('token.scopeReadonlyHint') }}</template>
          <template v-else-if="form.scope === 'readwrite'">{{ t('token.scopeReadwriteHint') }}</template>
          <template v-else>{{ t('token.scopeRequired') }}</template>
        </p>
      </ElFormItem>
      <ElFormItem :label="t('token.expiry')">
        <!-- 不能 v-model 到 reactive() const，显式合并子组件新值。 -->
        <TokenExpiryField
          :model-value="expiry"
          :disabled="submitting"
          @update:model-value="(value: TokenExpiryValue) => Object.assign(expiry, value)"
        />
      </ElFormItem>
    </ElForm>
    <template #footer>
      <ElButton :disabled="submitting" @click="visible = false">{{ t('common.cancel') }}</ElButton>
      <ElButton type="primary" :icon="Plus" :loading="submitting" @click="onSubmit">
        {{ t('token.create') }}
      </ElButton>
    </template>
  </ElDialog>
</template>

<style scoped>
.token-scope__hint {
  margin: 8px 0 0;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
</style>
