import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../test-utils/vueFixture'
import * as resourceCache from './resourceCache'
import * as storageAccess from './storageEngineAccess'

test('the skill picker request carries session ownership context separately from agent scope', async t => {
  const f = fixture(t)
  const requests: Array<{url: string; params: Record<string, string>}> = []
  const api = f.evaluate(readFileSync(new URL('../api/skill/index.ts', import.meta.url), 'utf8'), {
    '../../utils/request': {get: async (url: string, options: {params: Record<string, string>}) => {requests.push({url, params: options.params}); return {data: []}}},
  })
  await api.listSkills('platform', {agentId: 'shared-agent', sourceTenantId: 9}, 'session-a')
  assert.equal(JSON.stringify(requests), JSON.stringify([{url: '/api/v1/skills', params: {sandbox_config_id: 'platform', session_id: 'session-a', agent_id: 'shared-agent', agent_source_tenant_id: '9'}}]))
})

test('switching conversations invalidates the picker cache even when the selected agent and config stay the same', async t => {
  const f = fixture(t)
  const requests: Array<{session: string; finish: () => void}> = []
  const module = f.evaluate(readFileSync(new URL('./editorResources.ts', import.meta.url), 'utf8'), {
    pinia: {defineStore: (_name: string, setup: () => unknown) => setup}, vue,
    '@/api/system': {}, '@/api/mcp-service': {}, '@/api/agent': {}, '@/api/retrieval': {},
    './storageEngineAccess': storageAccess, './resourceCache': resourceCache,
    '@/api/skill': {listSkills: async (_config: string, _agent: unknown, session?: string) => new Promise(resolve => { requests.push({session: session || '', finish: () => resolve({data: [{name: session, description: ''}], skills_available: true})}) })},
  })
  const store = module.useEditorResourcesStore()
  const first = store.ensureSkills('platform', undefined, false, 'session-a')
  const second = store.ensureSkills('platform', undefined, false, 'session-b')
  assert.equal(requests[0]?.session, 'session-a')
  requests[0]!.finish()
  await first
  await flush()
  assert.equal(store.skills.value.length, 0, 'the in-flight session A response must never populate session B')
  assert.equal(requests[1]?.session, 'session-b')
  requests[1]!.finish()
  await second
  assert.equal(store.skills.value[0]?.name, 'session-b')
  assert.deepEqual(requests.map(request => request.session), ['session-a', 'session-b'])
})
