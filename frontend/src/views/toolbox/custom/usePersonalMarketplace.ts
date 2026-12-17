import { readonly, shallowRef, toValue, watch, onScopeDispose, type MaybeRefOrGetter } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { useEditorResourcesStore } from '@/stores/editorResources'
import {
  listPersonalMarketplace, installPersonalMarketplace, uninstallPersonalMarketplace,
  controlPersonalSkillTask,
  type PersonalMarketplaceInstall, type PersonalMarketplaceKind,
} from '@/api/personal-marketplace'
import { personalSkillBusy } from './personalInstallHelpers'

// Each panel owns its request lifecycle. Account switches invalidate in-flight
// reads so an old account's installation list cannot appear on the new one.
export function usePersonalMarketplace(kind: MaybeRefOrGetter<PersonalMarketplaceKind>) {
  const auth = useAuthStore()
  const editor = useEditorResourcesStore()
  const rows = shallowRef<PersonalMarketplaceInstall[]>([])
  const loading = shallowRef(false)
  const error = shallowRef('')
  let sequence = 0
  let disposed = false
  let poll: ReturnType<typeof setTimeout> | undefined

  function stopPoll() {
    if (poll !== undefined) clearTimeout(poll)
    poll = undefined
  }

  async function refresh(silent = false) {
    stopPoll()
    const request = ++sequence
    const owner = auth.currentUserId
    const targetKind = toValue(kind)
    if (!owner || disposed) { rows.value = []; return }
    if (!silent) loading.value = true
    try {
      const result = await listPersonalMarketplace(targetKind)
      if (request === sequence && auth.currentUserId === owner && !disposed) {
        const previous = rows.value
        rows.value = result
        error.value = ''
        if (result.some(row => row.active_version_id && !previous.some(old => old.id === row.id && old.active_version_id === row.active_version_id))) invalidateRuntime()
        if (result.some(personalSkillBusy)) poll = setTimeout(() => { void refresh(true).catch(() => {}) }, 5000)
      }
    } catch (reason: unknown) {
      if (request === sequence && auth.currentUserId === owner && !disposed) {
        error.value = reason instanceof Error ? reason.message : 'Unable to load personal installation status'
        if (rows.value.some(personalSkillBusy)) poll = setTimeout(() => { void refresh(true).catch(() => {}) }, 10000)
      }
      throw reason
    } finally {
      if (request === sequence) loading.value = false
    }
  }

  function invalidateRuntime() {
    editor.invalidate('skills', 'mcpServices')
  }

  async function install(id: string, inputs: Record<string, string> = {}) {
    const owner = auth.currentUserId
    const targetKind = toValue(kind)
    const result = await installPersonalMarketplace(toValue(kind), id, inputs)
    if (owner !== auth.currentUserId || targetKind !== toValue(kind) || disposed) return undefined
    invalidateRuntime()
    await refresh()
    return result
  }

  async function uninstall(id: string) {
    const owner = auth.currentUserId
    await uninstallPersonalMarketplace(toValue(kind), id)
    if (owner !== auth.currentUserId || disposed) return
    invalidateRuntime()
    await refresh()
  }

  async function taskAction(id: string, action: 'cancel' | 'retry') {
    const owner = auth.currentUserId
    const targetKind = toValue(kind)
    await controlPersonalSkillTask(id, action)
    if (owner !== auth.currentUserId || targetKind !== toValue(kind) || disposed) return
    await refresh()
  }

  watch([() => auth.currentUserId, () => toValue(kind)], () => {
    rows.value = []
    error.value = ''
    stopPoll()
    void refresh().catch(() => {})
  }, { immediate: true })
  onScopeDispose(() => { disposed = true; sequence += 1; stopPoll() })
  return { rows: readonly(rows), loading: readonly(loading), error: readonly(error), refresh, install, uninstall, taskAction }
}
