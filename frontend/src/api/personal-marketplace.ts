import { del, get, post } from '@/utils/request'

export type PersonalMarketplaceKind = 'skill' | 'mcp'
export type PersonalSkillStage = 'queued' | 'validating' | 'resolving' | 'building' | 'verifying' | 'ready' | 'failed' | 'cancelled'
export interface PersonalSkillTask {
  id: string
  install_id: string
  version_id: string
  status: PersonalSkillStage
  attempts: number
  error_code?: string
  error_message?: string
}
export interface PersonalMarketplaceInstall {
  id: string
  kind: PersonalMarketplaceKind
  marketplace_id: string
  name: string
  description: string
  version: string
  content_hash: string
  mcp_service_id?: string
  created_at: string
  skill_bundle?: boolean
  active_version_id?: string
  pending_version_id?: string
  build_task?: PersonalSkillTask
}

export async function listPersonalMarketplace(kind?: PersonalMarketplaceKind): Promise<PersonalMarketplaceInstall[]> {
  const result = await get<{ data: PersonalMarketplaceInstall[] }>(
    `/api/v1/marketplace/personal${kind ? `?kind=${kind}` : ''}`,
  )
  return result.data || []
}

export async function installPersonalMarketplace(kind: PersonalMarketplaceKind, id: string, inputs: Record<string, string> = {}) {
  const result = await post<{ data: PersonalMarketplaceInstall; task?: PersonalSkillTask }>(
    `/api/v1/marketplace/personal/${kind}/${encodeURIComponent(id)}`, { inputs },
  )
  return result.task ? { ...result.data, build_task: result.task } : result.data
}

export function controlPersonalSkillTask(id: string, action: 'cancel' | 'retry') {
  return post<{ data: PersonalSkillTask }>(`/api/v1/marketplace/personal-skill-tasks/${encodeURIComponent(id)}/${action}`, {})
}

export async function getPersonalSkillFiles(version: string): Promise<string[]> {
  const result = await get<{data: {path: string}[]}>(`/api/v1/marketplace/personal-skill-versions/${encodeURIComponent(version)}/files`)
  return result.data.map(file => file.path)
}

export async function getPersonalSkillFile(version: string, path: string): Promise<string> {
  const result = await get<{data: {content: string}}>(`/api/v1/marketplace/personal-skill-versions/${encodeURIComponent(version)}/file?path=${encodeURIComponent(path)}`)
  return result.data.content
}

export async function getPersonalInstruction(id: string): Promise<{markdown: string; files: string[]}> {
  const result = await get<{data: {markdown: string; files: string[]}}>(`/api/v1/marketplace/personal/skill/${encodeURIComponent(id)}/definition`)
  return result.data
}

export function uninstallPersonalMarketplace(kind: PersonalMarketplaceKind, id: string) {
  return del(`/api/v1/marketplace/personal/${kind}/${encodeURIComponent(id)}`)
}
