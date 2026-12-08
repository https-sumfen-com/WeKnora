import { readonly, shallowRef, toValue, watch, onScopeDispose, type MaybeRefOrGetter } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { useEditorResourcesStore } from '@/stores/editorResources'
import {
  listPersonalMarketplace, installPersonalMarketplace, uninstallPersonalMarketplace,
  type PersonalMarketplaceInstall, type PersonalMarketplaceKind,
} from '@/api/personal-marketplace'

// Each panel owns its request lifecycle. Account switches invalidate in-flight
// reads so an old account's installation list cannot appear on the new one.
export function usePersonalMarketplace(kind: MaybeRefOrGetter<PersonalMarketplaceKind>) {
  const auth = useAuthStore()
  const editor = useEditorResourcesStore()
  const rows = shallowRef<PersonalMarketplaceInstall[]>([])
  const loading = shallowRef(false)
  let sequence = 0

  async function refresh() {
    const request = ++sequence
    const owner = auth.currentUserId
    const targetKind = toValue(kind)
    if (!owner) { rows.value = []; return }
    loading.value = true
    try {
      const result = await listPersonalMarketplace(targetKind)
      if (request === sequence && auth.currentUserId === owner) rows.value = result
    } finally {
      if (request === sequence) loading.value = false
    }
  }

  function invalidateRuntime() {
    editor.invalidate('skills', 'mcpServices')
  }

  async function install(id: string, inputs: Record<string, string> = {}) {
    const result = await installPersonalMarketplace(toValue(kind), id, inputs)
    invalidateRuntime()
    await refresh()
    return result
  }

  async function uninstall(id: string) {
    await uninstallPersonalMarketplace(toValue(kind), id)
    invalidateRuntime()
    await refresh()
  }

  watch([() => auth.currentUserId, () => toValue(kind)], () => {
    rows.value = []
    void refresh().catch(() => {})
  }, { immediate: true })
  onScopeDispose(() => { sequence += 1 })
  return { rows: readonly(rows), loading: readonly(loading), refresh, install, uninstall }
}
