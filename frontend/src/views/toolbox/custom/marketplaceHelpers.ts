import type { SkillCatalogItem } from '@/api/skill'
import type { MCPService } from '@/api/mcp-service'
import type { MarketplaceMCPInputField, MarketplaceMCPItem, MarketplaceSkillItem } from './marketplaceApi'

export const ALL_CATEGORY = '__all__'

export interface MarketBadgePalette {
  bg: string
  color: string
  border: string
}

const BADGE_PALETTES: MarketBadgePalette[] = [
  { bg: 'rgba(0, 168, 112, 0.12)', color: '#008858', border: 'rgba(0, 168, 112, 0.24)' },
  { bg: 'rgba(47, 124, 246, 0.12)', color: '#2063D6', border: 'rgba(47, 124, 246, 0.24)' },
  { bg: 'rgba(124, 92, 255, 0.12)', color: '#6142D9', border: 'rgba(124, 92, 255, 0.24)' },
  { bg: 'rgba(227, 115, 24, 0.12)', color: '#C25B0A', border: 'rgba(227, 115, 24, 0.24)' },
  { bg: 'rgba(8, 145, 178, 0.12)', color: '#0E7490', border: 'rgba(8, 145, 178, 0.24)' },
  { bg: 'rgba(217, 70, 143, 0.12)', color: '#BE185D', border: 'rgba(217, 70, 143, 0.24)' },
]

export function getMarketBadgePalette(seed: string): MarketBadgePalette {
  let hash = 0
  for (let i = 0; i < seed.length; i++) {
    hash = ((hash << 5) - hash + seed.charCodeAt(i)) | 0
  }
  return BADGE_PALETTES[Math.abs(hash) % BADGE_PALETTES.length]
}

export function getMarketInitial(title: string): string {
  const trimmed = (title || '').trim()
  if (!trimmed) return '?'
  return Array.from(trimmed)[0].toUpperCase()
}

export function extractCategories(items: Array<{ category?: string }>): string[] {
  const seen = new Set<string>()
  const result: string[] = []
  for (const item of items) {
    const cat = (item.category || '').trim()
    if (!cat || seen.has(cat)) continue
    seen.add(cat)
    result.push(cat)
  }
  return result
}

export function filterMarketplaceItems<
  T extends { title?: string; name?: string; skill_name?: string; description?: string; category?: string; tags?: string[] },
>(items: T[], category: string, query: string): T[] {
  const q = query.trim().toLowerCase()
  return items.filter((item) => {
    if (category && category !== ALL_CATEGORY && (item.category || '').trim() !== category) {
      return false
    }
    if (!q) return true
    const haystack = [
      item.title,
      item.name,
      item.skill_name,
      item.description,
      item.category,
      ...(item.tags || []),
    ]
      .filter(Boolean)
      .join(' ')
      .toLowerCase()
    return haystack.includes(q)
  })
}

export function findInstalledCatalogSkill(
  marketSkill: Pick<MarketplaceSkillItem, 'id' | 'skill_name'>,
  catalogItems: SkillCatalogItem[],
): SkillCatalogItem | undefined {
  const target = (marketSkill.skill_name || marketSkill.id || '').trim().toLowerCase()
  if (!target) return undefined
  return catalogItems.find((item) => (item.name || '').trim().toLowerCase() === target)
}

function normalizeUrl(url: string | undefined): string {
  return (url || '').trim().replace(/\/+$/, '').toLowerCase()
}

export function findInstalledMcpService(
  marketMcp: Pick<MarketplaceMCPItem, 'name' | 'title' | 'url'>,
  services: MCPService[],
): MCPService | undefined {
  const targetName = (marketMcp.name || marketMcp.title || '').trim().toLowerCase()
  const targetUrl = normalizeUrl(marketMcp.url)
  return services.find((svc) => {
    if (targetName && (svc.name || '').trim().toLowerCase() === targetName) return true
    if (targetUrl && normalizeUrl(svc.url) === targetUrl) return true
    return false
  })
}

/**
 * Build an official POST /api/v1/mcp-services payload from a marketplace MCP template
 * plus optional user-provided input values (dot-path keys like `url`, `auth_config.token`,
 * `headers.X-Token`, `env_vars.API_KEY`).
 */
export function buildMcpCreatePayload(
  item: MarketplaceMCPItem,
  userInputs: Record<string, string> = {},
): Partial<MCPService> {
  const payload: Record<string, any> = {
    name: item.name || item.title || item.id,
    description: item.description || '',
    usage_instructions: item.usage_instructions || undefined,
    enabled: true,
    transport_type: item.transport_type || 'http-streamable',
    url: item.url || undefined,
    headers: item.headers ? { ...item.headers } : undefined,
    auth_config: item.auth_config ? { ...item.auth_config } : undefined,
    advanced_config: item.advanced_config ? { ...item.advanced_config } : undefined,
    stdio_config: item.stdio_config
      ? { command: item.stdio_config.command, args: [...(item.stdio_config.args || [])] }
      : undefined,
    env_vars: item.env_vars ? { ...item.env_vars } : undefined,
  }

  for (const [rawKey, rawVal] of Object.entries(userInputs)) {
    const val = (rawVal ?? '').trim()
    const key = rawKey.trim()
    if (!key) continue

    if (!key.includes('.')) {
      if (val) payload[key] = val
      continue
    }

    const [section, field] = key.split('.', 2)
    if (!section || !field) continue
    if (!val) continue
    if (!payload[section] || typeof payload[section] !== 'object') {
      payload[section] = {}
    }
    payload[section][field] = val
  }

  // If auth_config declares bearer/api_key but no credential was supplied, clear auth_type
  // so servers without auth don't fail validation.
  if (payload.auth_config) {
    const authType = payload.auth_config.auth_type
    if (authType === 'bearer' && !payload.auth_config.token) {
      delete payload.auth_config.auth_type
    }
    if (authType === 'api_key' && !payload.auth_config.api_key) {
      delete payload.auth_config.auth_type
    }
    if (Object.keys(payload.auth_config).length === 0) {
      delete payload.auth_config
    }
  }

  return payload as Partial<MCPService>
}

/**
 * 从浏览器缓存 `weknora_user` 读取当前用户 `id`（若不可用则回退到 authStore.currentUserId）。
 */
export function readCachedWeknoraUserId(fallbackUserId?: string): string {
  if (typeof globalThis !== 'undefined' && 'localStorage' in globalThis && globalThis.localStorage) {
    try {
      const raw = globalThis.localStorage.getItem('weknora_user')
      if (raw) {
        const parsed = JSON.parse(raw)
        const id = parsed?.id ?? parsed?.user?.id
        if (id !== undefined && id !== null && String(id).trim()) {
          return String(id).trim()
        }
      }
    } catch {
      // Ignore malformed cached user payload and fall back to store ID
    }
  }
  return String(fallbackUserId || '').trim()
}

/** 仅返回需要用户在弹窗中手动填写的参数（排除声明了 auto_source 的自动注入项）。 */
export function getManualMcpInputs(item: Pick<MarketplaceMCPItem, 'required_inputs'>): MarketplaceMCPInputField[] {
  return (item.required_inputs || []).filter((field) => !field.auto_source)
}

/** 解析市场 MCP 模板中声明了 `auto_source` 的自动注入参数（如 `weknora_user.id` -> `headers.X-Company-User-Id`）。 */
export function resolveAutoMcpInputs(
  item: Pick<MarketplaceMCPItem, 'required_inputs'>,
  fallbackUserId?: string,
): Record<string, string> {
  const resolved: Record<string, string> = {}
  for (const field of item.required_inputs || []) {
    if (field.auto_source === 'weknora_user.id') {
      const userId = readCachedWeknoraUserId(fallbackUserId)
      if (userId) {
        resolved[field.key] = userId
      }
    }
  }
  return resolved
}
