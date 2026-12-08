import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import * as vue from 'vue'
import * as pinia from 'pinia'
import * as resources from './resourceCache.ts'
import { fixture } from '../test-utils/vueFixture.ts'

test('an unconfigured agent asks the backend for platform default skills', async t => {
  const f = fixture(t)
  const listSkills = t.mock.fn(async (configId?: string) => ({
    data: [{ name: 'crop-calendar-planner', description: 'calendar' }], skills_available: true,
  }))
  const { useEditorResourcesStore } = f.evaluate(
    readFileSync(new URL('./editorResources.ts', import.meta.url), 'utf8'), {
      vue, pinia,
      '@/api/system': {}, '@/api/mcp-service': {}, '@/api/agent': {}, '@/api/retrieval': {},
      '@/api/skill': { listSkills },
      './storageEngineAccess': { isStorageConfigDenied: () => false },
      './resourceCache': resources,
    },
  )
  const root = pinia.createPinia()
  pinia.setActivePinia(root)
  t.after(() => pinia.disposePinia(root))
  const store = useEditorResourcesStore()
  await store.ensureSkills('')
  assert.equal(listSkills.mock.callCount(), 1)
  assert.equal(listSkills.mock.calls[0].arguments[0], '')
  assert.equal(store.skillsAvailable, true)
  assert.equal(store.skills[0].name, 'crop-calendar-planner')
})
