export interface HostPageSnapshot {
  schema_version: '1.0'
  page_key: string
  section?: string
  title: string
  scope_label?: string
  role?: 'manager' | 'collector'
  updated_at?: string
  metrics?: Record<string, string | number | boolean | null>
  highlights?: string[]
}

export interface HiddenAssistantBinding {
  kind: 'stage_report'
  node_id: string
  report_id?: string
  scene?: 'report' | 'ppt' | 'paper'
  title?: string
}

export interface AssistantLayoutState {
  open: boolean
  layout: 'docked' | 'floating'
  width: number
}

export interface StageReportActionPayload {
  binding: HiddenAssistantBinding
  markdown: string
}

export interface WeKnoraHostBridgeHooks {
  /** Returns the current host user's 6 Sumfen headers in memory (Plan A). */
  getHostHeaders?: () => Record<string, string>
  /** Notifies the embedding host when assistant visibility/layout/width changes. */
  onAssistantLayoutChange?: (state: AssistantLayoutState) => void
  /** Invoked when the user clicks "采纳并保存至阶段成果" on a bound report. */
  onAcceptStageReport?: (payload: StageReportActionPayload) => Promise<void> | void
  /** Invoked when the user clicks "暂不保存 / 放弃" on a bound draft report. */
  onDiscardStageReport?: (binding: HiddenAssistantBinding) => Promise<void> | void
  /** When true, host controls assistant visibility instead of sessionStorage restore(). */
  embeddedHostMode?: boolean
  /** Optional portal target for floating assistant in embedded mode. */
  assistantOverlayTarget?: string
}
