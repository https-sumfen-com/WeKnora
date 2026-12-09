<template>
  <main class="toolbox-page">
    <template v-if="visibleItems.length">
      <div class="toolbox-tabbar" style="--wails-draggable: drag">
        <div class="toolbox-tabs" role="tablist" :aria-label="t('toolbox.title')" style="--wails-draggable: no-drag">
          <button
            v-for="item in visibleItems"
            :key="item.key"
            type="button"
            role="tab"
            class="toolbox-tab"
            :aria-selected="selectedItem?.key === item.key"
            @click="select(item.key)"
          >
            <t-icon :name="item.icon" size="16px" />
            <span>{{ tabTitle(item) }}</span>
            <span v-if="counts[item.key] !== undefined" class="toolbox-tab-count">{{ counts[item.key] }}</span>
          </button>
        </div>

        <div class="toolbox-tabbar-actions" style="--wails-draggable: no-drag">
          <!-- 市场模式使用统一搜索框；已安装模式由官方子面板 Teleport 搜索框到 #toolbox-toolbar -->
          <t-input
            v-if="viewMode === 'market'"
            v-model="marketQuery"
            class="market-search"
            :placeholder="selectedItem?.key === 'mcp' ? copy.searchMcp : copy.searchSkill"
            clearable
          >
            <template #prefix-icon><t-icon name="search" size="15px" /></template>
          </t-input>
          <div v-else id="toolbox-toolbar" class="toolbox-toolbar" />

          <!-- 已安装(N) / 返回市场 切换按钮 -->
          <t-button
            variant="outline"
            theme="default"
            size="small"
            class="toolbox-installed-btn"
            :class="{ 'is-active': viewMode === 'installed' }"
            @click="toggleViewMode"
          >
            <template #icon>
              <t-icon :name="viewMode === 'installed' ? 'rollback' : 'check-circle'" size="15px" />
            </template>
            <template v-if="viewMode === 'installed'">{{ copy.backToMarket }}</template>
            <template v-else>{{ copy.installedBtn }}({{ currentInstalledCount }})</template>
          </t-button>

          <!-- 自定义添加按钮（走官方添加抽屉/弹窗） -->
          <t-button
            v-if="selectedItem && 'action' in selectedItem && authStore.hasRole('admin')"
            theme="primary"
            size="small"
            class="toolbox-action"
            @click="handleCustomAdd"
          >
            <template #icon><t-icon name="add" size="15px" /></template>
            {{ selectedItem.key === 'mcp' ? copy.customMcp : copy.customSkill }}
          </t-button>
        </div>
      </div>

      <section v-if="selectedItem" class="toolbox-main" role="tabpanel">
        <!-- 市场模式（默认） -->
        <div v-if="viewMode === 'market'" class="toolbox-panel">
          <SkillMarketplacePanel
            v-if="selectedItem.key === 'skills'"
            ref="skillMarketRef"
            v-model:query="marketQuery"
            @installed-count="counts.skills = $event"
            @open-installed="viewMode = 'installed'"
            @open-custom-add="handleCustomAdd"
          />
          <McpMarketplacePanel
            v-else-if="selectedItem.key === 'mcp'"
            ref="mcpMarketRef"
            v-model:query="marketQuery"
            @installed-count="counts.mcp = $event"
            @open-installed="viewMode = 'installed'"
            @open-custom-add="handleCustomAdd"
          />
        </div>

        <!-- 已安装管理模式（直接复用官方 SkillSettings / McpSettings，并无侵入注入市场图标与中文名） -->
        <div v-else ref="installedWrapRef" class="toolbox-panel toolbox-panel--installed">
          <SkillSettings
            v-if="customManagement && selectedItem.key === 'skills'"
            ref="installedPanelRef"
            :key="sandboxId"
            :initial-sandbox-id="sandboxId"
            :custom-management="!sandboxId"
            @count="counts.skills = $event"
          />
          <McpSettings
            v-else-if="customManagement && selectedItem.key === 'mcp'"
            ref="installedPanelRef"
            @count="counts.mcp = $event"
          />
          <PersonalMarketplaceInstalls
            v-else
            :kind="selectedItem.key === 'skills' ? 'skill' : 'mcp'"
            @count="counts[selectedItem.key] = $event"
          />
        </div>
      </section>
    </template>

    <EmptyState v-else icon="tools" :title="t('toolbox.unavailable')" />
  </main>
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useDeploymentCapabilitiesStore } from '@/stores/deploymentCapabilities'
import { listPersonalMarketplace } from '@/api/personal-marketplace'
import { getSandboxConfigById } from '@/api/system'
import {
  TOOLBOX_ITEMS,
  canAccessToolboxSection,
  toolboxLocation,
  type ToolboxSection,
} from '@/config/toolbox'
import EmptyState from '@/components/EmptyState.vue'
import SkillSettings from '@/views/settings/SkillSettings.vue'
import McpSettings from '@/views/settings/McpSettings.vue'
import SkillMarketplacePanel from './SkillMarketplacePanel.vue'
import McpMarketplacePanel from './McpMarketplacePanel.vue'
import PersonalMarketplaceInstalls from './PersonalMarketplaceInstalls.vue'
import { useInstalledCardEnricher } from './useInstalledCardEnricher'

type CustomToolboxItem = Exclude<typeof TOOLBOX_ITEMS[number], { key: 'browserconnection' }>
type CustomToolboxSection = CustomToolboxItem['key']

const CUSTOM_TOOLBOX_ITEMS = TOOLBOX_ITEMS.filter(
  (item): item is CustomToolboxItem => item.key !== 'browserconnection',
)

const route = useRoute()
const router = useRouter()
const { t, locale } = useI18n()
const authStore = useAuthStore()
const capabilities = useDeploymentCapabilitiesStore()

const viewMode = ref<'market' | 'installed'>('market')
const customManagement = ref(false)
const marketQuery = ref('')
const installedWrapRef = ref<HTMLElement | null>(null)
const installedPanelRef = ref<{ openAdd?: () => void } | null>(null)
const skillMarketRef = ref<{ refreshInstalled?: () => Promise<void> } | null>(null)
const mcpMarketRef = ref<{ refreshInstalled?: () => Promise<void> } | null>(null)
const counts = reactive<Partial<Record<CustomToolboxSection, number>>>({})

const copy = computed(() => {
  const isZh = !locale.value || locale.value.toLowerCase().startsWith('zh')
  if (isZh) {
    return {
      mcpTabTitle: '连接器',
      searchSkill: '搜索技能',
      searchMcp: '搜索连接器',
      installedBtn: '我已安装',
      backToMarket: '返回市场',
      customSkill: '自定义技能',
      customMcp: '自定义连接器',
    }
  }
  return {
    mcpTabTitle: 'Connectors',
    searchSkill: 'Search skills',
    searchMcp: 'Search connectors',
    installedBtn: 'My Installs',
    backToMarket: 'Back to Market',
    customSkill: 'Custom Skill',
    customMcp: 'Custom Connector',
  }
})

const tabTitle = (item: CustomToolboxItem) =>
  item.key === 'mcp' ? copy.value.mcpTabTitle : t(item.title)

const requestedSection = computed(() => (typeof route.params.section === 'string' ? route.params.section : ''))
const sandboxId = computed(() => (typeof route.query.sandboxId === 'string' ? route.query.sandboxId : ''))

const visibleItems = computed(() =>
  CUSTOM_TOOLBOX_ITEMS.filter((item) =>
    canAccessToolboxSection(item.key, {
      currentTenantRole: authStore.currentTenantRole,
      canAccessAllTenants: authStore.canAccessAllTenants,
      hasRole: (role) => authStore.hasRole(role),
      isSupported: (capability) => capabilities.isSupported(capability),
    }),
  ),
)

const selectedItem = computed(() => visibleItems.value.find((item) => item.key === requestedSection.value))

useInstalledCardEnricher(
  installedWrapRef,
  computed(() => selectedItem.value?.key),
  computed(() => viewMode.value === 'installed'),
)

const currentInstalledCount = computed(() => {
  const key = selectedItem.value?.key
  return key ? (counts[key] ?? 0) : 0
})

const select = (section: ToolboxSection) => {
  if (section === requestedSection.value) return
  marketQuery.value = ''
  viewMode.value = 'market'
  customManagement.value = false
  void router.replace(toolboxLocation(section))
}

const toggleViewMode = () => {
  customManagement.value = false
  viewMode.value = viewMode.value === 'market' ? 'installed' : 'market'
  if (viewMode.value === 'market') {
    void skillMarketRef.value?.refreshInstalled?.()
    void mcpMarketRef.value?.refreshInstalled?.()
  }
}

const handleCustomAdd = async () => {
  if (!authStore.hasRole('admin')) return
  customManagement.value = true
  if (viewMode.value !== 'installed') {
    viewMode.value = 'installed'
    await nextTick()
  }
  installedPanelRef.value?.openAdd?.()
}

// Resolve old deep links before opening an image installer. A managed target
// must lead to personal consent, never an attempted write to the shared image.
let sandboxLinkSequence = 0
watch(
  sandboxId,
  async (val) => {
    const sequence = ++sandboxLinkSequence
    if (!val || !authStore.hasRole('admin')) return
    const owner = authStore.currentUserId
    const record = await getSandboxConfigById(val).catch(() => null)
    if (sequence !== sandboxLinkSequence || owner !== authStore.currentUserId || val !== sandboxId.value) return
    if (!record?.data) return
    if (record.data.config?.platform_managed) {
      customManagement.value = false
      viewMode.value = 'market'
      await router.replace(toolboxLocation('skills'))
      return
    }
    customManagement.value = true
    viewMode.value = 'installed'
  },
  { immediate: true },
)

// 访问 /platform/toolbox 或已移除的 /platform/toolbox/browserconnection 时，自动落到首个可用工具
watch(
  [selectedItem, visibleItems],
  () => {
    const fallback = visibleItems.value[0]
    if (!selectedItem.value && fallback) void router.replace(toolboxLocation(fallback.key))
  },
  { immediate: true },
)

const summaries: Record<CustomToolboxSection, () => Promise<void>> = {
  skills: async () => {
    const owner = authStore.currentUserId
    const rows = await listPersonalMarketplace('skill')
    if (owner === authStore.currentUserId) counts.skills = rows.length
  },
  mcp: async () => {
    const owner = authStore.currentUserId
    const rows = await listPersonalMarketplace('mcp')
    if (owner === authStore.currentUserId) counts.mcp = rows.length
  },
}

watch(() => authStore.currentUserId, () => {
  counts.skills = undefined
  counts.mcp = undefined
  customManagement.value = false
  for (const item of visibleItems.value) void summaries[item.key]().catch(() => {})
})

watch(
  () => visibleItems.value.map((item) => item.key),
  (keys, previous = []) => {
    for (const key of keys) {
      if (!previous.includes(key)) summaries[key]().catch(() => {})
    }
  },
  { immediate: true },
)
</script>

<style scoped lang="less">
@import (reference) '@/components/css/resource-card.less';

.toolbox-page {
  .resource-list-content();
  box-sizing: border-box;
  width: 100%;
  max-width: 100%;
  color: var(--td-text-color-primary);
}

.toolbox-tabbar {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  min-width: 0;
  border-bottom: 1px solid var(--td-component-stroke);
}

.toolbox-tabs {
  flex: 0 1 auto;
  min-width: 0;
  display: flex;
  gap: 24px;
  overflow-x: auto;
  scrollbar-width: none;
}

.toolbox-tabbar-actions {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 8px;
  padding-bottom: 4px;
  min-width: 0;
}

.market-search {
  width: 210px;

  :deep(.t-input) {
    border-radius: var(--app-radius-sm);
  }
}

.toolbox-installed-btn.t-button {
  flex-shrink: 0;
  height: 30px;
  padding: 0 10px;
  border-radius: var(--app-radius-sm);
  font-size: var(--app-text-sm);

  &.is-active {
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
    background: var(--td-brand-color-light);
  }
}

.toolbox-action.t-button {
  flex-shrink: 0;
  height: 30px;
  padding: 0 12px;
  border-radius: var(--app-radius-sm);
  font-size: var(--app-text-sm);
}

.toolbox-toolbar {
  flex-shrink: 0;
  display: flex;
  align-items: center;

  &:empty {
    display: none;
  }

  :deep(.t-input__wrap) {
    width: 210px;
  }

  :deep(.t-input) {
    border-radius: var(--app-radius-sm);
  }
}

.toolbox-tab {
  position: relative;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 44px;
  padding: 0 2px;
  border: 0;
  background: transparent;
  color: var(--td-text-color-secondary);
  font: inherit;
  font-size: var(--app-text-base);
  font-weight: 500;
  cursor: pointer;
  transition: color var(--app-motion-fast) ease;

  &::after {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    bottom: -1px;
    height: 2px;
    border-radius: var(--app-radius-pill);
    background: transparent;
    transition: background var(--app-motion-fast) ease;
  }

  &:hover {
    color: var(--td-text-color-primary);
  }

  &[aria-selected='true'] {
    color: var(--td-text-color-primary);

    > .t-icon,
    > svg {
      color: var(--td-brand-color);
    }

    &::after {
      background: var(--td-brand-color);
    }

    .toolbox-tab-count {
      background: var(--td-brand-color-light);
      color: var(--td-brand-color);
    }
  }

  &:focus-visible {
    outline: 2px solid var(--td-brand-color);
    outline-offset: -2px;
    border-radius: var(--app-radius-sm);
  }
}

.toolbox-tab-count {
  min-width: 20px;
  height: 20px;
  box-sizing: border-box;
  padding: 0 6px;
  border-radius: var(--app-radius-pill);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
  font-weight: 500;
  line-height: 20px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}

.toolbox-main {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  padding: var(--app-space-4) 0 var(--app-space-8);
}

.toolbox-panel {
  > :deep(* > .section-header) {
    display: none;
  }
}

.toolbox-panel--installed {
  :deep(.skill-card__badge.has-market-icon),
  :deep(.service-card__badge.has-market-icon) {
    position: relative;
    overflow: hidden;
    background: transparent !important;
    border-color: transparent !important;
    color: transparent !important;

    &::after {
      content: '';
      position: absolute;
      inset: 0;
      border-radius: inherit;
      background-image: var(--market-icon);
      background-size: cover;
      background-position: center;
      background-repeat: no-repeat;
    }

    > * {
      opacity: 0;
    }
  }

  :deep(.skill-card__heading) {
    align-items: center;
  }

  :deep(.skill-card__title.has-market-title),
  :deep(.service-card__title.has-market-title) {
    font-size: 0 !important;
    line-height: 0 !important;

    &::before {
      content: attr(data-market-title);
      display: block;
      font-size: var(--app-text-base, 14px);
      font-weight: 600;
      line-height: 20px;
      color: var(--td-text-color-primary);
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
    }
  }
}

@media (max-width: 900px) {
  .toolbox-tabbar {
    flex-wrap: wrap;
    padding-bottom: 8px;
  }

  .toolbox-tabs {
    flex-basis: 100%;
    gap: 20px;
  }

  .toolbox-tabbar-actions {
    width: 100%;
    flex-wrap: wrap;
  }

  .market-search,
  .toolbox-toolbar {
    flex: 1;
    min-width: 160px;

    :deep(.t-input__wrap) {
      width: 100%;
    }
  }
}
</style>
