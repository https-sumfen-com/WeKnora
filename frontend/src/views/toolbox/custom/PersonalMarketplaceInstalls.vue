<script setup lang="ts">
import { computed, ref, watch, onScopeDispose } from 'vue'
import { DialogPlugin, MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { useAuthStore } from '@/stores/auth'
import { usePersonalMarketplace } from './usePersonalMarketplace'
import type { PersonalMarketplaceInstall, PersonalMarketplaceKind } from '@/api/personal-marketplace'
import { getPersonalSkillFiles, getPersonalSkillFile, getPersonalInstruction } from '@/api/personal-marketplace'
import {
  listMarketplaceMCP,
  listMarketplaceSkills,
  type MarketplaceMCPItem,
  type MarketplaceSkillItem,
} from './marketplaceApi'
import { getMarketBadgePalette, getMarketInitial } from './marketplaceHelpers'
import {
  indexMarketplaceMCP,
  indexMarketplaceSkills,
  resolvePersonalDisplayName,
  resolvePersonalIconDataUrl,
  resolvePersonalMcpItem,
  resolvePersonalSkillItem,
  personalSkillBusy,
  personalSkillUsable,
  personalSkillStatus,
  personalPreviewVersion,
} from './personalInstallHelpers'

const props = defineProps<{ kind: PersonalMarketplaceKind }>()
const emit = defineEmits<{ count: [number] }>()
const { locale } = useI18n()
const auth = useAuthStore()
const isZh = computed(() => !locale.value || locale.value.toLowerCase().startsWith('zh'))
const personal = usePersonalMarketplace(() => props.kind)
watch(() => personal.rows.value.length, (count) => emit('count', count), { immediate: true })

const skillMarketMap = ref<Map<string, MarketplaceSkillItem>>(new Map())
const mcpMarketMap = ref<Map<string, MarketplaceMCPItem>>(new Map())
const detailCache = ref<Record<string, {markdown: string; files: string[]}>>({})
const previewVisible = ref(false)
const activeRow = ref<PersonalMarketplaceInstall | null>(null)
const detailLoading = ref(false)
const detailError = ref('')
const taskBusy = ref('')
const selectedFile = ref('')
const selectedContent = ref('')
let fileSeq = 0
let taskSeq = 0

let marketLoadSeq = 0
let detailLoadSeq = 0

async function loadMarketMetadata(kind: PersonalMarketplaceKind) {
  const seq = ++marketLoadSeq
  try {
    if (kind === 'skill') {
      const items = await listMarketplaceSkills()
      if (seq === marketLoadSeq) skillMarketMap.value = indexMarketplaceSkills(items)
    } else {
      const items = await listMarketplaceMCP()
      if (seq === marketLoadSeq) mcpMarketMap.value = indexMarketplaceMCP(items)
    }
  } catch {
    // Keep graceful fallback to row.name / row.description when marketplace metadata is unavailable
  }
}

watch(
  () => props.kind,
  (kind) => {
    detailLoadSeq += 1
    fileSeq += 1
    taskSeq += 1
    taskBusy.value = ''
    previewVisible.value = false
    activeRow.value = null
    void loadMarketMetadata(kind)
  },
  { immediate: true },
)

watch(
  () => auth.currentUserId,
  () => {
    detailLoadSeq += 1
    fileSeq += 1
    taskSeq += 1
    taskBusy.value = ''
    detailCache.value = {}
    detailLoading.value = false
    detailError.value = ''
    selectedFile.value = ''
    selectedContent.value = ''
    previewVisible.value = false
    activeRow.value = null
  },
)

watch(() => personal.rows.value, (rows) => {
  if (!activeRow.value) return
  const latest = rows.find(row => row.id === activeRow.value?.id)
  if (!latest) { previewVisible.value = false; activeRow.value = null; return }
  const changed = personalPreviewVersion(latest) !== personalPreviewVersion(activeRow.value)
  activeRow.value = latest
  if (changed && previewVisible.value) void openPreview(latest)
})

onScopeDispose(() => { marketLoadSeq += 1; detailLoadSeq += 1; fileSeq += 1; taskSeq += 1 })

const copy = computed(() => {
  if (isZh.value) {
    return {
      hint: '仅显示你主动安装的资源。沙箱由平台提供，凭据和运行按账户隔离。',
      empty: '尚未安装，请返回市场选择',
      preview: '预览',
      uninstall: '卸载',
      close: '关闭',
      installed: '已安装',
      installStatusTitle: '安装状态',
      personalInstalled: '已安装到我的账户',
      bundleFilesLabel: '包含文件',
      docTitle: '技能说明',
      loadingDoc: '正在加载技能说明...',
      usageTitle: '使用说明',
      configTitle: '接入配置概览',
      transportLabel: '传输协议',
      endpointLabel: '服务地址',
      noDesc: '暂无说明',
    }
  }
  return {
    hint: 'Only resources installed by you. Runtime and credentials are isolated by account.',
    empty: 'Nothing installed. Choose a resource from the marketplace.',
    preview: 'Preview',
    uninstall: 'Uninstall',
    close: 'Close',
    installed: 'Installed',
    installStatusTitle: 'Installation Status',
    personalInstalled: 'Installed to my account',
    bundleFilesLabel: 'Included Files',
    docTitle: 'Skill Documentation',
    loadingDoc: 'Loading skill documentation...',
    usageTitle: 'Usage Instructions',
    configTitle: 'Connection Overview',
    transportLabel: 'Transport',
    endpointLabel: 'Endpoint',
    noDesc: 'No description provided.',
  }
})

function displayTitle(row: PersonalMarketplaceInstall): string {
  return resolvePersonalDisplayName(row, skillMarketMap.value, mcpMarketMap.value)
}

function titleTooltip(row: PersonalMarketplaceInstall): string {
  const title = displayTitle(row)
  return title !== row.name ? `${title} (${row.name})` : title
}

function iconDataUrl(row: PersonalMarketplaceInstall): string | undefined {
  return resolvePersonalIconDataUrl(row, skillMarketMap.value, mcpMarketMap.value)
}

function iconStyle(row: PersonalMarketplaceInstall) {
  if (iconDataUrl(row)) return {}
  const palette = getMarketBadgePalette(row.marketplace_id || row.name)
  return { background: palette.bg, color: palette.color, borderColor: palette.border }
}

function matchedSkill(row: PersonalMarketplaceInstall | null): MarketplaceSkillItem | undefined {
  if (!row || row.kind !== 'skill') return undefined
  return resolvePersonalSkillItem(row, skillMarketMap.value)
}

function matchedMcp(row: PersonalMarketplaceInstall | null): MarketplaceMCPItem | undefined {
  if (!row || row.kind !== 'mcp') return undefined
  return resolvePersonalMcpItem(row, mcpMarketMap.value)
}

function rowCategory(row: PersonalMarketplaceInstall): string {
  if (row.kind === 'skill') return matchedSkill(row)?.category || ''
  return matchedMcp(row)?.category || ''
}

function rowDescription(row: PersonalMarketplaceInstall): string {
  const matched = row.kind === 'skill' ? matchedSkill(row) : matchedMcp(row)
  return row.description || matched?.description || copy.value.noDesc
}

const activeSkillItem = computed(() => matchedSkill(activeRow.value))
const activeMcpItem = computed(() => matchedMcp(activeRow.value))

const activeTags = computed(() => {
  if (!activeRow.value) return []
  return activeRow.value.kind === 'skill'
    ? (activeSkillItem.value?.tags || [])
    : (activeMcpItem.value?.tags || [])
})

const activeAuthor = computed(() => {
  if (!activeRow.value) return ''
  return activeRow.value.kind === 'skill'
    ? (activeSkillItem.value?.author || '')
    : (activeMcpItem.value?.author || '')
})

const activeCategory = computed(() => (activeRow.value ? rowCategory(activeRow.value) : ''))

function detailKey(row: PersonalMarketplaceInstall) { return personalPreviewVersion(row) || row.marketplace_id }

const activeDetailFiles = computed(() => {
  if (!activeRow.value || activeRow.value.kind !== 'skill') return []
  return detailCache.value[detailKey(activeRow.value)]?.files ?? []
})

const activeDetailHtml = computed(() => {
  if (!activeRow.value || activeRow.value.kind !== 'skill') return ''
  const raw = detailCache.value[detailKey(activeRow.value)]?.markdown?.trim()
  if (!raw) return ''
  const rendered = marked.parse(raw, { async: false }) as string
  return DOMPurify.sanitize(rendered)
})

async function openPreview(row: PersonalMarketplaceInstall) {
  fileSeq += 1
  activeRow.value = row
  previewVisible.value = true
  if (row.kind !== 'skill') return
  const marketId = row.marketplace_id
  const key = detailKey(row)
  selectedFile.value = ''
  selectedContent.value = ''
  detailError.value = ''
  if (!marketId || detailCache.value[key]) return
  const seq = ++detailLoadSeq
  detailLoading.value = true
  try {
    const version = personalPreviewVersion(row)
    const detail = version
      ? {markdown: await getPersonalSkillFile(version, 'SKILL.md'), files: await getPersonalSkillFiles(version)}
      : await getPersonalInstruction(marketId)
    if (seq === detailLoadSeq && detail) {
      detailCache.value = { ...detailCache.value, [key]: detail }
    }
  } catch (error: unknown) {
    if (seq === detailLoadSeq) detailError.value = error instanceof Error ? error.message : 'Unable to load private skill snapshot'
  } finally {
    if (seq === detailLoadSeq) detailLoading.value = false
  }
}

async function previewFile(row: PersonalMarketplaceInstall, name: string) {
  const version = personalPreviewVersion(row)
  if (!version) return
  const owner = auth.currentUserId
  const seq = ++fileSeq
  selectedFile.value = name
  selectedContent.value = ''
  try {
    const content = await getPersonalSkillFile(version, name)
    if (seq === fileSeq && owner === auth.currentUserId && activeRow.value?.id === row.id) selectedContent.value = content
  } catch (error: unknown) {
    if (seq === fileSeq && owner === auth.currentUserId) selectedContent.value = error instanceof Error ? error.message : 'Preview unavailable'
  }
}

async function controlTask(row: PersonalMarketplaceInstall, action: 'cancel' | 'retry') {
  if (!row.build_task || taskBusy.value) return
  const owner = auth.currentUserId
  const seq = ++taskSeq
  taskBusy.value = row.id
  try {
    await personal.taskAction(row.build_task.id, action)
  } catch (error: unknown) {
    if (owner === auth.currentUserId) MessagePlugin.error(error instanceof Error ? error.message : 'Task update failed')
  } finally { if (seq === taskSeq) taskBusy.value = '' }
}

async function updateSkill(row: PersonalMarketplaceInstall) {
  if (taskBusy.value) return
  const owner = auth.currentUserId
  const seq = ++taskSeq
  taskBusy.value = row.id
  try {
    const result = await personal.install(row.marketplace_id)
    if (result) MessagePlugin.info(personalSkillBusy(result) ? (isZh.value ? '已提交更新，原版本继续可用' : 'Update queued; previous version remains available') : (isZh.value ? '已是当前版本' : 'Already up to date'))
  } catch (error: unknown) { if (owner === auth.currentUserId) MessagePlugin.error(error instanceof Error ? error.message : 'Update failed') }
  finally { if (seq === taskSeq) taskBusy.value = '' }
}

function uninstall(row: PersonalMarketplaceInstall) {
  const owner = auth.currentUserId
  const kind = props.kind
  const label = displayTitle(row)
  const dialog = DialogPlugin.confirm({
    header: isZh.value ? '卸载个人资源' : 'Uninstall Personal Resource',
    body: isZh.value
      ? `仅从你的账户卸载「${label}」，不会影响其他用户或删除历史产物。`
      : `Uninstall "${label}" from your account only. Other users and existing artifacts are not affected.`,
    onConfirm: async () => {
      if (owner !== auth.currentUserId || kind !== props.kind) {
        dialog.hide()
        return
      }
      try {
        await personal.uninstall(row.marketplace_id)
        if (owner !== auth.currentUserId) { dialog.hide(); return }
        if (activeRow.value?.id === row.id) {
          previewVisible.value = false
          activeRow.value = null
        }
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
    <p class="personal-installs__hint">{{ copy.hint }}</p>
    <p v-if="personal.error?.value" role="alert">{{ personal.error.value }}</p>
    <t-loading v-if="personal.loading.value" />
    <t-empty v-else-if="personal.rows.value.length === 0" :description="copy.empty" />
    <article
      v-for="row in personal.rows.value"
      :key="row.id"
      class="personal-installs__row"
      role="button"
      tabindex="0"
      @click="openPreview(row)"
      @keydown.enter.self.prevent="openPreview(row)"
    >
      <div class="personal-installs__left">
        <div class="personal-installs__icon" :style="iconStyle(row)">
          <img v-if="iconDataUrl(row)" :src="iconDataUrl(row)" :alt="displayTitle(row)" />
          <span v-else>{{ getMarketInitial(displayTitle(row)) }}</span>
        </div>
        <div class="personal-installs__info">
          <div class="personal-installs__title-row">
            <h3 class="personal-installs__name" :title="titleTooltip(row)">{{ displayTitle(row) }}</h3>
            <span v-if="rowCategory(row)" class="personal-installs__chip">{{ rowCategory(row) }}</span>
            <span v-if="row.version" class="personal-installs__version">v{{ row.version }}</span>
          </div>
          <p class="personal-installs__desc">{{ rowDescription(row) }}</p>
          <p role="status">{{ personalSkillStatus(row, isZh) }}</p>
          <p v-if="row.build_task?.error_message" role="alert">{{ row.build_task.error_message }}</p>
        </div>
      </div>

      <div class="personal-installs__actions">
        <t-button variant="outline" @click.stop="openPreview(row)">
          {{ copy.preview }}
        </t-button>
        <t-button theme="danger" variant="outline" @click.stop="uninstall(row)">
          {{ copy.uninstall }}
        </t-button>
      </div>
    </article>

    <!-- 已安装资源预览抽屉 -->
    <t-drawer
      v-model:visible="previewVisible"
      :header="activeRow ? displayTitle(activeRow) : ''"
      size="min(580px, 92vw)"
      :footer="true"
    >
      <div v-if="activeRow" class="detail-body">
        <div class="detail-head">
          <div class="personal-installs__icon personal-installs__icon--lg" :style="iconStyle(activeRow)">
            <img v-if="iconDataUrl(activeRow)" :src="iconDataUrl(activeRow)" :alt="displayTitle(activeRow)" />
            <span v-else>{{ getMarketInitial(displayTitle(activeRow)) }}</span>
          </div>
          <div class="detail-head-meta">
            <div class="detail-name-row">
              <span class="detail-name">{{ displayTitle(activeRow) }}</span>
              <t-tag :theme="personalSkillUsable(activeRow) ? 'success' : 'default'" size="small" variant="light">
                {{ personalSkillStatus(activeRow, isZh) }}
              </t-tag>
            </div>
            <div class="detail-sub">
              <span>{{ activeRow.name }}</span>
              <span v-if="activeRow.version">· v{{ activeRow.version }}</span>
              <span v-if="activeAuthor">· {{ activeAuthor }}</span>
              <span v-if="activeCategory">· {{ activeCategory }}</span>
            </div>
          </div>
        </div>

        <div v-if="activeTags.length > 0" class="detail-tags">
          <t-tag v-for="tag in activeTags" :key="tag" size="small" variant="light">
            {{ tag }}
          </t-tag>
        </div>

        <div class="detail-section detail-section--compact">
          <div class="detail-section__title">{{ copy.installStatusTitle }}</div>
          <div class="detail-chips">
            <span class="detail-chip" role="status">{{ personalSkillStatus(activeRow, isZh) }}</span>
          </div>
          <p v-if="activeRow.build_task?.error_message" role="alert">{{ activeRow.build_task.error_message }}</p>
          <t-button v-if="personalSkillBusy(activeRow)" :loading="taskBusy === activeRow.id" variant="outline" @click="controlTask(activeRow, 'cancel')">{{ isZh ? '取消安装' : 'Cancel installation' }}</t-button>
          <t-button v-if="activeRow.build_task && ['failed', 'cancelled'].includes(activeRow.build_task.status) && activeRow.build_task.attempts < 3 && activeRow.build_task.error_code !== 'cleanup_pending'" :loading="taskBusy === activeRow.id" variant="outline" @click="controlTask(activeRow, 'retry')">{{ isZh ? '重试安装' : 'Retry installation' }}</t-button>
          <t-button v-if="activeRow.kind === 'skill' && personalSkillUsable(activeRow) && !personalSkillBusy(activeRow)" :loading="taskBusy === activeRow.id" variant="outline" @click="updateSkill(activeRow)">{{ isZh ? '检查市场更新' : 'Check for updates' }}</t-button>
        </div>

        <!-- 技能详情预览 -->
        <template v-if="activeRow.kind === 'skill'">
          <div v-if="activeDetailFiles.length > 0" class="detail-section detail-section--compact">
            <div class="detail-section__title">
              {{ copy.bundleFilesLabel }} ({{ activeDetailFiles.length }})
            </div>
            <div class="detail-chips">
              <button v-for="file in activeDetailFiles" :key="file" type="button" class="detail-chip" @click="previewFile(activeRow, file)">
                <t-icon name="file-code" size="13px" />
                <span>{{ file }}</span>
              </button>
            </div>
            <div v-if="selectedFile"><h4>{{ selectedFile }}</h4><pre class="personal-file-preview">{{ selectedContent }}</pre></div>
          </div>

          <div class="detail-section">
            <div class="detail-section__title">{{ copy.docTitle }}</div>
            <p v-if="detailError" role="alert">{{ detailError }}</p>
            <div v-if="detailLoading" class="detail-doc-loading">
              <t-loading size="small" :text="copy.loadingDoc" />
            </div>
            <div
              v-else-if="activeDetailHtml"
              class="detail-markdown"
              v-html="activeDetailHtml"
            />
            <p v-else class="detail-desc">{{ rowDescription(activeRow) }}</p>
          </div>
        </template>

        <!-- 连接器详情预览 -->
        <template v-else>
          <p class="detail-desc">{{ rowDescription(activeRow) }}</p>

          <div v-if="activeMcpItem?.usage_instructions" class="detail-section">
            <div class="detail-section__title">{{ copy.usageTitle }}</div>
            <div class="detail-usage-box">{{ activeMcpItem.usage_instructions }}</div>
          </div>

          <div v-if="activeMcpItem?.transport_type || activeMcpItem?.url" class="detail-section">
            <div class="detail-section__title">{{ copy.configTitle }}</div>
            <div class="detail-info-card">
              <div v-if="activeMcpItem?.transport_type" class="detail-info-row">
                <span class="detail-info-label">{{ copy.transportLabel }}</span>
                <span class="detail-info-value">{{ activeMcpItem.transport_type }}</span>
              </div>
              <div v-if="activeMcpItem?.url" class="detail-info-row">
                <span class="detail-info-label">{{ copy.endpointLabel }}</span>
                <span class="detail-info-value">{{ activeMcpItem.url }}</span>
              </div>
            </div>
          </div>
        </template>
      </div>

      <template #footer>
        <div class="detail-footer">
          <t-button variant="outline" @click="previewVisible = false">{{ copy.close }}</t-button>
          <t-button
            v-if="activeRow"
            theme="danger"
            variant="outline"
            @click="uninstall(activeRow)"
          >
            {{ copy.uninstall }}
          </t-button>
        </div>
      </template>
    </t-drawer>
  </section>
</template>

<style scoped lang="less">
.personal-file-preview {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 360px;
  overflow: auto;
  font-family: var(--app-font-family-mono);
  background: var(--td-bg-color-secondarycontainer);
  padding: 12px;
}
.personal-installs {
  display: grid;
  gap: 12px;
  padding: 20px 0;
}

.personal-installs__hint {
  margin: 0 0 4px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.personal-installs__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  padding: 16px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md, 10px);
  background: var(--td-bg-color-container);
  cursor: pointer;
  transition: border-color 0.16s ease, box-shadow 0.16s ease;

  &:hover {
    border-color: color-mix(in srgb, var(--td-brand-color) 42%, var(--td-component-stroke));
    box-shadow: 0 2px 10px color-mix(in srgb, var(--td-text-color-primary) 5%, transparent);
  }
}

.personal-installs__left {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  min-width: 0;
  flex: 1;
}

.personal-installs__icon {
  flex-shrink: 0;
  width: 40px;
  height: 40px;
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 16px;
  font-weight: 600;
  overflow: hidden;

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

.personal-installs__info {
  min-width: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.personal-installs__title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.personal-installs__name {
  margin: 0;
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--td-text-color-primary);
  line-height: 1.4;
}

.personal-installs__chip {
  padding: 1px 7px;
  border-radius: 999px;
  background: var(--td-bg-color-secondarycontainer);
  font-size: 11px;
  color: var(--td-text-color-secondary);
  line-height: 18px;
}

.personal-installs__version {
  font-size: 12px;
  color: var(--td-text-color-placeholder);
  line-height: 18px;
}

.personal-installs__desc {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  line-height: 1.55;
}

.personal-installs__actions {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 8px;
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

.detail-doc-loading {
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 28px 0;
}

.detail-usage-box {
  padding: 12px 14px;
  border-radius: var(--app-radius-sm);
  border: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-secondarycontainer);
  font-size: var(--app-text-sm);
  line-height: 1.6;
  color: var(--td-text-color-secondary);
  white-space: pre-wrap;
}

.detail-info-card {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px 14px;
  border-radius: var(--app-radius-sm);
  border: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-secondarycontainer);
}

.detail-info-row {
  display: flex;
  align-items: baseline;
  gap: 12px;
  font-size: var(--app-text-sm);
}

.detail-info-label {
  flex-shrink: 0;
  color: var(--td-text-color-placeholder);
  min-width: 72px;
}

.detail-info-value {
  color: var(--td-text-color-primary);
  word-break: break-all;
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
