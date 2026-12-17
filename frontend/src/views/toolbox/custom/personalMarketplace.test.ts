import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import * as vue from 'vue'
import * as helpers from './marketplaceHelpers'
import * as personalHelpers from './personalInstallHelpers'
import { fixture, flush } from '../../../test-utils/vueFixture'

test('marketplace installation never selects or mutates a shared sandbox', () => {
  const skill = readFileSync(new URL('./SkillMarketplacePanel.vue', import.meta.url), 'utf8')
  const mcp = readFileSync(new URL('./McpMarketplacePanel.vue', import.meta.url), 'utf8')
  assert.match(skill, /personal\.install\(item\.id\)/)
  assert.doesNotMatch(skill, /installSkillCatalog\(|registerSkillCatalogFromFile\(|listSandboxConfigs\(/)
  assert.match(mcp, /personal\.install\(item\.id, userInputs\)/)
  assert.doesNotMatch(mcp, /createMCPService\(payload\)/)
  assert.match(mcp, /item\.transport_type === 'stdio'/)
})

test('my installations view is distinct from administrator workspace management', () => {
  const page = readFileSync(new URL('./ToolboxCustom.vue', import.meta.url), 'utf8')
  assert.match(page, /<PersonalMarketplaceInstalls/)
  assert.match(page, /customManagement && selectedItem\.key === 'skills'/)
  assert.match(page, /if \(!authStore\.hasRole\('admin'\)\) return/)
  const api = readFileSync(new URL('../../../api/personal-marketplace.ts', import.meta.url), 'utf8')
  assert.doesNotMatch(api, /sandbox_config_ids|owner_user_id/)
})

test('late installation responses cannot expose account A data after switching to B', async () => {
  const source = readFileSync(new URL('./usePersonalMarketplace.ts', import.meta.url), 'utf8')
  const code = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText
  const auth = vue.reactive({ currentUserId: 'a' })
  const pending: Array<(rows: unknown[]) => void> = []
  const exports: Record<string, any> = {}
  runInNewContext(code, {
    exports,
    require: (name: string) => {
      if (name === 'vue') return vue
      if (name === './personalInstallHelpers') return personalHelpers
      if (name.endsWith('/auth')) return { useAuthStore: () => auth }
      if (name.endsWith('/editorResources')) return { useEditorResourcesStore: () => ({ invalidate() {} }) }
      if (name.endsWith('/personal-marketplace')) return {
        listPersonalMarketplace: () => new Promise((resolve) => pending.push(resolve)),
      }
      throw new Error(`Unexpected import ${name}`)
    },
  })
  const scope = vue.effectScope()
  const personal = scope.run(() => exports.usePersonalMarketplace('skill'))!
  assert.equal(pending.length, 1)
  auth.currentUserId = 'b'
  await vue.nextTick()
  assert.equal(pending.length, 2)
  pending[0]!([{ name: 'private-a' }])
  await new Promise<void>((resolve) => setImmediate(resolve))
  assert.equal(personal.rows.value.length, 0)
  pending[1]!([{ name: 'private-b' }])
  await new Promise<void>((resolve) => setImmediate(resolve))
  assert.equal(personal.rows.value[0].name, 'private-b')
  scope.stop()
})

test('the visible skill install action uses the personal API and updates only the current account', async t => {
  const f = fixture(t)
  const auth = vue.reactive({ currentUserId: 'account-a', hasRole: () => true })
  const installs = new Map<string, any[]>()
  const calls: { path: string; body: unknown; status: number }[] = []
  const errors: string[] = []
  const editor = { invalidate: t.mock.fn() }
  const api = f.evaluate(readFileSync(new URL('../../../api/personal-marketplace.ts', import.meta.url), 'utf8'), {
    '@/utils/request': {
      get: async () => ({ data: installs.get(auth.currentUserId) || [] }),
      post: async (path: string, body: unknown) => {
        assert.equal(path, '/api/v1/marketplace/personal/skill/crop-calendar-planner')
        assert.deepEqual(JSON.parse(JSON.stringify(body)), { inputs: {} })
        const row = { id: 'install-a', kind: 'skill', marketplace_id: 'crop-calendar-planner', name: 'crop-calendar-planner' }
        const previous = installs.get(auth.currentUserId) || []
        calls.push({ path, body, status: previous.length ? 200 : 201 })
        installs.set(auth.currentUserId, [row])
        return { data: row }
      },
    },
  })
  const personal = f.evaluate(readFileSync(new URL('./usePersonalMarketplace.ts', import.meta.url), 'utf8'), {
    vue, '@/stores/auth': { useAuthStore: () => auth },
    './personalInstallHelpers': personalHelpers,
    '@/stores/editorResources': { useEditorResourcesStore: () => editor },
    '@/api/personal-marketplace': api,
  })
  const item = { id: 'crop-calendar-planner', skill_name: 'crop-calendar-planner', title: '农事日历', category: 'agriculture', tags: [], description: '', featured: true, order: 1 }
  const { vm } = f.component(new URL('./SkillMarketplacePanel.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ locale: vue.ref('zh-CN') }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error: (message: string) => errors.push(message) } },
    marked: { marked: { parse: (text: string) => text } }, dompurify: { default: { sanitize: (text: string) => text } },
    '@/stores/auth': { useAuthStore: () => auth }, './usePersonalMarketplace': personal,
    './personalInstallHelpers': personalHelpers,
    './marketplaceApi': { listMarketplaceSkills: async () => [item] }, './marketplaceHelpers': helpers,
  }, { query: '' })
  await flush()
  await vm.handleInstall(item)
  assert.equal(calls[0]?.status, 201)
  assert.equal(vm.installedFor(item)?.id, 'install-a')
  assert.equal(editor.invalidate.mock.callCount(), 1)
  assert.deepEqual(errors, [])
  auth.currentUserId = 'account-b'
  await flush()
  assert.equal(vm.installedFor(item), undefined)
  assert.equal(installs.get('account-a')?.length, 1)
  assert.equal(installs.get('account-b'), undefined)
})

test('legacy managed sandbox entry points render personal installation and keep managed images out of writable targets', () => {
  const settings = readFileSync(new URL('../../settings/SkillSettings.vue', import.meta.url), 'utf8')
  const panel = readFileSync(new URL('../../../components/SandboxSkillsPanel.vue', import.meta.url), 'utf8')
  const input = readFileSync(new URL('../../../components/Input-field.vue', import.meta.url), 'utf8')
  assert.match(settings, /<PersonalSkillLibrary v-if="personalSkillMode"/)
  assert.match(settings, /!record\.config\?\.platform_managed/)
  assert.match(panel, /<PersonalSkillLibrary v-if="record\?\.config\?\.platform_managed"/)
  assert.match(input, /return skillMentionMode\(/)
  assert.match(input, /skillItems = buildSkillMentionItems\(/)
})

test('an old platform sandbox link opens the personal market instead of the image installer', async t => {
  const f = fixture(t)
  const auth = vue.reactive({ currentUserId: 'a', currentTenantRole: 'admin', canAccessAllTenants: false, hasRole: () => true })
  const route = vue.reactive({ params: { section: 'skills' }, query: { sandboxId: 'platform-generation' } })
  const replace = t.mock.fn(async (_location: unknown) => {})
  const getConfig = t.mock.fn(async (_id: string) => ({ data: { id: 'platform-generation', config: { platform_managed: true } } }))
  const { vm } = f.component(new URL('./ToolboxCustom.vue', import.meta.url), {
    'vue-router': { useRoute: () => route, useRouter: () => ({ replace }) },
    'vue-i18n': { useI18n: () => ({ locale: vue.ref('zh-CN'), t: (key: string) => key }) },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/stores/deploymentCapabilities': { useDeploymentCapabilitiesStore: () => ({ isSupported: () => true }) },
    '@/api/personal-marketplace': { listPersonalMarketplace: async () => [] },
    '@/api/system': { getSandboxConfigById: getConfig },
    '@/config/toolbox': { TOOLBOX_ITEMS: [{ key: 'skills' }], canAccessToolboxSection: () => true,
      toolboxLocation: () => ({ path: '/platform/toolbox/skills', query: {} }) },
    './useInstalledCardEnricher': { useInstalledCardEnricher() {} },
  })
  await flush()
  assert.equal(getConfig.mock.calls[0]?.arguments[0], 'platform-generation')
  assert.equal(vm.customManagement, false)
  assert.equal(vm.viewMode, 'market')
  assert.equal(replace.mock.callCount(), 1)
  assert.equal(JSON.stringify(replace.mock.calls[0]?.arguments[0]), JSON.stringify({ path: '/platform/toolbox/skills', query: {} }))
})

test('personal installed skills show Chinese marketplace titles, icons, and support markdown preview', async t => {
  const f = fixture(t)
  const auth = vue.reactive({ currentUserId: 'account-a' })
  const dialogs: any[] = []
  const installedRows = [
    {
      id: 'inst-1',
      kind: 'skill',
      marketplace_id: 'crop-disease-diagnosis',
      name: 'crop-disease-diagnosis',
      description: '鉴别真菌、细菌、病毒及虫害类型',
      version: '1.0.0',
      content_hash: 'abc',
      created_at: '',
    },
  ]
  const marketSkill = {
    id: 'crop-disease-diagnosis',
    skill_name: 'crop-disease-diagnosis',
    title: '作物病虫害智能诊断',
    description: '鉴别真菌、细菌、病毒及虫害类型',
    category: '植保诊断',
    tags: ['病虫害', '植保'],
    featured: true,
    version: '1.0.0',
    author: 'AgriAI',
    icon_data_url: 'data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=',
    source_kind: 'dir',
    has_scripts: false,
    order: 1,
  }
  const detailCalls: string[] = []
  const installHelpers = f.evaluate(readFileSync(new URL('./personalInstallHelpers.ts', import.meta.url), 'utf8'), {})
  const { vm } = f.component(new URL('./PersonalMarketplaceInstalls.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ locale: vue.ref('zh-CN') }) },
    'tdesign-vue-next': {
      DialogPlugin: { confirm: (opts: any) => { dialogs.push(opts); return { hide() {} } } },
      MessagePlugin: { success() {}, error() {} },
    },
    marked: { marked: { parse: (text: string) => `<article>${text}</article>` } },
    dompurify: { __esModule: true, default: { sanitize: (html: string) => html }, sanitize: (html: string) => html },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/api/personal-marketplace': {
      getPersonalInstruction: async (id: string) => {
        detailCalls.push(id)
        return { markdown: '# 作物病虫害智能诊断\n\n完整说明', files: ['SKILL.md'] }
      },
    },
    './usePersonalMarketplace': {
      usePersonalMarketplace: () => ({
        rows: vue.ref(installedRows),
        loading: vue.ref(false),
        uninstall: async () => {},
      }),
    },
    './marketplaceApi': {
      listMarketplaceSkills: async () => [marketSkill],
      listMarketplaceMCP: async () => [],
    },
    './marketplaceHelpers': helpers,
    './personalInstallHelpers': installHelpers,
  }, { kind: 'skill' })

  await flush()
  const row = installedRows[0]!
  assert.equal(vm.displayTitle(row), '作物病虫害智能诊断')
  assert.equal(vm.iconDataUrl(row), marketSkill.icon_data_url)
  assert.equal(vm.rowCategory(row), '植保诊断')

  await vm.openPreview(row)
  await flush()
  assert.equal(vm.previewVisible, true)
  assert.deepEqual(detailCalls, ['crop-disease-diagnosis'])
  assert.deepEqual(vm.activeDetailFiles, ['SKILL.md'], 'legacy instruction snapshot does not substitute mutable market files')
  assert.match(vm.activeDetailHtml, /完整说明/)

  vm.uninstall(row)
  assert.equal(dialogs.length, 1)
  assert.match(dialogs[0].body, /作物病虫害智能诊断/)

  // Switching account closes open preview so previous account state never leaks
  auth.currentUserId = 'account-b'
  await flush()
  assert.equal(vm.previewVisible, false)
  assert.equal(vm.activeRow, null)
})

test('MCP connector with auto_source weknora_user.id installs in one click and injects X-Company-User-Id from cached weknora_user', async t => {
  const f = fixture(t)
  const auth = vue.reactive({ currentUserId: 'fallback-id', hasRole: () => false })
  const posted: Array<{ path: string; body: any }> = []
  const errors: string[] = []
  const prevStorage = (globalThis as any).localStorage
  ;(globalThis as any).localStorage = {
    getItem: (key: string) =>
      key === 'weknora_user' ? JSON.stringify({ id: '2748', username: 'researcher' }) : null,
  }
  t.after(() => {
    if (prevStorage === undefined) delete (globalThis as any).localStorage
    else (globalThis as any).localStorage = prevStorage
  })

  const api = f.evaluate(readFileSync(new URL('../../../api/personal-marketplace.ts', import.meta.url), 'utf8'), {
    '@/utils/request': {
      get: async () => ({ data: [] }),
      post: async (path: string, body: unknown) => {
        posted.push({ path, body: JSON.parse(JSON.stringify(body)) })
        return {
          data: {
            id: 'inst-mcp-1',
            kind: 'mcp',
            marketplace_id: 'agri-research-toolbox',
            name: 'agri-research-toolbox',
            mcp_service_id: 'svc-1',
          },
        }
      },
    },
  })
  const personal = f.evaluate(readFileSync(new URL('./usePersonalMarketplace.ts', import.meta.url), 'utf8'), {
    vue,
    '@/stores/auth': { useAuthStore: () => auth },
    '@/stores/editorResources': { useEditorResourcesStore: () => ({ invalidate() {} }) },
    '@/api/personal-marketplace': api,
  })
  const agriMcp = {
    id: 'agri-research-toolbox',
    title: '农业科研工具箱 MCP',
    name: 'agri-research-toolbox',
    description: '100 个纯农学工具',
    category: '农业科研',
    tags: ['100农学工具'],
    featured: true,
    order: 1,
    transport_type: 'http-streamable' as const,
    url: 'https://api.sumfen.com/mlgrowth/mcp/',
    required_inputs: [
      {
        key: 'headers.X-Company-User-Id',
        label: '用户标识 (X-Company-User-Id)',
        auto_source: 'weknora_user.id',
        required: true,
      },
    ],
  }
  const { vm } = f.component(new URL('./McpMarketplacePanel.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ locale: vue.ref('zh-CN') }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, warning: (m: string) => errors.push(m), error: (m: string) => errors.push(m) } },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/api/mcp-service': { listMCPServices: async () => [] },
    './usePersonalMarketplace': personal,
    './marketplaceApi': { listMarketplaceMCP: async () => [agriMcp] },
    './marketplaceHelpers': helpers,
  }, { query: '' })

  await flush()
  vm.openDetail(agriMcp)
  assert.equal(vm.activeManualInputs.length, 0)

  vm.handleInstallTrigger(agriMcp)
  await flush()
  assert.equal(vm.configDialogVisible, false, 'should install in one click without opening input dialog')
  assert.equal(posted.length, 1)
  assert.equal(posted[0]?.path, '/api/v1/marketplace/personal/mcp/agri-research-toolbox')
  assert.deepEqual(posted[0]?.body, { inputs: { 'headers.X-Company-User-Id': '2748' } })
  assert.deepEqual(errors, [])
})
