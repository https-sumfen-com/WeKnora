import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import * as vue from 'vue'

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
