import type {
  AssistantLayoutState,
  HiddenAssistantBinding,
  HostPageSnapshot,
  StageReportActionPayload,
} from '../types/assistantHost'
import type {
  AssistantNudgePayload,
  RequestAssistantNudgeOptions,
} from '../api/assistant/nudge'

export type {
  AssistantLayoutState,
  AssistantNudgePayload,
  HiddenAssistantBinding,
  HostPageSnapshot,
  RequestAssistantNudgeOptions,
  StageReportActionPayload,
}

export type HostIdentity = Record<string, string | number | undefined>

export interface OpenAssistantOptions {
  hostSnapshot?: HostPageSnapshot
  prompt?: string
  autoSend?: boolean
  hiddenBinding?: HiddenAssistantBinding | null
  newSession?: boolean
}

export interface EmbeddedOptions {
  assetsBaseUrl: string
  apiBaseUrl?: string
  sumfenLoginBaseUrl?: string
  getHostHeaders?: () => Record<string, string>
  onNavigate?: (path: string) => void
  onSessionsChanged?: () => void
  onAuthRequired?: () => void
  onAssistantLayoutChange?: (state: AssistantLayoutState) => void
  onAcceptStageReport?: (payload: StageReportActionPayload) => Promise<void> | void
  onDiscardStageReport?: (binding: HiddenAssistantBinding) => Promise<void> | void
}

export interface SessionSummary {
  id: string
  title: string
  created_at: string
  updated_at?: string
}

export interface EmbeddedPageSummary {
  title: string
  view?: string
  path: string
}

export interface EmbeddedClient {
  authenticate(identity: HostIdentity): Promise<void>
  mount(container: HTMLElement, path: string): Promise<void>
  deactivate(container: HTMLElement): void
  mountAssistant(container: HTMLElement): Promise<void>
  unmountAssistant(): void
  setHostPageContext(snapshot: HostPageSnapshot | null): void
  getPageSummary?(): EmbeddedPageSummary | null
  requestAssistantNudge?(
    snapshot: HostPageSnapshot,
    options?: RequestAssistantNudgeOptions,
  ): Promise<AssistantNudgePayload | null>
  openAssistant(options?: OpenAssistantOptions): Promise<void>
  closeAssistant(): void
  listSessions(page: number, signal: AbortSignal, keyword?: string): Promise<{ data: SessionSummary[]; total: number }>
  clear(): Promise<void>
  destroy(): Promise<void>
}

export interface EmbeddedModule {
  createEmbeddedClient(options: EmbeddedOptions): EmbeddedClient
}

export const WEKNORA_PAGE_SIZE = 30

export function getIdentityKey(identity: HostIdentity) {
  return JSON.stringify(['cid', 'token', 'terminal-id', 'terminal-type', 'entity-id', 'entity-info-id'].map(key => String(identity[key] ?? '')))
}
