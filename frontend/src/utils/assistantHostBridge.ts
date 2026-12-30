import type {
  AssistantLayoutState,
  HiddenAssistantBinding,
  StageReportActionPayload,
  WeKnoraHostBridgeHooks,
} from '@/types/assistantHost'

let hooks: WeKnoraHostBridgeHooks = {}

export function configureAssistantHostBridge(next: WeKnoraHostBridgeHooks) {
  hooks = { ...next }
}

export function clearAssistantHostBridge() {
  hooks = {}
}

export function isEmbeddedAssistantHost() {
  return Boolean(hooks.embeddedHostMode)
}

export function getAssistantOverlayTarget(): string {
  return hooks.assistantOverlayTarget || 'body'
}

export function getHostCallerHeaders(): Record<string, string> {
  try {
    const raw = hooks.getHostHeaders?.()
    if (!raw) return {}
    const out: Record<string, string> = {}
    for (const key of ['token', 'cid', 'entity-id', 'entity-info-id', 'terminal-id', 'terminal-type']) {
      const value = raw[key]
      if (value != null && String(value).trim() !== '') out[key] = String(value).trim()
    }
    return out
  } catch {
    return {}
  }
}

export function notifyAssistantLayoutChange(state: AssistantLayoutState) {
  hooks.onAssistantLayoutChange?.(state)
}

export function acceptBoundStageReport(payload: StageReportActionPayload) {
  return hooks.onAcceptStageReport?.(payload)
}

export function discardBoundStageReport(binding: HiddenAssistantBinding) {
  return hooks.onDiscardStageReport?.(binding)
}
