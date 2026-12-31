import { createApp, isVNode, type App } from 'vue'
import { createPinia, disposePinia, setActivePinia } from 'pinia'
import TDesign, { MessagePlugin, NotifyPlugin, DialogPlugin } from 'tdesign-vue-next'
import 'tdesign-vue-next/dist/tdesign.css'
import '../assets/theme/theme.css'
import '../assets/theme/tdesign-overrides.less'
import '../assets/dropdown-menu.less'
import '../components/css/chat-hljs-dark.less'
import '../components/css/assistant-page-fill.less'
import 'vue-virtual-scroller/dist/vue-virtual-scroller.css'
import './styles.css'
import EmbeddedApp from './EmbeddedApp.vue'
import EmbeddedAssistantApp from './EmbeddedAssistantApp.vue'
import router, { persistLoginResponse } from '../router'
import i18n from '../i18n'
import { useAuthStore } from '../stores/auth'
import { useAssistantStore } from '../stores/assistant'
import { useUIStore } from '../stores/ui'
import { useBrowserConnectionStore } from '../stores/browserConnection'
import { sumfenAutoLogin, type SumfenLoginHeaders } from '../api/auth'
import { requestAssistantNudge as callAssistantNudge } from '../api/assistant/nudge'
import { getSessionsList } from '../api/chat'
import { reloadThemeFromStorage } from '../composables/useTheme'
import { reloadFontFromStorage } from '../composables/useFont'
import { installTDesignIconOfflineGuard } from '../utils/tdesign-icon-offline'
import { clearAssistantHostBridge, configureAssistantHostBridge } from '../utils/assistantHostBridge'
import { SESSION_MUTATION_EVENT } from '../components/sessionMutations'
import { abortEmbeddedRequests, embeddedSignal, setEmbeddedRoots } from './environment'
import { getIdentityKey, WEKNORA_PAGE_SIZE, type EmbeddedClient, type EmbeddedOptions, type HostIdentity, type OpenAssistantOptions } from './contracts'

let pluginsConfigured = false

function resolveOverlayNode() {
  const mainOverlays = document.getElementById('weknora-overlays')
  const assistantOverlays = document.getElementById('weknora-assistant-overlays')
  if (assistantOverlays && (!mainOverlays || mainOverlays.hidden)) return assistantOverlays
  return mainOverlays || assistantOverlays!
}

function configurePlugins() {
  if (pluginsConfigured) return
  pluginsConfigured = true
  const attach = () => resolveOverlayNode()
  for (const plugin of [MessagePlugin, NotifyPlugin, DialogPlugin]) {
    for (const name of ['info', 'success', 'warning', 'error', 'question', 'loading', 'confirm', 'alert']) {
      const original = (plugin as any)[name]
      if (typeof original !== 'function') continue
      ;(plugin as any)[name] = (value: any, ...args: any[]) => {
        const options = typeof value === 'string' || isVNode(value) || typeof value === 'function'
          ? { content: isVNode(value) ? () => value : value }
          : value
        return original({ ...options, attach }, ...args)
      }
    }
  }
}

export function createRuntime(options: EmbeddedOptions): EmbeddedClient {
  const root = document.createElement('div')
  root.className = 'weknora-scope weknora-application'
  const overlays = document.createElement('div')
  overlays.id = 'weknora-overlays'
  overlays.className = 'weknora-scope'
  overlays.hidden = true
  document.body.appendChild(overlays)

  const assistantRoot = document.createElement('div')
  assistantRoot.className = 'weknora-scope weknora-assistant-host'
  const assistantOverlays = document.createElement('div')
  assistantOverlays.id = 'weknora-assistant-overlays'
  assistantOverlays.className = 'weknora-scope'
  document.body.appendChild(assistantOverlays)

  configureAssistantHostBridge({
    embeddedHostMode: true,
    assistantOverlayTarget: '#weknora-assistant-overlays',
    getHostHeaders: options.getHostHeaders,
    onAssistantLayoutChange: options.onAssistantLayoutChange,
    onAcceptStageReport: options.onAcceptStageReport,
    onDiscardStageReport: options.onDiscardStageReport,
  })

  setEmbeddedRoots([root, overlays, assistantRoot, assistantOverlays])
  configurePlugins()
  installTDesignIconOfflineGuard()
  let pinia = createPinia()
  setActivePinia(pinia)
  let app: App | undefined
  let assistantApp: App | undefined
  let identityKey = ''
  let generation = 0
  let login: Promise<void> | undefined
  let authenticated = false
  let owner: HTMLElement | undefined
  let assistantOwner: HTMLElement | undefined
  let navigation = 0
  let syncingRoute = false

  const onSessionsChanged = () => options.onSessionsChanged?.()
  window.addEventListener(SESSION_MUTATION_EVENT, onSessionsChanged)
  const removeAfterEach = router.afterEach((to, _from, failure) => {
    if (failure || syncingRoute || !owner || !to.path.startsWith('/platform/')) return
    options.onNavigate?.(to.fullPath)
    if (to.path.startsWith('/platform/chat/')) onSessionsChanged()
  })

  function ensureAssistantMounted(container: HTMLElement) {
    assistantOwner = container
    if (assistantRoot.parentElement !== container) {
      assistantRoot.remove()
      container.appendChild(assistantRoot)
    }
    setActivePinia(pinia)
    if (!assistantApp) {
      assistantApp = createApp(EmbeddedAssistantApp)
      assistantApp.use(pinia)
      assistantApp.use(router)
      assistantApp.use(i18n)
      assistantApp.use(TDesign)
      assistantApp.mount(assistantRoot)
    }
  }

  function reset() {
    generation++
    navigation++
    useBrowserConnectionStore(pinia).setPollingActive(false)
    abortEmbeddedRequests()
    MessagePlugin.closeAll()
    NotifyPlugin.closeAll()
    app?.unmount()
    app = undefined
    assistantApp?.unmount()
    assistantApp = undefined
    assistantOwner = undefined
    setActivePinia(pinia)
    useAuthStore(pinia).logout()
    disposePinia(pinia)
    pinia = createPinia()
    setActivePinia(pinia)
    identityKey = ''
    login = undefined
    authenticated = false
    root.replaceChildren()
    assistantRoot.replaceChildren()
    overlays.replaceChildren()
    assistantOverlays.replaceChildren()
    overlays.hidden = true
  }

  return {
    authenticate(identity: HostIdentity) {
      const key = getIdentityKey(identity)
      if (identityKey === key && login && (!authenticated || localStorage.getItem('weknora_token'))) return login
      reset()
      identityKey = key
      const version = generation
      const headers: SumfenLoginHeaders = {}
      for (const name of ['cid', 'token', 'terminal-id', 'terminal-type', 'entity-id', 'entity-info-id'] as const) {
        if (identity[name] != null && identity[name] !== '') (headers as Record<string, string>)[name] = String(identity[name])
      }
      const signal = embeddedSignal()!
      login = (async () => {
        const result = await sumfenAutoLogin(headers, options.sumfenLoginBaseUrl)
        signal.throwIfAborted()
        if (version !== generation) throw new DOMException('登录身份已变化', 'AbortError')
        if (!result.success || !result.loginData) {
          const suffix = result.status ? `（${result.status}）` : ''
          throw new Error(`无法获取 WeKnora 登录状态${suffix}`)
        }
        setActivePinia(pinia)
        const auth = useAuthStore(pinia)
        persistLoginResponse(auth, result.loginData)
        auth.setSumfenLogin(true)
        auth.setSelectedTenant(null, null)
        useUIStore(pinia).setHideNavMode(true)
        if (!localStorage.getItem('weknora:assistant-entry')) {
          useAssistantStore(pinia).setEntry('launcher')
        }
        authenticated = true
        reloadThemeFromStorage()
        reloadFontFromStorage()
      })().catch(error => {
        if (version === generation) {
          login = undefined
          identityKey = ''
        }
        throw error
      })
      return login
    },
    async mount(container, path) {
      if (!login) throw new Error('WeKnora 尚未完成登录')
      await login
      const version = ++navigation
      owner = container
      root.remove()
      container.appendChild(root)
      setActivePinia(pinia)
      syncingRoute = true
      try {
        if (router.currentRoute.value.fullPath !== path) await router.replace(path)
        if (version !== navigation) return
        if (!app) {
          await router.isReady()
          if (version !== navigation) return
          app = createApp(EmbeddedApp)
          app.use(pinia)
          app.use(router)
          app.use(i18n)
          app.use(TDesign)
          app.mount(root)
        }
        useBrowserConnectionStore(pinia).setPollingActive(true)
        overlays.hidden = false
        if (assistantOwner) ensureAssistantMounted(assistantOwner)
      } finally {
        if (version === navigation) syncingRoute = false
      }
    },
    deactivate(container) {
      if (owner !== container) return
      owner = undefined
      navigation++
      syncingRoute = false
      useBrowserConnectionStore(pinia).setPollingActive(false)
      overlays.hidden = true
      // Keep assistantOverlays visible so floating assistant & dialogs stay alive across page switches.
    },
    async mountAssistant(container) {
      if (!login) throw new Error('WeKnora 尚未完成登录')
      await login
      ensureAssistantMounted(container)
    },
    unmountAssistant() {
      if (assistantOwner) {
        assistantOwner = undefined
        assistantRoot.remove()
      }
      setActivePinia(pinia)
      useAssistantStore(pinia).close()
    },
    setHostPageContext(snapshot) {
      setActivePinia(pinia)
      useAssistantStore(pinia).setHostSnapshot(snapshot)
    },
    getPageSummary() {
      const path = router.currentRoute.value.path || ''
      if (path.startsWith('/platform/chat') || path.startsWith('/platform/creatChat')) {
        return null
      }
      setActivePinia(pinia)
      const assistant = useAssistantStore(pinia)
      const title = (assistant.pageTitle || '').trim()
      const view = (assistant.pageView || '').trim()
      if (!title && !view && !path) return null
      return {
        title,
        ...(view ? { view } : {}),
        path,
      }
    },
    async requestAssistantNudge(snapshot, nudgeOptions) {
      if (!login) return null
      await login
      const runtimeSignal = embeddedSignal()
      let signal = nudgeOptions?.signal
      if (runtimeSignal && signal && typeof AbortSignal.any === 'function') {
        signal = AbortSignal.any([runtimeSignal, signal])
      } else if (runtimeSignal && !signal) {
        signal = runtimeSignal
      }
      return callAssistantNudge(snapshot, {
        recentBubbles: nudgeOptions?.recentBubbles,
        signal,
      })
    },
    async openAssistant(openOptions?: OpenAssistantOptions) {
      if (!login) throw new Error('WeKnora 尚未完成登录')
      await login
      if (assistantOwner) ensureAssistantMounted(assistantOwner)
      setActivePinia(pinia)
      const assistant = useAssistantStore(pinia)
      if (openOptions?.hostSnapshot !== undefined) {
        assistant.setHostSnapshot(openOptions.hostSnapshot)
      }
      if (openOptions?.hiddenBinding !== undefined) {
        assistant.setHiddenBinding(openOptions.hiddenBinding)
      }
      if (openOptions?.prompt) {
        if (openOptions.autoSend) {
          if (openOptions.newSession) assistant.open({ query: openOptions.prompt })
          else {
            if (!assistant.visible) assistant.open()
            assistant.ask(openOptions.prompt)
          }
        } else {
          if (!assistant.visible) assistant.open()
          assistant.prefill(openOptions.prompt, {
            newSession: openOptions.newSession,
            binding: openOptions.hiddenBinding,
          })
        }
      } else {
        assistant.open()
      }
    },
    closeAssistant() {
      setActivePinia(pinia)
      useAssistantStore(pinia).close()
    },
    async listSessions(page, signal, keyword = '') {
      if (!login) throw new Error('WeKnora 尚未完成登录')
      await login
      signal.throwIfAborted()
      const version = generation
      const result = await getSessionsList(page, WEKNORA_PAGE_SIZE, 'web', undefined, keyword, signal)
      signal.throwIfAborted()
      if (version !== generation) throw new DOMException('登录身份已变化', 'AbortError')
      if (!result.success || (result.data != null && !Array.isArray(result.data))) throw new Error('对话列表加载失败')
      return {
        data: (result.data ?? []).filter((item: any) => typeof item?.id === 'string' && item.id),
        total: Number(result.total) || 0,
      }
    },
    async clear() {
      reset()
    },
    async destroy() {
      reset()
      root.remove()
      overlays.remove()
      assistantRoot.remove()
      assistantOverlays.remove()
      removeAfterEach()
      window.removeEventListener(SESSION_MUTATION_EVENT, onSessionsChanged)
      clearAssistantHostBridge()
      setEmbeddedRoots([])
    },
  }
}
