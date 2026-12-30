<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import ProtectedResourcePreview from '../components/ProtectedResourcePreview.vue'
import ManualKnowledgeEditor from '../components/manual-knowledge-editor.vue'
import UploadConfirmHost from '../components/UploadConfirmHost.vue'
import AssistantLauncher from '../components/assistant/AssistantLauncher.vue'
import zhCN from 'tdesign-vue-next/esm/locale/zh_CN'
import enUS from 'tdesign-vue-next/esm/locale/en_US'

const { locale } = useI18n()
const config = computed(() => ({
  ...(locale.value === 'zh-CN' ? zhCN : enUS),
  attach: () => document.getElementById('weknora-overlays')!,
}))
</script>

<template>
  <t-config-provider :global-config="config">
    <RouterView />
    <ManualKnowledgeEditor />
    <ProtectedResourcePreview />
    <UploadConfirmHost />
    <AssistantLauncher />
  </t-config-provider>
</template>
