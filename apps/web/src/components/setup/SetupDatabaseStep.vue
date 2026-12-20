<script setup lang="ts">
/** 初始化向导数据库步骤。 */
import { ElCard } from 'element-plus'
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'

import DatabaseSectionForm from '@/components/settings/DatabaseSectionForm.vue'
import type { SetupDatabase } from '@/types'

const section = defineModel<SetupDatabase>({ required: true })
defineProps<{ pinned: (key: string) => boolean }>()

const { t } = useI18n()

const formRef = ref<InstanceType<typeof DatabaseSectionForm>>()

defineExpose({
  /** 校验通过返回 true；异常不向上抛。 */
  validate: async () => {
    if (!formRef.value) return true
    return formRef.value.validate()
  },
})
</script>

<template>
  <el-card class="setup__step" shadow="never">
    <template #header>{{ t('setup.steps.database') }}</template>
    <DatabaseSectionForm
      ref="formRef"
      v-model="section"
      :pinned="pinned"
    />
  </el-card>
</template>

<style scoped>
.setup__step {
  border-radius: var(--app-radius);
}
</style>
