<script setup lang="ts">
import { ElDialog, ElMessage } from 'element-plus'
import { Plus, Refresh } from '@element-plus/icons-vue'
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { errorMessageFrom } from '@/api/errorMessages'
import { listTokens } from '@/api/tokens'
import IconButton from '@/components/IconButton.vue'
import TokenCreateDialog from '@/components/dialogs/TokenCreateDialog.vue'
import TokenCreatedPanel from '@/components/token/TokenCreatedPanel.vue'
import TokenTable from '@/components/token/TokenTable.vue'
import type { CreateTokenResult, UserToken } from '@/types'

const { t } = useI18n()

const tokens = ref<UserToken[]>([])
const loading = ref(false)
const loadError = ref('')

const createVisible = ref(false)

/** 刚创建的令牌（原始值只出现一次）；null = 面板关闭。 */
const created = ref<CreateTokenResult | null>(null)

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const res = await listTokens()
    tokens.value = res.items
  } catch (err) {
    // 失败必须显示，不能 catch 后渲染成“还没有令牌”。
    loadError.value = errorMessageFrom(err)
  } finally {
    loading.value = false
  }
}

function onCreated(result: CreateTokenResult) {
  created.value = result
  ElMessage.success(t('token.rawTitle'))
  void load()
}

onMounted(load)
</script>

<template>
  <div class="tokens-panel app-panel">
    <div class="tokens-panel__toolbar">
      <IconButton :label="t('common.refresh')" :icon="Refresh" @click="load" />
      <IconButton :label="t('token.create')" :icon="Plus" type="primary" @click="createVisible = true" />
    </div>

    <p v-if="loadError" class="tokens-panel__error">{{ loadError }}</p>

    <TokenTable :tokens="tokens" :loading="loading" @changed="load" />

    <TokenCreateDialog v-model="createVisible" @created="onCreated" />

    <ElDialog
      :model-value="created !== null"
      :title="t('token.rawTitle')"
      width="520px"
      :close-on-click-modal="false"
      @update:model-value="(value: boolean) => { if (!value) created = null }"
    >
      <TokenCreatedPanel v-if="created" :token="created.token" @close="created = null" />
    </ElDialog>
  </div>
</template>

<style scoped>
.tokens-panel__toolbar {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-bottom: 12px;
}

.tokens-panel__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-radius: 4px;
  background: var(--el-color-error-light-9);
  color: var(--el-color-error);
  font-size: 13px;
}
</style>
