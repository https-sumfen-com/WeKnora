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
        <!-- 精选技能区（无搜索且在全部分类时展示） -->
        <section v-if="showFeaturedSection" class="market-section">
          <div class="market-section-header">
            <h3 class="market-section-title">{{ copy.featuredTitle }}</h3>
          </div>
          <div class="market-grid market-grid--featured">
            <article
              v-for="item in featuredItems"
              :key="'feat-' + item.id"
              class="market-card market-card--featured"
              :class="{ 'is-installed': usableFor(item) }"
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
                        'is-installed': usableFor(item),
                        'is-loading': installingIds.has(item.id),
                      }"
                      :disabled="installingIds.has(item.id) || (!canManage && !installedFor(item))"
                      :aria-label="actionTooltip(item)"
                      @click.stop="handleActionClick(item)"
                    >
                      <t-loading v-if="installingIds.has(item.id)" size="12px" />
                      <t-icon v-else-if="installedFor(item)" :name="usableFor(item) ? 'check' : 'time'" size="14px" />
                      <t-icon v-else name="add" size="15px" />
                    </button>
                  </t-tooltip>
                </div>
                <p class="market-card__desc" :title="item.description">{{ item.description || copy.noDesc }}</p>
                <div class="market-card__meta">
                  <span v-if="item.category" class="meta-chip">{{ item.category }}</span>
                  <span v-if="item.version" class="meta-text">v{{ item.version }}</span>
                  <span v-if="item.has_scripts" class="meta-text">{{ copy.withScripts }}</span>
                  <span v-if="installedFor(item)" class="meta-text" role="status">{{ statusFor(item) }}</span>
                </div>
              </div>
            </article>
          </div>
        </section>

        <!-- 分类筛选 + 全部技能网格 -->
        <section class="market-section">
          <div class="market-section-header">
            <h3 class="market-section-title">{{ copy.recommendTitle }}</h3>
          </div>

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
              :class="{ 'is-installed': usableFor(item) }"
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
                        'is-installed': usableFor(item),
                        'is-loading': installingIds.has(item.id),
                      }"
                      :disabled="installingIds.has(item.id) || (!canManage && !installedFor(item))"
                      :aria-label="actionTooltip(item)"
                      @click.stop="handleActionClick(item)"
                    >
                      <t-loading v-if="installingIds.has(item.id)" size="12px" />
                      <t-icon v-else-if="installedFor(item)" :name="usableFor(item) ? 'check' : 'time'" size="14px" />
                      <t-icon v-else name="add" size="15px" />
                    </button>
                  </t-tooltip>
                </div>
                <p class="market-card__desc" :title="item.description">{{ item.description || copy.noDesc }}</p>
                <div class="market-card__meta">
                  <span v-if="item.category" class="meta-chip">{{ item.category }}</span>
                  <span v-if="item.version" class="meta-text">v{{ item.version }}</span>
                  <span v-if="item.has_scripts" class="meta-text">{{ copy.withScripts }}</span>
                  <span v-if="installedFor(item)" class="meta-text" role="status">{{ statusFor(item) }}</span>
                </div>
              </div>
            </article>
          </div>
        </section>
      </template>
    </template>

    <!-- 技能详情抽屉 -->
    <t-drawer
      v-model:visible="detailVisible"
      :header="activeDetail?.title || ''"
      size="min(580px, 92vw)"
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
              <t-tag v-if="installedFor(activeDetail)" :theme="usableFor(activeDetail) ? 'success' : 'default'" size="small" variant="light">
                {{ statusFor(activeDetail) }}
              </t-tag>
              <t-tag v-else theme="default" size="small" variant="light">
                {{ copy.notInstalled }}
              </t-tag>
            </div>
            <div class="detail-sub">
              <span>{{ activeDetail.skill_name }}</span>
              <span v-if="activeDetail.version">· v{{ activeDetail.version }}</span>
              <span v-if="activeDetail.author">· {{ activeDetail.author }}</span>
              <span v-if="activeDetail.category">· {{ activeDetail.category }}</span>
            </div>
          </div>
        </div>

        <div v-if="activeDetail.tags.length > 0" class="detail-tags">
          <t-tag v-for="tag in activeDetail.tags" :key="tag" size="small" variant="light">
            {{ tag }}
          </t-tag>
        </div>

        <!-- 已安装沙箱概览 -->
        <div v-if="activeInstalledCatalog" class="detail-section detail-section--compact">
          <div class="detail-section__title">{{ copy.installStatusTitle }}</div>
          <span class="detail-chip" role="status">{{ statusFor(activeDetail) }}</span>
        </div>

        <!-- 包含文件 -->
        <div v-if="activeDetailFiles.length > 0" class="detail-section detail-section--compact">
          <div class="detail-section__title">
            {{ copy.bundleFilesLabel }} ({{ activeDetailFiles.length }})
          </div>
          <div class="detail-chips">
            <span v-for="file in activeDetailFiles" :key="file" class="detail-chip">
              <t-icon name="file-code" size="13px" />
              <span>{{ file }}</span>
            </span>
          </div>
        </div>

        <!-- 技能完整说明（SKILL.md 渲染） -->
        <div class="detail-section">
          <div class="detail-section__title">{{ copy.docTitle }}</div>
          <div v-if="detailLoading" class="detail-doc-loading">
            <t-loading size="small" :text="copy.loadingDoc" />
          </div>
          <div
            v-else-if="activeDetailHtml"
            class="detail-markdown"
            v-html="activeDetailHtml"
          />
          <p v-else class="detail-desc">{{ activeDetail.description || copy.noDesc }}</p>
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
            @click="handleInstall(activeDetail)"
          >
            {{ copy.installNow }}
          </t-button>
        </div>
      </template>
    </t-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import EmptyState from '@/components/EmptyState.vue'
import { useAuthStore } from '@/stores/auth'
import { usePersonalMarketplace } from './usePersonalMarketplace'
import { personalSkillBusy, personalSkillUsable, personalSkillStatus } from './personalInstallHelpers'
import type { PersonalMarketplaceInstall } from '@/api/personal-marketplace'
import {
  getMarketplaceSkillDetail,
  listMarketplaceSkills,
  type MarketplaceSkillDetail,
  type MarketplaceSkillItem,
} from './marketplaceApi'
import {
  ALL_CATEGORY,
  extractCategories,
  filterMarketplaceItems,
  getMarketBadgePalette,
  getMarketInitial,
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
const personal = usePersonalMarketplace('skill')
const canManage = computed(() => Boolean(authStore.currentUserId))

const copy = computed(() => {
  const isZh = !locale.value || locale.value.toLowerCase().startsWith('zh')
  if (isZh) {
    return {
      loading: '正在加载技能市场...',
      emptyTitle: '市场暂无技能',
      emptyDesc: '将技能目录或 zip 包放入挂载目录 marketplace/skills/ 后刷新即可展示',
      customAdd: '自定义添加技能',
      featuredTitle: '精选技能',
      recommendTitle: '全部技能',
      allCategory: '全部',
      noDesc: '暂无描述',
      withScripts: '含脚本',
      installAction: '安装到我的账户',
      installedAction: '已安装，点击前往管理',
      noPermission: '请先登录个人账户',
      installNow: '安装到我的账户',
      personalInstalled: '已安装到我的账户 · 由平台提供沙箱',
      manageInstalled: '管理已安装',
      installed: '已安装',
      notInstalled: '未安装',
      categoryLabel: '分类',
      scriptsLabel: '包含执行脚本',
      statusLabel: '当前状态',
      yes: '是',
      no: '否',
      sandboxDialogTitle: '选择要安装到的沙箱',
      sandboxDialogDesc: '技能已登记到空间目录，请选择需要同步安装到的沙箱环境：',
      sandboxConfirm: '确认安装',
      skipSandbox: '暂不装入沙箱',
      registeredNoSandbox: '技能已添加到空间目录；当前未配置沙箱，可前往设置配置沙箱后再安装',
      installedSuccess: '技能安装成功',
      registeredSuccess: '技能已添加到空间目录',
      installFailed: '技能安装失败',
      docTitle: '技能详细介绍 (SKILL.md)',
      loadingDoc: '加载技能说明...',
      bundleFilesLabel: '技能包文件',
      installStatusTitle: '个人安装状态',
      registeredNotInSandbox: '已添加到空间目录，尚未装入沙箱',
    }
  }
  return {
    loading: 'Loading skill marketplace...',
    emptyTitle: 'No skills in marketplace',
    emptyDesc: 'Place skill folders or zip bundles under marketplace/skills/ to populate this catalog.',
    customAdd: 'Add Custom Skill',
    featuredTitle: 'Featured Skills',
    recommendTitle: 'All Skills',
    allCategory: 'All',
    noDesc: 'No description',
    withScripts: 'Scripts',
    installAction: 'Install to my account',
    installedAction: 'Installed — manage',
    noPermission: 'Sign in to your account first',
    installNow: 'Install to My Account',
    personalInstalled: 'Installed for my account · platform-managed runtime',
    manageInstalled: 'Manage Installed',
    installed: 'Installed',
    notInstalled: 'Not installed',
    categoryLabel: 'Category',
    scriptsLabel: 'Includes scripts',
    statusLabel: 'Status',
    yes: 'Yes',
    no: 'No',
    sandboxDialogTitle: 'Install to Sandboxes',
    sandboxDialogDesc: 'Skill registered in workspace catalog. Select target sandboxes to install into:',
    sandboxConfirm: 'Install',
    skipSandbox: 'Later',
    registeredNoSandbox: 'Skill registered in catalog. Configure a sandbox in Settings to run scripts.',
    installedSuccess: 'Skill installed successfully',
    registeredSuccess: 'Skill added to workspace catalog',
    installFailed: 'Failed to install skill',
    docTitle: 'Skill Guide (SKILL.md)',
    loadingDoc: 'Loading guide...',
    bundleFilesLabel: 'Bundle Files',
    installStatusTitle: 'Personal Installation',
    registeredNotInSandbox: 'Registered in workspace catalog, not installed to any sandbox yet',
  }
})

const loading = ref(true)
const marketItems = ref<MarketplaceSkillItem[]>([])
const selectedCategory = ref<string>(ALL_CATEGORY)
const installingIds = ref<Set<string>>(new Set())
watch(() => authStore.currentUserId, () => { installingIds.value = new Set() })


// Detail drawer state
const detailVisible = ref(false)
const activeDetail = ref<MarketplaceSkillItem | null>(null)
const detailLoading = ref(false)
const detailCache = ref<Record<string, MarketplaceSkillDetail>>({})

const activeInstalledCatalog = computed(() =>
  activeDetail.value ? installedFor(activeDetail.value) : undefined,
)

const activeDetailData = computed(() =>
  activeDetail.value ? detailCache.value[activeDetail.value.id] : undefined,
)

const activeDetailFiles = computed(() => activeDetailData.value?.files ?? [])

const activeDetailHtml = computed(() => {
  const md = activeDetailData.value?.markdown
  if (!md) return ''
  const raw = marked.parse(md, { async: false, gfm: true, breaks: true }) as string
  return DOMPurify.sanitize(raw)
})

const categories = computed(() => extractCategories(marketItems.value))
const featuredItems = computed(() => marketItems.value.filter((i) => i.featured))
const showFeaturedSection = computed(
  () => featuredItems.value.length > 0 && selectedCategory.value === ALL_CATEGORY && !props.query.trim(),
)
const filteredItems = computed(() =>
  filterMarketplaceItems(marketItems.value, selectedCategory.value, props.query),
)

function iconStyle(item: MarketplaceSkillItem) {
  if (item.icon_data_url) return undefined
  const palette = getMarketBadgePalette(item.id || item.title)
  return {
    backgroundColor: palette.bg,
    color: palette.color,
    borderColor: palette.border,
  }
}

function installedFor(item: MarketplaceSkillItem): PersonalMarketplaceInstall | undefined {
  return personal.rows.value.find((row) => row.marketplace_id === item.id)
}

function usableFor(item: MarketplaceSkillItem): boolean {
  const installed = installedFor(item)
  return Boolean(installed && personalSkillUsable(installed))
}

function statusFor(item: MarketplaceSkillItem): string {
  const installed = installedFor(item)
  return installed ? personalSkillStatus(installed, !locale.value || locale.value.toLowerCase().startsWith('zh')) : copy.value.notInstalled
}

function actionTooltip(item: MarketplaceSkillItem): string {
  if (installedFor(item)) return statusFor(item) + ' · ' + copy.value.manageInstalled
  if (!canManage.value) return copy.value.noPermission
  return copy.value.installAction
}

function resetFilters() {
  selectedCategory.value = ALL_CATEGORY
  emit('update:query', '')
}

async function openDetail(item: MarketplaceSkillItem) {
  activeDetail.value = item
  detailVisible.value = true
  if (detailCache.value[item.id]) return
  detailLoading.value = true
  try {
    const detail = await getMarketplaceSkillDetail(item.id)
    if (detail) {
      detailCache.value = { ...detailCache.value, [item.id]: detail }
    }
  } catch {
    // Fallback to short description silently
  } finally {
    detailLoading.value = false
  }
}

function goManageInstalled() {
  detailVisible.value = false
  emit('open-installed')
}

async function refreshInstalled() {
  await personal.refresh()
}
watch(() => personal.rows.value.length, (count) => emit('installed-count', count), { immediate: true })

async function loadAll() {
  loading.value = true
  try {
    const [items] = await Promise.all([listMarketplaceSkills(), refreshInstalled()])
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

function handleActionClick(item: MarketplaceSkillItem) {
  if (installedFor(item)) {
    emit('open-installed')
    return
  }
  void handleInstall(item)
}

async function handleInstall(item: MarketplaceSkillItem) {
  if (!canManage.value || installingIds.value.has(item.id)) return
  const owner = authStore.currentUserId
  setInstalling(item.id, true)
  try {
    const installed = await personal.install(item.id)
    if (!installed) return
    if (personalSkillBusy(installed)) {
      MessagePlugin.info(!locale.value || locale.value.toLowerCase().startsWith('zh') ? '已提交安装，请在“我的技能”查看进度；成功后才可在对话中 @ 使用。' : 'Installation queued. Check My Skills for progress before using it in chat.')
    } else {
      MessagePlugin.success(copy.value.installedSuccess)
    }
  } catch (err: unknown) {
    if (owner === authStore.currentUserId) MessagePlugin.error(err instanceof Error ? err.message : copy.value.installFailed)
  } finally {
    if (owner === authStore.currentUserId) setInstalling(item.id, false)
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
  gap: 20px;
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

.market-section {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.market-section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.market-section-title {
  margin: 0;
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--td-text-color-primary);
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
  transition: border-color var(--app-motion-fast) ease, box-shadow var(--app-motion-fast) ease, background var(--app-motion-fast) ease;

  &:hover {
    border-color: var(--td-component-border);
    box-shadow:
      0 1px 2px color-mix(in srgb, var(--td-text-color-primary) 4%, transparent),
      0 6px 16px -4px color-mix(in srgb, var(--td-text-color-primary) 7%, transparent);
  }

  &--featured {
    background: linear-gradient(
      180deg,
      color-mix(in srgb, var(--td-brand-color) 3%, var(--td-bg-color-container)) 0%,
      var(--td-bg-color-container) 100%
    );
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

.sandbox-picker-hint {
  margin: 0 0 12px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.sandbox-picker-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.sandbox-picker-item {
  display: flex;
  align-items: center;
  padding: 8px 10px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
}

.sandbox-picker-name {
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.sandbox-picker-type {
  margin-left: 8px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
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

  &--compact {
    gap: 6px;
  }
}

.detail-section__title {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-secondary);
  letter-spacing: 0.02em;
}

.detail-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.detail-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 8px;
  border-radius: 6px;
  background: var(--td-bg-color-secondarycontainer);
  border: 1px solid var(--td-component-stroke);
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;

  &--success {
    font-family: inherit;
    color: var(--td-success-color);
    background: color-mix(in srgb, var(--td-success-color) 10%, transparent);
    border-color: color-mix(in srgb, var(--td-success-color) 25%, transparent);
  }
}

.detail-muted {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.detail-doc-loading {
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 28px 0;
}

.detail-markdown {
  padding: 14px 16px;
  border-radius: var(--app-radius-md, 10px);
  border: 1px solid var(--td-component-stroke);
  background: color-mix(in srgb, var(--td-bg-color-secondarycontainer) 45%, var(--td-bg-color-container));
  font-size: var(--app-text-sm);
  line-height: 1.65;
  color: var(--td-text-color-primary);
  word-break: break-word;

  :deep(h1) {
    margin: 0 0 10px;
    font-size: 16px;
    font-weight: 600;
    line-height: 1.4;
    color: var(--td-text-color-primary);
  }

  :deep(h2) {
    margin: 16px 0 8px;
    padding-bottom: 4px;
    font-size: 14px;
    font-weight: 600;
    color: var(--td-text-color-primary);
    border-bottom: 1px solid color-mix(in srgb, var(--td-component-stroke) 70%, transparent);
  }

  :deep(h3) {
    margin: 12px 0 6px;
    font-size: 13px;
    font-weight: 600;
    color: var(--td-text-color-primary);
  }

  :deep(p) {
    margin: 0 0 8px;
    color: var(--td-text-color-secondary);
  }

  :deep(ul),
  :deep(ol) {
    margin: 0 0 10px;
    padding-left: 18px;
    color: var(--td-text-color-secondary);
  }

  :deep(li) {
    margin-bottom: 4px;
  }

  :deep(code) {
    padding: 1px 5px;
    border-radius: 4px;
    background: var(--td-bg-color-secondarycontainer);
    font-size: 12px;
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  }

  :deep(pre) {
    margin: 8px 0;
    padding: 10px 12px;
    border-radius: 6px;
    background: var(--td-bg-color-secondarycontainer);
    overflow-x: auto;

    code {
      padding: 0;
      background: transparent;
    }
  }

  :deep(table) {
    width: 100%;
    border-collapse: collapse;
    margin: 8px 0;
    font-size: 12px;

    th,
    td {
      padding: 6px 8px;
      border: 1px solid var(--td-component-stroke);
      text-align: left;
    }

    th {
      background: var(--td-bg-color-secondarycontainer);
      font-weight: 600;
    }
  }
}

.detail-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
