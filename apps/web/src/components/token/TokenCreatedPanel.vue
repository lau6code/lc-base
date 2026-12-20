<script setup lang="ts">
import { ElAlert, ElButton, ElInput, ElMessage } from 'element-plus'
import { CopyDocument } from '@element-plus/icons-vue'
import { useI18n } from 'vue-i18n'

import { copyText } from '@/utils/clipboard'

const props = defineProps<{
  token: string
}>()

const emit = defineEmits<{
  close: []
}>()

const { t } = useI18n()

async function onCopy() {
  // 明文 HTTP 下无 navigator.clipboard，copyText 走选区路径。
  if (await copyText(props.token)) {
    ElMessage.success(t('token.copied'))
    return
  }
  // 复制失败提示手动复制，不假装成功。
  ElMessage.error(t('token.copyFailed'))
}
</script>

<template>
  <div class="token-created">
    <ElAlert type="warning" :closable="false" :title="t('token.rawWarning')" show-icon />

    <ElInput
      class="token-created__value"
      :model-value="token"
      readonly
      :aria-label="t('token.rawTitle')"
    />

    <div class="token-created__actions">
      <ElButton type="primary" :icon="CopyDocument" @click="onCopy">{{ t('token.copy') }}</ElButton>
      <ElButton @click="emit('close')">{{ t('common.ok') }}</ElButton>
    </div>
  </div>
</template>

<style scoped>
.token-created__value {
  margin-top: 12px;
}

.token-created__value :deep(.el-input__inner) {
  font-family: var(--app-font-mono);
  font-size: 13px;
}

.token-created__actions {
  display: flex;
  gap: 8px;
  margin-top: 12px;
}
</style>
