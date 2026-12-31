import { configureEmbedded } from './environment'
import type { EmbeddedClient, EmbeddedOptions } from './contracts'

export * from './contracts'

let client: EmbeddedClient | undefined

function loadResource(element: HTMLLinkElement | HTMLScriptElement) {
  return new Promise<void>((resolve, reject) => {
    element.onload = () => resolve()
    element.onerror = () => { element.remove(); reject(new Error('WeKnora 静态资源加载失败')) }
    document.head.appendChild(element)
  })
}

let assets: Promise<void> | undefined
function loadAssets(base: URL) {
  return assets ??= (async () => {
    const style = document.createElement('link')
    style.rel = 'stylesheet'
    style.href = new URL('weknora.css', base).href
    const icons = document.createElement('script')
    icons.src = new URL('tdesign-icons/0.4.1/fonts/index.js', base).href
    await Promise.all([loadResource(style), loadResource(icons)])
  })().catch(error => { assets = undefined; throw error })
}

export function createEmbeddedClient(options: EmbeddedOptions): EmbeddedClient {
  if (client) return client
  const base = new URL(options.assetsBaseUrl, window.location.href)
  configureEmbedded(options, base.href)
  let pending: Promise<EmbeddedClient> | undefined
  let loaded: EmbeddedClient | undefined
  const runtime = () => pending ??= Promise.all([import('./runtime'), loadAssets(base)])
    .then(([module]) => {
      loaded = module.createRuntime(options)
      return loaded
    })
    .catch(error => { pending = undefined; loaded = undefined; throw error })
  client = {
    authenticate: async identity => (await runtime()).authenticate(identity),
    mount: async (element, path) => (await runtime()).mount(element, path),
    deactivate: element => { void pending?.then(value => value.deactivate(element), () => {}) },
    mountAssistant: async element => (await runtime()).mountAssistant(element),
    unmountAssistant: () => { void pending?.then(value => value.unmountAssistant(), () => {}) },
    setHostPageContext: snapshot => { void pending?.then(value => value.setHostPageContext(snapshot), () => {}) },
    getPageSummary: () => loaded?.getPageSummary?.() ?? null,
    requestAssistantNudge: async (snapshot, nudgeOptions) =>
      (await runtime()).requestAssistantNudge?.(snapshot, nudgeOptions) ?? null,
    openAssistant: async openOptions => (await runtime()).openAssistant(openOptions),
    closeAssistant: () => { void pending?.then(value => value.closeAssistant(), () => {}) },
    listSessions: async (page, signal, keyword) => (await runtime()).listSessions(page, signal, keyword),
    clear: async () => { if (pending) await (await pending).clear() },
    destroy: async () => {
      if (pending) await (await pending).destroy()
      loaded = undefined
      client = undefined
    },
  }
  return client
}
