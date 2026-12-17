<template>
  <div class="market-panel">
    <div v-if="loading" class="market-loading">
      <t-loading :text="copy.loading" />
    </div>

    <template v-else>
      <div v-if="marketItems.length === 0" class="market-empty">
        <EmptyState icon="tools" :title="copy.emptyTitle" :description="copy.emptyDesc">
          <t-button v-if="authStore.hasRole('admin')" theme="primary" @click="$emit('open-custom-add')">
            {{ copy.customAdd }}
          </t-button>
        </EmptyState>
      </div>

      <template v-else>
        <div v-if="categories.length > 0" class="category-pills" role="tablist">
          <button
            type="button"
            role="tab"
            class="category-pill"
            :aria-selected="selectedCategory === ALL_CATEGORY"
            @click="selectedCategory = ALL_CATEGORY"
          >
            {{ copy.allCategory }}
          </button>
          <button
            v-for="cat in categories"
            :key="cat"
            type="button"
            role="tab"
            class="category-pill"
            :aria-selected="selectedCategory === cat"
            @click="selectedCategory = cat"
          >
            {{ cat }}
          </button>
        </div>

        <div v-if="filteredItems.length === 0" class="market-empty market-empty--compact">
          <EmptyState icon="search" :title="$t('common.noResult')">
            <t-button variant="outline" @click="resetFilters">{{ $t('common.clear') }}</t-button>
          </EmptyState>
        </div>

        <div v-else class="market-grid">
          <article
            v-for="item in filteredItems"
            :key="item.id"
            class="market-card"
            :class="{ 'is-installed': Boolean(installedFor(item)) }"
            role="button"
            tabindex="0"
            @click="openDetail(item)"
            @keydown.enter.self.prevent="openDetail(item)"
          >
            <div class="market-card__icon" :style="iconStyle(item)">
              <img v-if="item.icon_data_url" :src="item.icon_data_url" :alt="item.title" />
              <span v-else>{{ getMarketInitial(item.title) }}</span>
            </div>
            <div class="market-card__body">
              <div class="market-card__top">
                <h4 class="market-card__title" :title="item.title">{{ item.title }}</h4>
                <t-tooltip :content="actionTooltip(item)" placement="top">
                  <button
                    type="button"
                    class="market-card__action"
                    :class="{
                      'is-installed': Boolean(installedFor(item)),
                      'is-loading': installingIds.has(item.id),
                    }"
                    :disabled="installingIds.has(item.id) || (!canManage && !installedFor(item))"
                    :aria-label="actionTooltip(item)"
                    @click.stop="handleActionClick(item)"
                  >
                    <t-loading v-if="installingIds.has(item.id)" size="12px" />
                    <t-icon v-else-if="installedFor(item)" name="check" size="14px" />
                    <t-icon v-else name="add" size="15px" />
                  </button>
                </t-tooltip>
              </div>
              <p class="market-card__desc" :title="item.description">{{ item.description || copy.noDesc }}</p>
              <div class="market-card__meta">
                <span v-if="item.category" class="meta-chip">{{ item.category }}</span>
                <span class="meta-text">{{ transportLabel(item.transport_type) }}</span>
              </div>
            </div>
          </article>
        </div>
      </template>
    </template>

    <!-- MCP 参数配置弹窗（仅模板声明了 required_inputs 时触发） -->
    <t-dialog
      v-model:visible="configDialogVisible"
      :header="pendingMcpItem ? `${copy.configureTitle} · ${pendingMcpItem.title}` : copy.configureTitle"
      :confirm-btn="{ content: copy.confirmInstall, loading: submittingConfig }"
      :cancel-btn="{ content: $t('common.cancel') }"
      width="460px"
      @confirm="submitMcpConfigInstall"
      @close="closeConfigDialog"
    >
      <div v-if="pendingMcpItem" class="mcp-config-form">
        <p v-if="pendingMcpItem.description" class="mcp-config-desc">
          {{ pendingMcpItem.description }}
        </p>
        <div
          v-for="field in pendingManualInputs"
          :key="field.key"
          class="mcp-config-field"
        >
          <label class="mcp-config-label">
            <span>{{ field.label }}</span>
            <span v-if="field.required" class="mcp-config-required">*</span>
          </label>
          <t-input
            v-model="configFormValues[field.key]"
            :type="field.secret ? 'password' : 'text'"
            :placeholder="field.placeholder || ''"
            clearable
          />
        </div>
      </div>
    </t-dialog>

    <!-- 连接器详情抽屉 -->
    <t-drawer
      v-model:visible="detailVisible"
      :header="activeDetail?.title || ''"
      size="min(520px, 92vw)"
      :footer="true"
    >
      <div v-if="activeDetail" class="detail-body">
        <div class="detail-head">
          <div class="market-card__icon market-card__icon--lg" :style="iconStyle(activeDetail)">
            <img v-if="activeDetail.icon_data_url" :src="activeDetail.icon_data_url" :alt="activeDetail.title" />
            <span v-else>{{ getMarketInitial(activeDetail.title) }}</span>
          </div>
          <div class="detail-head-meta">
            <div class="detail-name-row">
              <span class="detail-name">{{ activeDetail.title }}</span>
              <t-tag v-if="activeInstalledService" theme="success" size="small" variant="light">
                {{ copy.installed }}
              </t-tag>
              <t-tag v-else theme="default" size="small" variant="light">
                {{ copy.notInstalled }}
              </t-tag>
            </div>
            <div class="detail-sub">
              <span>{{ activeDetail.name }}</span>
              <span v-if="activeDetail.author">· {{ activeDetail.author }}</span>
              <span v-if="activeDetail.category">· {{ activeDetail.category }}</span>
            </div>
          </div>
        </div>

        <p class="detail-desc">{{ activeDetail.description || copy.noDesc }}</p>

        <div v-if="activeDetail.tags.length > 0" class="detail-tags">
          <t-tag v-for="tag in activeDetail.tags" :key="tag" size="small" variant="light">
            {{ tag }}
          </t-tag>
        </div>

        <!-- 已安装运行状态（若当前空间已添加） -->
        <div v-if="activeInstalledService" class="detail-section">
          <div class="detail-section__title">{{ copy.installedInfoTitle }}</div>
          <div class="detail-info-card">
            <div class="detail-info-row">
              <span class="detail-info-label">{{ copy.enabledStateLabel }}</span>
              <t-tag
                :theme="activeInstalledService.enabled ? 'success' : 'default'"
                size="small"
                variant="light"
              >
                {{ activeInstalledService.enabled ? copy.stateEnabled : copy.stateDisabled }}
              </t-tag>
            </div>
            <div class="detail-info-row">
              <span class="detail-info-label">{{ copy.syncedToolsLabel }}</span>
              <span class="detail-info-value">
                {{
                  activeInstalledService.catalog
                    ? `${activeInstalledService.catalog.tool_count} ${copy.toolsUnit}`
                    : copy.toolsNotSynced
                }}
              </span>
            </div>
          </div>
        </div>

        <!-- 使用说明 -->
        <div v-if="activeDetail.usage_instructions" class="detail-section">
          <div class="detail-section__title">{{ copy.usageTitle }}</div>
          <div class="detail-usage-box">
            {{ activeDetail.usage_instructions }}
          </div>
        </div>

        <!-- 接入配置概览 -->
        <div class="detail-section">
          <div class="detail-section__title">{{ copy.connectionTitle }}</div>
          <div class="detail-info-card">
            <div class="detail-info-row">
              <span class="detail-info-label">{{ copy.transportLabel }}</span>
              <span class="detail-info-value">{{ transportLabel(activeDetail.transport_type) }}</span>
            </div>
            <div class="detail-info-row">
              <span class="detail-info-label">{{ copy.authLabel }}</span>
              <span class="detail-info-value">{{ authTypeLabel(activeDetail) }}</span>
            </div>
            <div v-if="stdioCommandDisplay(activeDetail)" class="detail-info-row detail-info-row--block">
              <span class="detail-info-label">{{ copy.commandLabel }}</span>
              <code class="detail-code">{{ stdioCommandDisplay(activeDetail) }}</code>
            </div>
            <div v-else-if="activeDetail.url" class="detail-info-row detail-info-row--block">
              <span class="detail-info-label">{{ copy.endpointLabel }}</span>
              <code class="detail-code">{{ activeDetail.url }}</code>
            </div>
          </div>
        </div>

        <!-- 安装所需配置参数 -->
        <div v-if="activeManualInputs.length" class="detail-section">
          <div class="detail-section__title">{{ copy.requiredInputsTitle }}</div>
          <div class="detail-inputs-list">
            <div v-for="field in activeManualInputs" :key="field.key" class="detail-input-item">
              <div class="detail-input-top">
                <span class="detail-input-name">{{ field.label }}</span>
                <t-tag :theme="field.required ? 'warning' : 'default'" size="small" variant="light">
                  {{ field.required ? copy.requiredTag : copy.optionalTag }}
                </t-tag>
              </div>
              <div v-if="field.placeholder" class="detail-input-hint">{{ field.placeholder }}</div>
            </div>
          </div>
        </div>
        <div v-else class="detail-section">
          <div class="detail-section__title">{{ copy.requiredInputsTitle }}</div>
          <span class="detail-ready-hint">
            <t-icon name="check-circle" size="14px" />
            {{ copy.noExtraConfigHint }}
          </span>
        </div>
      </div>

      <template #footer>
        <div class="detail-footer">
          <t-button variant="outline" @click="detailVisible = false">{{ $t('common.close') }}</t-button>
          <t-button
            v-if="activeDetail && installedFor(activeDetail)"
            theme="primary"
            variant="outline"
            @click="goManageInstalled"
          >
            {{ copy.manageInstalled }}
          </t-button>
          <t-button
            v-else-if="activeDetail && canManage"
            theme="primary"
            :loading="installingIds.has(activeDetail.id)"
            @click="handleInstallTrigger(activeDetail)"
          >
            {{ copy.installNow }}
          </t-button>
        </div>
      </template>
    </t-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import EmptyState from '@/components/EmptyState.vue'
import { useAuthStore } from '@/stores/auth'
import { listMCPServices, type MCPService } from '@/api/mcp-service'
import { usePersonalMarketplace } from './usePersonalMarketplace'
import { listMarketplaceMCP, type MarketplaceMCPItem } from './marketplaceApi'
import {
  ALL_CATEGORY,
  extractCategories,
  filterMarketplaceItems,
  getManualMcpInputs,
  getMarketBadgePalette,
  getMarketInitial,
  resolveAutoMcpInputs,
} from './marketplaceHelpers'

const props = defineProps<{
  query: string
}>()

const emit = defineEmits<{
  'update:query': [value: string]
  'installed-count': [count: number]
  'open-installed': []
  'open-custom-add': []
}>()

const { locale } = useI18n()
const authStore = useAuthStore()

const personal = usePersonalMarketplace('mcp')
const canManage = computed(() => Boolean(authStore.currentUserId))

const copy = computed(() => {
  const isZh = !locale.value || locale.value.toLowerCase().startsWith('zh')
  if (isZh) {
    return {
      loading: '正在加载连接器市场...',
      emptyTitle: '市场暂无连接器',
      emptyDesc: '将连接器模板 JSON 放入挂载目录 marketplace/mcp/ 后刷新即可展示',
      customAdd: '自定义连接器',
      allCategory: '全部',
      noDesc: '暂无描述',
      installAction: '一键添加',
      installedAction: '已安装，点击前往管理',
      noPermission: '请先登录个人账户',
      installNow: '安装到我的账户',
      manageInstalled: '管理已安装',
      installed: '已安装',
      notInstalled: '未安装',
      categoryLabel: '分类',
      transportLabel: '传输协议',
      statusLabel: '当前状态',
      configureTitle: '配置并添加',
      confirmInstall: '确认添加',
      missingRequired: '请填写必填项：',
      installedSuccess: '连接器已安装到我的账户',
      installFailed: '连接器添加失败',
      usageTitle: '使用说明',
      connectionTitle: '接入配置',
      authLabel: '鉴权方式',
      authNone: '免鉴权 / 环境变量',
      commandLabel: '启动命令',
      endpointLabel: '服务地址',
      requiredInputsTitle: '安装参数说明',
      requiredTag: '必填',
      optionalTag: '可选',
      noExtraConfigHint: '开箱即用，无需填写额外密钥或地址，点击即可一键添加',
      installedInfoTitle: '个人连接器状态',
      enabledStateLabel: '服务状态',
      stateEnabled: '已启用',
      stateDisabled: '已停用',
      syncedToolsLabel: '已同步工具',
      toolsUnit: '个工具',
      toolsNotSynced: '尚未同步，首次调用时发现工具',
      unsupportedStdio: '当前平台不支持 stdio 连接器，不会在应用主机启动命令',
    }
  }
  return {
    loading: 'Loading connectors...',
    emptyTitle: 'No connectors in marketplace',
    emptyDesc: 'Place connector template JSON files under marketplace/mcp/ to populate this catalog.',
    customAdd: 'Custom Connector',
    allCategory: 'All',
    noDesc: 'No description',
    installAction: 'Install',
    installedAction: 'Installed — manage',
    noPermission: 'Sign in to your account first',
    installNow: 'Install to My Account',
    manageInstalled: 'Manage Installed',
    installed: 'Installed',
    notInstalled: 'Not installed',
    categoryLabel: 'Category',
    transportLabel: 'Transport',
    statusLabel: 'Status',
    configureTitle: 'Configure & Add',
    confirmInstall: 'Add Connector',
    missingRequired: 'Please fill required field: ',
    installedSuccess: 'Connector added successfully',
    installFailed: 'Failed to add connector',
    usageTitle: 'Usage Instructions',
    connectionTitle: 'Connection Config',
    authLabel: 'Authentication',
    authNone: 'None / Env Vars',
    commandLabel: 'Launch Command',
    endpointLabel: 'Endpoint URL',
    requiredInputsTitle: 'Setup Parameters',
    requiredTag: 'Required',
    optionalTag: 'Optional',
    noExtraConfigHint: 'Ready out of the box — no credentials required for one-click install.',
    installedInfoTitle: 'My Connector Status',
    enabledStateLabel: 'Status',
    stateEnabled: 'Enabled',
    stateDisabled: 'Disabled',
    syncedToolsLabel: 'Synced Tools',
    toolsUnit: 'tools',
    toolsNotSynced: 'Not synced yet',
    unsupportedStdio: 'Stdio connectors are not supported. No commands will run on the application host.',
  }
})

const loading = ref(true)
const marketItems = ref<MarketplaceMCPItem[]>([])
const installedServices = ref<MCPService[]>([])
const selectedCategory = ref<string>(ALL_CATEGORY)
const installingIds = ref<Set<string>>(new Set())
let accountEpoch = 0

// Config dialog state
const configDialogVisible = ref(false)
const submittingConfig = ref(false)
const pendingMcpItem = ref<MarketplaceMCPItem | null>(null)
const configFormValues = reactive<Record<string, string>>({})

// Detail drawer state
const detailVisible = ref(false)
const activeDetail = ref<MarketplaceMCPItem | null>(null)

const activeInstalledService = computed(() =>
  activeDetail.value ? installedFor(activeDetail.value) : undefined,
)
const activeManualInputs = computed(() =>
  activeDetail.value ? getManualMcpInputs(activeDetail.value) : [],
)
const pendingManualInputs = computed(() =>
  pendingMcpItem.value ? getManualMcpInputs(pendingMcpItem.value) : [],
)

function authTypeLabel(item: MarketplaceMCPItem): string {
  const authType = item.auth_config?.auth_type
  if (authType === 'bearer') return 'Bearer Token'
  if (authType === 'api_key') {
    const header = item.auth_config?.api_key_header
    return header ? `API Key (${header})` : 'API Key'
  }
  if (authType === 'oauth') return 'OAuth 2.0'
  return copy.value.authNone
}

function stdioCommandDisplay(item: MarketplaceMCPItem): string {
  if (item.transport_type !== 'stdio' || !item.stdio_config?.command) return ''
  const args = (item.stdio_config.args || []).join(' ')
  return args ? `${item.stdio_config.command} ${args}` : item.stdio_config.command
}

const categories = computed(() => extractCategories(marketItems.value))
const filteredItems = computed(() =>
  filterMarketplaceItems(marketItems.value, selectedCategory.value, props.query),
)

function iconStyle(item: MarketplaceMCPItem) {
  if (item.icon_data_url) return undefined
  const palette = getMarketBadgePalette(item.id || item.title)
  return {
    backgroundColor: palette.bg,
    color: palette.color,
    borderColor: palette.border,
  }
}

function transportLabel(type: string): string {
  if (type === 'http-streamable') return 'HTTP Streamable'
  if (type === 'sse') return 'SSE'
  if (type === 'stdio') return 'Stdio'
  return type || 'MCP'
}

function installedFor(item: MarketplaceMCPItem): MCPService | undefined {
  const installation = personal.rows.value.find((row) => row.marketplace_id === item.id)
  return installation ? installedServices.value.find((svc) => svc.id === installation.mcp_service_id) : undefined
}

function actionTooltip(item: MarketplaceMCPItem): string {
  if (installedFor(item)) return copy.value.installedAction
  if (!canManage.value) return copy.value.noPermission
  return copy.value.installAction
}

function resetFilters() {
  selectedCategory.value = ALL_CATEGORY
  emit('update:query', '')
}

function openDetail(item: MarketplaceMCPItem) {
  activeDetail.value = item
  detailVisible.value = true
}

function goManageInstalled() {
  detailVisible.value = false
  emit('open-installed')
}

async function refreshInstalled() {
  const owner = authStore.currentUserId
  try {
    const [list] = await Promise.all([listMCPServices(), personal.refresh()])
    if (owner === authStore.currentUserId) installedServices.value = Array.isArray(list) ? list : []
  } catch {
    // Keep previous snapshot
  }
}
watch(() => authStore.currentUserId, () => {
  accountEpoch += 1
  installingIds.value = new Set()
  installedServices.value = []
  closeConfigDialog()
  if (authStore.currentUserId) void refreshInstalled()
})
watch(() => personal.rows.value.length, (count) => emit('installed-count', count), { immediate: true })

async function loadAll() {
  loading.value = true
  try {
    const [items] = await Promise.all([listMarketplaceMCP(), refreshInstalled()])
    marketItems.value = items
  } catch {
    marketItems.value = []
  } finally {
    loading.value = false
  }
}

function setInstalling(id: string, busy: boolean) {
  const next = new Set(installingIds.value)
  if (busy) next.add(id)
  else next.delete(id)
  installingIds.value = next
}

function handleActionClick(item: MarketplaceMCPItem) {
  if (installedFor(item)) {
    emit('open-installed')
    return
  }
  handleInstallTrigger(item)
}

function handleInstallTrigger(item: MarketplaceMCPItem) {
  if (!canManage.value || installingIds.value.has(item.id)) return
  if (item.transport_type === 'stdio') {
    MessagePlugin.warning(copy.value.unsupportedStdio)
    return
  }
  const manualFields = getManualMcpInputs(item)
  if (manualFields.length > 0) {
    pendingMcpItem.value = item
    for (const key of Object.keys(configFormValues)) delete configFormValues[key]
    for (const f of manualFields) {
      configFormValues[f.key] = f.default_value || ''
    }
    configDialogVisible.value = true
    return
  }
  const autoInputs = resolveAutoMcpInputs(item, authStore.currentUserId)
  for (const field of item.required_inputs || []) {
    if (field.required && !(autoInputs[field.key] || '').trim()) {
      MessagePlugin.warning(`${copy.value.missingRequired}${field.label}`)
      return
    }
  }
  void doCreateMcp(item, autoInputs)
}

function closeConfigDialog() {
  configDialogVisible.value = false
  pendingMcpItem.value = null
  for (const key of Object.keys(configFormValues)) delete configFormValues[key]
}

async function submitMcpConfigInstall() {
  const item = pendingMcpItem.value
  if (!item) return
  const autoInputs = resolveAutoMcpInputs(item, authStore.currentUserId)
  const mergedInputs: Record<string, string> = { ...autoInputs, ...configFormValues }
  for (const field of item.required_inputs || []) {
    if (field.required && !(mergedInputs[field.key] || '').trim()) {
      MessagePlugin.warning(`${copy.value.missingRequired}${field.label}`)
      return
    }
  }
  submittingConfig.value = true
  try {
    if (await doCreateMcp(item, mergedInputs)) closeConfigDialog()
  } finally {
    submittingConfig.value = false
  }
}

async function doCreateMcp(item: MarketplaceMCPItem, userInputs: Record<string, string>) {
  const owner = authStore.currentUserId
  const epoch = accountEpoch
  setInstalling(item.id, true)
  try {
    const installed = await personal.install(item.id, userInputs)
    if (!installed || epoch !== accountEpoch || owner !== authStore.currentUserId) return false
    await refreshInstalled()
    if (epoch !== accountEpoch || owner !== authStore.currentUserId) return false
    MessagePlugin.success(copy.value.installedSuccess)
    return true
  } catch (err: unknown) {
    if (epoch === accountEpoch && owner === authStore.currentUserId) MessagePlugin.error(err instanceof Error ? err.message : copy.value.installFailed)
    return false
  } finally {
    if (epoch === accountEpoch) setInstalling(item.id, false)
  }
}

onMounted(() => {
  void loadAll()
})

defineExpose({ refresh: loadAll, refreshInstalled })
</script>

<style scoped lang="less">
.market-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.market-loading {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 220px;
}

.market-empty {
  padding: 40px 0;

  &--compact {
    padding: 24px 0;
  }
}

.category-pills {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.category-pill {
  height: 28px;
  padding: 0 12px;
  border: 1px solid transparent;
  border-radius: var(--app-radius-pill, 999px);
  background: transparent;
  color: var(--td-text-color-secondary);
  font: inherit;
  font-size: var(--app-text-sm);
  font-weight: 500;
  cursor: pointer;
  transition: background var(--app-motion-fast), color var(--app-motion-fast), border-color var(--app-motion-fast);

  &:hover {
    color: var(--td-text-color-primary);
    background: var(--td-bg-color-secondarycontainer);
  }

  &[aria-selected='true'] {
    color: var(--td-text-color-primary);
    background: var(--td-bg-color-secondarycontainer);
    border-color: var(--td-component-stroke);
    font-weight: 600;
  }
}

.market-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 256px), 1fr));
  gap: 12px;
}

.market-card {
  position: relative;
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 14px;
  box-sizing: border-box;
  min-width: 0;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md, 10px);
  background: var(--td-bg-color-container);
  cursor: pointer;
  transition: border-color var(--app-motion-fast) ease, box-shadow var(--app-motion-fast) ease;

  &:hover {
    border-color: var(--td-component-border);
    box-shadow:
      0 1px 2px color-mix(in srgb, var(--td-text-color-primary) 4%, transparent),
      0 6px 16px -4px color-mix(in srgb, var(--td-text-color-primary) 7%, transparent);
  }

  &.is-installed {
    border-color: color-mix(in srgb, var(--td-success-color) 28%, var(--td-component-stroke));
  }
}

.market-card__icon {
  width: 40px;
  height: 40px;
  border-radius: 10px;
  border: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-secondarycontainer);
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  overflow: hidden;
  font-size: 16px;
  font-weight: 700;
  user-select: none;

  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  &--lg {
    width: 48px;
    height: 48px;
    border-radius: 12px;
    font-size: 18px;
  }
}

.market-card__body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.market-card__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
}

.market-card__title {
  margin: 0;
  flex: 1;
  min-width: 0;
  font-size: var(--app-text-base);
  font-weight: 600;
  line-height: 20px;
  color: var(--td-text-color-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.market-card__action {
  width: 26px;
  height: 26px;
  padding: 0;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 1px solid var(--td-component-stroke);
  border-radius: 8px;
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  cursor: pointer;
  transition: background var(--app-motion-fast), border-color var(--app-motion-fast), color var(--app-motion-fast);

  &:hover:not(:disabled) {
    background: var(--td-brand-color-light);
    border-color: color-mix(in srgb, var(--td-brand-color) 40%, transparent);
    color: var(--td-brand-color);
  }

  &.is-installed {
    background: color-mix(in srgb, var(--td-success-color) 12%, transparent);
    border-color: color-mix(in srgb, var(--td-success-color) 32%, transparent);
    color: var(--td-success-color);

    &:hover:not(:disabled) {
      background: color-mix(in srgb, var(--td-success-color) 18%, transparent);
      color: var(--td-success-color);
    }
  }

  &:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }
}

.market-card__desc {
  margin: 0;
  font-size: var(--app-text-sm);
  line-height: 18px;
  color: var(--td-text-color-secondary);
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  overflow: hidden;
  min-height: 36px;
}

.market-card__meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 4px;
}

.meta-chip {
  display: inline-flex;
  align-items: center;
  height: 18px;
  padding: 0 6px;
  border-radius: 4px;
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-size: 11px;
  line-height: 1;
}

.meta-text {
  font-size: 11px;
  color: var(--td-text-color-placeholder);
  line-height: 18px;
}

.mcp-config-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.mcp-config-desc {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.mcp-config-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.mcp-config-label {
  font-size: var(--app-text-sm);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.mcp-config-required {
  margin-left: 3px;
  color: var(--td-error-color);
}

.detail-body {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.detail-head {
  display: flex;
  align-items: center;
  gap: 12px;
}

.detail-head-meta {
  min-width: 0;
  flex: 1;
}

.detail-name-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.detail-name {
  font-size: var(--app-text-lg, 16px);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.detail-sub {
  margin-top: 4px;
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.detail-desc {
  margin: 0;
  font-size: var(--app-text-base);
  line-height: 1.6;
  color: var(--td-text-color-secondary);
}

.detail-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.detail-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding-top: 14px;
  border-top: 1px solid var(--td-component-stroke);
}

.detail-section__title {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-secondary);
  letter-spacing: 0.02em;
}

.detail-usage-box {
  padding: 12px 14px;
  border-radius: var(--app-radius-sm, 8px);
  border: 1px solid var(--td-component-stroke);
  background: color-mix(in srgb, var(--td-bg-color-secondarycontainer) 50%, var(--td-bg-color-container));
  font-size: var(--app-text-sm);
  line-height: 1.6;
  color: var(--td-text-color-secondary);
}

.detail-info-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px 14px;
  border-radius: var(--app-radius-sm, 8px);
  border: 1px solid var(--td-component-stroke);
  background: color-mix(in srgb, var(--td-bg-color-secondarycontainer) 45%, var(--td-bg-color-container));
}

.detail-info-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  font-size: var(--app-text-sm);

  &--block {
    flex-direction: column;
    align-items: stretch;
    gap: 6px;
  }
}

.detail-info-label {
  color: var(--td-text-color-secondary);
  flex-shrink: 0;
}

.detail-info-value {
  color: var(--td-text-color-primary);
  font-weight: 500;
  text-align: right;
}

.detail-code {
  display: block;
  padding: 6px 10px;
  border-radius: 6px;
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-stroke);
  font-size: 12px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  color: var(--td-text-color-primary);
  word-break: break-all;
}

.detail-inputs-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.detail-input-item {
  padding: 10px 12px;
  border-radius: var(--app-radius-sm, 8px);
  border: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-container);
}

.detail-input-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.detail-input-name {
  font-size: var(--app-text-sm);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.detail-input-hint {
  margin-top: 4px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  line-height: 1.5;
}

.detail-ready-hint {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--app-text-sm);
  color: var(--td-success-color);
}

.detail-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
