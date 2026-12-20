<script setup lang="ts">
import { ElAlert, ElCard, ElFormItem, ElInput } from 'element-plus'
import { CopyDocument, Refresh } from '@element-plus/icons-vue'
import { useI18n } from 'vue-i18n'

import IconButton from '@/components/IconButton.vue'

defineProps<{
  token: string
  persisted: boolean
}>()

const emit = defineEmits<{
  copy: []
  regenerate: []
}>()

const { t } = useI18n()
</script>

<template>
  <el-card class="setup__token" shadow="never">
    <template #header>{{ t('setup.token.title') }}</template>
    <el-form-item :label="t('setup.token.label')" :label-width="'160px'">
      <div class="setup__token-row">
        <el-input :model-value="token" readonly class="setup__token-input" />
        <IconButton
          :label="t('setup.token.copy')"
          :icon="CopyDocument"
          placement="top"
          @click="emit('copy')"
        />
        <IconButton
          :label="t('setup.token.regenerate')"
          :icon="Refresh"
          placement="top"
          @click="emit('regenerate')"
        />
      </div>
    </el-form-item>
    <p class="setup__hint">{{ t('setup.token.hint') }}</p>
    <el-alert
      v-if="!persisted"
      class="setup__alert"
      type="warning"
      :title="t('setup.token.notPersisted')"
      :closable="false"
      show-icon
    />
  </el-card>
</template>

<style scoped>
.setup__token {
  margin-bottom: 16px;
}

.setup__token-row {
  display: flex;
  gap: 8px;
  width: 100%;
}

.setup__token-input {
  flex: 1;
}

.setup__hint {
  margin: 0;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.setup__alert {
  margin-bottom: 16px;
}
</style>
