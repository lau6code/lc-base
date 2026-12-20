<script setup lang="ts">
import { MagicStick, Moon, Sunny } from '@element-plus/icons-vue'
import type { Component } from 'vue'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import { useThemeStore, type ThemeName } from '@/stores/theme'

import IconButton from '../IconButton.vue'

const theme = useThemeStore()
const { t } = useI18n()

const themeIcons: Record<ThemeName, Component> = {
  light: Sunny,
  dark: Moon,
  neon: MagicStick,
}

const icon = computed(() => themeIcons[theme.current])
const label = computed(() => t(`common.${theme.current}`))
</script>

<template>
  <IconButton :icon="icon" :label="label" placement="bottom" @click="theme.cycle()" />
</template>
