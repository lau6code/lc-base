<script setup lang="ts">
import { ElButton, ElDialog } from 'element-plus'
import { Delete } from '@element-plus/icons-vue'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = withDefaults(
  defineProps<{
    modelValue: boolean
    title?: string
    message?: string
    loading?: boolean
  }>(),
  { loading: false },
)

const emit = defineEmits<{
  'update:modelValue': [visible: boolean]
  confirm: []
}>()

const { t } = useI18n()

const visible = computed({
  get: () => props.modelValue,
  set: (value: boolean) => emit('update:modelValue', value),
})

function onCancel() {
  if (props.loading) return
  visible.value = false
}
</script>

<template>
  <ElDialog v-model="visible" :title="title ?? t('dialog.deleteTitle')" width="420px" :close-on-click-modal="false">
    <slot>
      <p class="delete-confirm__message">{{ message ?? t('dialog.deleteMessage') }}</p>
    </slot>
    <template #footer>
      <ElButton :disabled="loading" @click="onCancel">{{ t('common.cancel') }}</ElButton>
      <ElButton type="danger" :icon="Delete" :loading="loading" @click="emit('confirm')">
        {{ t('common.delete') }}
      </ElButton>
    </template>
  </ElDialog>
</template>

<style scoped>
.delete-confirm__message {
  margin: 0;
  line-height: 1.6;
}
</style>
