<script setup lang="ts">
/** 初始化向导数据库步骤。 */
import { ElCard } from 'element-plus'
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import DatabaseSectionForm from '@/components/settings/DatabaseSectionForm.vue'
import type { SetupDatabase } from '@/types'

const section = defineModel<SetupDatabase>({ required: true })
defineProps<{ pinned: (key: string) => boolean }>()

const { t } = useI18n()

const formRef = ref<InstanceType<typeof DatabaseSectionForm>>()

/** 各驱动的默认端口与默认库名；MySQL 的 schema 就是库名，所以两个驱动共用同一个库名。 */
const DRIVER_PRESETS: Record<string, { port: string; name: string }> = {
  mysql: { port: '3306', name: 'lc_base' },
  postgres: { port: '5432', name: 'lc_base' },
}

/** 上一次由默认值填进去的端口；用户自己改过端口就不再覆盖。 */
let presetPort = ''

watch(
  () => section.value.driver,
  (driver) => {
    const preset = DRIVER_PRESETS[driver]
    if (!preset) return
    const currentPort = section.value.port.trim()
    if (currentPort === '' || currentPort === presetPort) {
      section.value.port = preset.port
      presetPort = preset.port
    }
    if (section.value.name.trim() === '') {
      section.value.name = preset.name
    }
  },
  { immediate: true },
)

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
