import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../../../test-utils/vueFixture'
import type { PersonalMarketplaceInstall } from '../../../api/personal-marketplace'
import * as personalHelpers from './personalInstallHelpers'
import * as marketHelpers from './marketplaceHelpers'

const queued = (): PersonalMarketplaceInstall => ({
  id: 'install-a', kind: 'skill', marketplace_id: 'python-test', name: 'python-test', description: 'test', version: '', content_hash: '', created_at: '',
  skill_bundle: true, pending_version_id: 'version-a',
  build_task: {id: 'task-a', install_id: 'install-a', version_id: 'version-a', status: 'queued', attempts: 0},
})

test('queued, failed and cancelled bundles are not executable; failed upgrades retain the old version', () => {
  const row = queued()
  assert.equal(personalHelpers.personalSkillUsable(row), false)
  assert.equal(personalHelpers.personalSkillBusy(row), true)
  assert.equal(personalHelpers.personalSkillStatus(row, true), '排队中')
  for (const status of ['failed', 'cancelled'] as const) {
    const failed = {...row, build_task: {...row.build_task!, status}}
    assert.equal(personalHelpers.personalSkillUsable(failed), false)
    assert.equal(personalHelpers.personalSkillBusy(failed), false)
    const upgrade = {...failed, active_version_id: 'version-old'}
    assert.equal(personalHelpers.personalSkillUsable(upgrade), true)
    assert.match(personalHelpers.personalSkillStatus(upgrade, true), /原版本可用/)
    assert.equal(personalHelpers.personalPreviewVersion(upgrade), 'version-old')
  }
  assert.equal(personalHelpers.personalSkillUsable({...row, skill_bundle: false}), true, 'legacy instructions remain active during an upgrade')
})

test('the personal API preserves asynchronous task metadata instead of reporting an install as ready', async t => {
  const f = fixture(t)
  const row = queued()
  const api = f.evaluate(readFileSync(new URL('../../../api/personal-marketplace.ts', import.meta.url), 'utf8'), {
    '@/utils/request': {post: async () => ({data: row, task: row.build_task})},
  })
  const response: PersonalMarketplaceInstall = await api.installPersonalMarketplace('skill', 'python-test')
  assert.equal(response.build_task?.id, 'task-a')
  assert.equal(response.active_version_id, undefined)
})

test('the visible market action distinguishes queued installation and prevents duplicate clicks', async t => {
  const f = fixture(t)
  const row = queued()
  const rows = vue.ref<PersonalMarketplaceInstall[]>([])
  let release: ((row: PersonalMarketplaceInstall) => void) | undefined
  const install = t.mock.fn(async () => {
    const result = await new Promise<PersonalMarketplaceInstall>(resolve => { release = resolve })
    rows.value = [result]
    return result
  })
  const success = t.mock.fn()
  const info = t.mock.fn()
  const errors: string[] = []
  const item = {id: 'python-test', skill_name: 'python-test', title: 'Python test', category: '', description: '', tags: [], featured: false, order: 1}
  const {vm} = f.component(new URL('./SkillMarketplacePanel.vue', import.meta.url), {
    'vue-i18n': {useI18n: () => ({locale: vue.ref('zh-CN')})},
    'tdesign-vue-next': {MessagePlugin: {success, info, error: (text: string) => errors.push(text)}},
    marked: {marked: {parse: (text: string) => text}}, dompurify: {default: {sanitize: (text: string) => text}},
    '@/stores/auth': {useAuthStore: () => ({currentUserId: 'a', hasRole: () => true})},
    './personalInstallHelpers': personalHelpers,
    './marketplaceHelpers': marketHelpers,
    './marketplaceApi': {listMarketplaceSkills: async () => [item]},
    './usePersonalMarketplace': {usePersonalMarketplace: () => ({rows, refresh: async () => {}, install})},
  }, {query: ''})
  await flush()
  const pending = vm.handleInstall(item)
  await vm.handleInstall(item)
  assert.equal(install.mock.callCount(), 1)
  release!(row)
  await pending
  assert.equal(success.mock.callCount(), 0)
  assert.equal(info.mock.callCount(), 1)
  assert.equal(vm.usableFor(item), false)
  assert.equal(vm.statusFor(item), '排队中')
  assert.deepEqual(errors, [])
})

test('late private file and document responses cannot populate another account preview', async t => {
  const f = fixture(t)
  const auth = vue.reactive({currentUserId: 'a'})
  const row = {...queued(), active_version_id: 'version-a'}
  const files = ['SKILL.md', 'references/input.csv']
  let document: ((text: string) => void) | undefined
  const {vm} = f.component(new URL('./PersonalMarketplaceInstalls.vue', import.meta.url), {
    'vue-i18n': {useI18n: () => ({locale: vue.ref('zh-CN')})},
    'tdesign-vue-next': {MessagePlugin: {error() {}}, DialogPlugin: {}},
    marked: {marked: {parse: (text: string) => text}}, dompurify: {default: {sanitize: (text: string) => text}},
    '@/stores/auth': {useAuthStore: () => auth},
    '@/api/personal-marketplace': {getPersonalSkillFile: async () => new Promise<string>(resolve => {document = resolve}), getPersonalSkillFiles: async () => files},
    './personalInstallHelpers': personalHelpers,
    './marketplaceHelpers': marketHelpers,
    './marketplaceApi': {listMarketplaceSkills: async () => []},
    './usePersonalMarketplace': {usePersonalMarketplace: () => ({rows: vue.ref([row]), loading: vue.ref(false)})},
  }, {kind: 'skill'})
  const pending = vm.openPreview(row)
  auth.currentUserId = 'b'
  await flush()
  document!('# private account A')
  await pending
  assert.equal(vm.previewVisible, false)
  assert.equal(vm.activeRow, null)
  assert.equal(Object.keys(vm.detailCache).length, 0)
  assert.equal(vm.selectedContent, '')
})

test('account switching releases old task buttons without a late response clearing the new account task', async t => {
  const f = fixture(t)
  const auth = vue.reactive({currentUserId: 'a'})
  const row = queued()
  const pending: Array<() => void> = []
  const {vm} = f.component(new URL('./PersonalMarketplaceInstalls.vue', import.meta.url), {
    'vue-i18n': {useI18n: () => ({locale: vue.ref('zh-CN')})},
    'tdesign-vue-next': {MessagePlugin: {error() {}}, DialogPlugin: {}},
    marked: {marked: {parse: (text: string) => text}}, dompurify: {default: {sanitize: (text: string) => text}},
    '@/stores/auth': {useAuthStore: () => auth},
    '@/api/personal-marketplace': {},
    './personalInstallHelpers': personalHelpers,
    './marketplaceHelpers': marketHelpers,
    './marketplaceApi': {listMarketplaceSkills: async () => []},
    './usePersonalMarketplace': {usePersonalMarketplace: () => ({rows: vue.ref([row]), loading: vue.ref(false), taskAction: () => new Promise<void>(resolve => pending.push(resolve))})},
  }, {kind: 'skill'})
  await flush()
  const oldRequest = vm.controlTask(row, 'cancel')
  assert.equal(vm.taskBusy, 'install-a')
  auth.currentUserId = 'b'
  await flush()
  assert.equal(vm.taskBusy, '')
  const nextRequest = vm.controlTask({...row, id: 'install-b'}, 'retry')
  assert.equal(pending.length, 2)
  pending[0]!()
  await oldRequest
  assert.equal(vm.taskBusy, 'install-b', 'old finally must not clear a new account request')
  pending[1]!()
  await nextRequest
  assert.equal(vm.taskBusy, '')
})
