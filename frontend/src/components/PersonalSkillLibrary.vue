<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import SkillMarketplacePanel from '@/views/toolbox/custom/SkillMarketplacePanel.vue'
import PersonalMarketplaceInstalls from '@/views/toolbox/custom/PersonalMarketplaceInstalls.vue'

const emit = defineEmits<{ count: [number] }>()
const { locale } = useI18n()
const isZh = computed(() => !locale.value || locale.value.toLowerCase().startsWith('zh'))
const installed = ref(false)
const query = ref('')
function openAdd() { installed.value = false }
defineExpose({ openAdd })
</script>

<template>
  <section class="personal-skill-library">
    <p role="status">{{ isZh ? '技能安装到我的账户，平台统一提供沙箱。安装后可在支持技能的智能体对话中输入 @ 选择，不会修改共享沙箱或影响其他用户。' : 'Install skills to your account. The platform provides isolated runtime. Mention installed skills with @ in a skill-enabled agent; shared sandboxes and other users are unchanged.' }}</p>
    <div class="personal-skill-library__toolbar">
      <t-input v-if="!installed" v-model="query" clearable :placeholder="isZh ? '搜索技能' : 'Search skills'" :aria-label="isZh ? '搜索技能' : 'Search skills'" />
      <t-button variant="outline" @click="installed = !installed">{{ installed ? (isZh ? '返回市场' : 'Back to marketplace') : (isZh ? '我已安装' : 'My installations') }}</t-button>
    </div>
    <PersonalMarketplaceInstalls v-if="installed" kind="skill" @count="emit('count', $event)" />
    <SkillMarketplacePanel v-else v-model:query="query" @installed-count="emit('count', $event)" @open-installed="installed = true" />
  </section>
</template>

<style scoped>
.personal-skill-library { display: grid; gap: 16px; }
.personal-skill-library > p { margin: 0; color: var(--td-text-color-secondary); }
.personal-skill-library__toolbar { display: flex; justify-content: flex-end; gap: 12px; }
.personal-skill-library__toolbar .t-input__wrap { max-width: 320px; }
</style>
