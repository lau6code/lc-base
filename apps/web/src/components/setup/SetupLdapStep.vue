<script setup lang="ts">
/** 初始化向导 LDAP 步骤。 */
import { ElCard } from 'element-plus'
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'

import LdapSectionForm from '@/components/settings/LdapSectionForm.vue'
import type { SetupLdapForm } from '@/composables/useSetupWizard'

const section = defineModel<SetupLdapForm>({ required: true })
defineProps<{ pinned: (key: string) => boolean }>()

const { t } = useI18n()

const formRef = ref<InstanceType<typeof LdapSectionForm>>()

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
    <template #header>{{ t('setup.steps.ldap') }}</template>
    <LdapSectionForm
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
