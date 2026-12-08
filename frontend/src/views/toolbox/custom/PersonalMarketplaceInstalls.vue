<script setup lang="ts">
import { computed, watch } from 'vue'
import { DialogPlugin, MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { usePersonalMarketplace } from './usePersonalMarketplace'
import type { PersonalMarketplaceInstall, PersonalMarketplaceKind } from '@/api/personal-marketplace'

const props = defineProps<{ kind: PersonalMarketplaceKind }>()
const emit = defineEmits<{ count: [number] }>()
const { locale } = useI18n()
const auth = useAuthStore()
const isZh = computed(() => !locale.value || locale.value.toLowerCase().startsWith('zh'))
const personal = usePersonalMarketplace(() => props.kind)
watch(() => personal.rows.value.length, (count) => emit('count', count), { immediate: true })

function uninstall(row: PersonalMarketplaceInstall) {
  const owner = auth.currentUserId
  const kind = props.kind
  const dialog = DialogPlugin.confirm({
    header: isZh.value ? '卸载个人资源' : 'Uninstall Personal Resource',
    body: isZh.value ? `仅从你的账户卸载 ${row.name}，不会影响其他用户或删除历史产物。` : `Uninstall ${row.name} from your account only. Other users and existing artifacts are not affected.`,
    onConfirm: async () => {
      if (owner !== auth.currentUserId || kind !== props.kind) {
        dialog.hide()
        return
      }
      try {
        await personal.uninstall(row.marketplace_id)
        MessagePlugin.success(isZh.value ? '已从我的账户卸载' : 'Uninstalled from my account')
        dialog.hide()
      } catch (error: unknown) {
        MessagePlugin.error(error instanceof Error ? error.message : 'Uninstall failed')
      }
    },
  })
}
</script>

<template>
  <section class="personal-installs">
    <p class="personal-installs__hint">{{ isZh ? '仅显示你主动安装的资源。沙箱由平台提供，凭据和运行按账户隔离。' : 'Only resources installed by you. Runtime and credentials are isolated by account.' }}</p>
    <t-loading v-if="personal.loading.value" />
    <t-empty v-else-if="personal.rows.value.length === 0" :description="isZh ? '尚未安装，请返回市场选择' : 'Nothing installed. Choose a resource from the marketplace.'" />
    <article v-for="row in personal.rows.value" :key="row.id" class="personal-installs__row">
      <div>
        <h3 class="personal-installs__name">{{ row.name }}</h3>
        <p>{{ row.description }}</p>
        <span v-if="row.version">v{{ row.version }}</span>
      </div>
      <t-button theme="danger" variant="outline" @click="uninstall(row)">{{ isZh ? '卸载' : 'Uninstall' }}</t-button>
    </article>
  </section>
</template>

<style scoped>
.personal-installs { display: grid; gap: 16px; padding: 20px 0; }
.personal-installs__hint { color: var(--td-text-color-secondary); }
.personal-installs__row { display: flex; align-items: center; justify-content: space-between; gap: 20px; padding: 16px; border: 1px solid var(--td-component-stroke); border-radius: var(--app-radius-sm); }
.personal-installs__name { margin: 0; font-size: var(--app-text-base); }
</style>
