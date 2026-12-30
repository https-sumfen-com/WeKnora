<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import AssistantPanel from '../components/assistant/AssistantPanel.vue'
import AssistantPageBridge from '../components/assistant/AssistantPageBridge.vue'
import zhCN from 'tdesign-vue-next/esm/locale/zh_CN'
import enUS from 'tdesign-vue-next/esm/locale/en_US'

const { locale } = useI18n()
const config = computed(() => ({
  ...(locale.value === 'zh-CN' ? zhCN : enUS),
  attach: () => document.getElementById('weknora-assistant-overlays') || document.getElementById('weknora-overlays')!,
}))
</script>

<template>
  <t-config-provider :global-config="config">
    <AssistantPanel />
    <AssistantPageBridge />
  </t-config-provider>
</template>
