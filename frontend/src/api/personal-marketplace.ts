import { del, get, post } from '@/utils/request'

export type PersonalMarketplaceKind = 'skill' | 'mcp'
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
}

export async function listPersonalMarketplace(kind?: PersonalMarketplaceKind): Promise<PersonalMarketplaceInstall[]> {
  const result = await get<{ data: PersonalMarketplaceInstall[] }>(
    `/api/v1/marketplace/personal${kind ? `?kind=${kind}` : ''}`,
  )
  return result.data || []
}

export async function installPersonalMarketplace(kind: PersonalMarketplaceKind, id: string, inputs: Record<string, string> = {}) {
  const result = await post<{ data: PersonalMarketplaceInstall }>(
    `/api/v1/marketplace/personal/${kind}/${encodeURIComponent(id)}`, { inputs },
  )
  return result.data
}

export function uninstallPersonalMarketplace(kind: PersonalMarketplaceKind, id: string) {
  return del(`/api/v1/marketplace/personal/${kind}/${encodeURIComponent(id)}`)
}
