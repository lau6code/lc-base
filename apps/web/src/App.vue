<script setup lang="ts">
import { ElConfigProvider } from 'element-plus'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import zhTw from 'element-plus/es/locale/lang/zh-tw'
import en from 'element-plus/es/locale/lang/en'
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterView, useRoute } from 'vue-router'

import AppShell from '@/components/layout/AppShell.vue'
import { applyDocumentTitle } from '@/router'
import { useSystemStore } from '@/stores/system'
import type { Locale } from '@/i18n'

const route = useRoute()
const system = useSystemStore()
const { locale } = useI18n()

const blank = computed(() => route.meta.layout === 'blank')

// Element Plus 自带组件（分页、表格空态等）的文案跟随应用语言。
const elementLocale = computed(() => {
  const map: Record<Locale, typeof zhCn> = { 'zh-CN': zhCn, 'zh-TW': zhTw, en }
  return map[locale.value as Locale]
})

watch(
  () => system.title,
  () => {
    applyDocumentTitle(route.meta.titleKey)
  },
)
</script>

<template>
  <ElConfigProvider :locale="elementLocale">
    <div v-if="blank" class="app-blank app-blueprint">
      <RouterView />
    </div>
    <AppShell v-else>
      <RouterView />
    </AppShell>
  </ElConfigProvider>
</template>

<style scoped>
.app-blank {
  height: 100%;
  overflow: auto;
}
</style>
