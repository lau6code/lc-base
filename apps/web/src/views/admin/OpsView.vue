<script setup lang="ts">
import { useI18n } from 'vue-i18n'

import ConfigBackupSection from '@/components/ops/ConfigBackupSection.vue'
import LogPanel from '@/components/ops/LogPanel.vue'
import MetricsPanel from '@/components/ops/MetricsPanel.vue'
import RestartPanel from '@/components/ops/RestartPanel.vue'
import PageHeader from '@/components/layout/PageHeader.vue'

const { t } = useI18n()
</script>

<template>
  <div class="ops-view">
    <PageHeader :title="t('route.ops')" :description="t('ops.subtitle')" />

    <MetricsPanel />
    <LogPanel />
    <ConfigBackupSection />
    <RestartPanel />
  </div>
</template>
