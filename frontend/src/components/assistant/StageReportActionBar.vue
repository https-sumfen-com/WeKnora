<template>
  <section v-if="binding && latestMarkdown" class="stage-report-bar" aria-label="阶段报告审阅操作">
    <div class="stage-report-bar__info">
      <t-icon name="file-paste" size="14px" />
      <span>报告草稿已生成，请审阅后决定是否保存至阶段成果</span>
    </div>
    <p v-if="errorText" class="stage-report-bar__error" role="alert">{{ errorText }}</p>
    <div class="stage-report-bar__actions">
      <t-button size="small" theme="primary" :loading="saving" :disabled="discarding" @click="handleAccept">
        {{ accepted ? '更新已保存报告' : '采纳并保存至阶段成果' }}
      </t-button>
      <t-button size="small" variant="outline" :disabled="saving || discarding" @click="$emit('revise')">
        继续调整
      </t-button>
      <t-button size="small" variant="text" theme="default" :loading="discarding" :disabled="saving" @click="handleDiscard">
        暂不保存
      </t-button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import type { HiddenAssistantBinding } from '@/types/assistantHost'
import { acceptBoundStageReport, discardBoundStageReport } from '@/utils/assistantHostBridge'

const props = defineProps<{
  binding: HiddenAssistantBinding | null
  latestMarkdown: string
}>()

const emit = defineEmits<{
  accepted: []
  discarded: []
  revise: []
}>()

const saving = ref(false)
const discarding = ref(false)
const accepted = ref(false)
const errorText = ref('')

async function handleAccept() {
  if (!props.binding || !props.latestMarkdown || saving.value) return
  saving.value = true
  errorText.value = ''
  try {
    await acceptBoundStageReport({
      binding: props.binding,
      markdown: props.latestMarkdown,
    })
    accepted.value = true
    MessagePlugin.success('已保存至阶段成果')
    emit('accepted')
  } catch (err: any) {
    errorText.value = err?.message || '保存失败，正文已保留，请重试'
  } finally {
    saving.value = false
  }
}

async function handleDiscard() {
  if (!props.binding || discarding.value) return
  discarding.value = true
  errorText.value = ''
  try {
    await discardBoundStageReport(props.binding)
    emit('discarded')
  } catch (err: any) {
    errorText.value = err?.message || '操作失败，请重试'
  } finally {
    discarding.value = false
  }
}
</script>

<style scoped lang="less">
.stage-report-bar {
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 10px 14px;
  border-top: 1px solid var(--td-component-stroke);
  background: color-mix(in srgb, var(--td-brand-color) 6%, var(--td-bg-color-container));
}

.stage-report-bar__info {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.stage-report-bar__error {
  margin: 0;
  font-size: 12px;
  color: var(--td-error-color);
}

.stage-report-bar__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
</style>
