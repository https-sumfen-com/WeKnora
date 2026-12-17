import { get, getDown } from '@/utils/request'

export interface MarketplaceSkillItem {
  id: string
  skill_name: string
  title: string
  description: string
  category: string
  tags: string[]
  featured: boolean
  version?: string
  author?: string
  icon_data_url?: string
  source_kind: 'dir' | 'zip'
  has_scripts: boolean
  order: number
}

export interface MarketplaceMCPInputField {
  key: string
  label: string
  placeholder?: string
  default_value?: string
  auto_source?: string
  secret?: boolean
  required?: boolean
}

export interface MarketplaceMCPItem {
  id: string
  title: string
  name: string
  description: string
  usage_instructions?: string
  category: string
  tags: string[]
  featured: boolean
  author?: string
  icon_data_url?: string
  order: number
  transport_type: 'sse' | 'http-streamable' | 'stdio'
  url?: string
  headers?: Record<string, string>
  auth_config?: Record<string, any>
  advanced_config?: Record<string, any>
  stdio_config?: {
    command: 'uvx' | 'npx'
    args: string[]
  }
  env_vars?: Record<string, string>
  required_inputs?: MarketplaceMCPInputField[]
}

export interface MarketplaceSkillDetail {
  id: string
  markdown: string
  files: string[]
}

export async function listMarketplaceSkills(): Promise<MarketplaceSkillItem[]> {
  const res = await get<{ success?: boolean; data?: MarketplaceSkillItem[] }>('/api/v1/marketplace/skills')
  return Array.isArray(res?.data) ? res.data : []
}

export async function getMarketplaceSkillDetail(id: string): Promise<MarketplaceSkillDetail | null> {
  const res = await get<{ success?: boolean; data?: MarketplaceSkillDetail }>(
    `/api/v1/marketplace/skills/${encodeURIComponent(id)}/detail`,
  )
  return res?.data ?? null
}

export async function downloadMarketplaceSkillBundle(id: string): Promise<File> {
  const blob = await getDown(`/api/v1/marketplace/skills/${encodeURIComponent(id)}/bundle`)
  return new File([blob], `${id}.zip`, { type: 'application/zip' })
}

export async function listMarketplaceMCP(): Promise<MarketplaceMCPItem[]> {
  const res = await get<{ success?: boolean; data?: MarketplaceMCPItem[] }>('/api/v1/marketplace/mcp')
  return Array.isArray(res?.data) ? res.data : []
}
