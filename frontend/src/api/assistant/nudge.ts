import { post } from '@/utils/request'
import type { HostPageSnapshot } from '@/types/assistantHost'

export interface AssistantNudgePayload {
  bubble: string
  prompt: string
  model_id?: string
}

export interface RequestAssistantNudgeOptions {
  recentBubbles?: string[]
  signal?: AbortSignal
}

export async function requestAssistantNudge(
  snapshot: HostPageSnapshot,
  options?: RequestAssistantNudgeOptions,
): Promise<AssistantNudgePayload | null> {
  try {
    const res = (await post(
      '/api/v1/assistant/nudge',
      {
        snapshot,
        recent_bubbles: options?.recentBubbles?.slice(0, 5),
      },
      {
        timeout: 8000,
        ...(options?.signal ? { signal: options.signal } : {}),
      },
    )) as { success?: boolean; data?: AssistantNudgePayload } | undefined
    if (!res?.success || !res.data?.bubble || !res.data?.prompt) return null
    return res.data
  } catch {
    return null
  }
}
