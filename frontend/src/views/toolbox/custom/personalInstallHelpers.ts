import type { PersonalMarketplaceInstall } from '@/api/personal-marketplace'
import type { MarketplaceMCPItem, MarketplaceSkillItem } from './marketplaceApi'

function normalizeKey(value?: string): string {
  return (value || '').trim().toLowerCase()
}

export function indexMarketplaceSkills(items: MarketplaceSkillItem[]): Map<string, MarketplaceSkillItem> {
  const map = new Map<string, MarketplaceSkillItem>()
  for (const item of items) {
    for (const key of [item.id, item.skill_name, item.title]) {
      const norm = normalizeKey(key)
      if (norm && !map.has(norm)) map.set(norm, item)
    }
  }
  return map
}

export function indexMarketplaceMCP(items: MarketplaceMCPItem[]): Map<string, MarketplaceMCPItem> {
  const map = new Map<string, MarketplaceMCPItem>()
  for (const item of items) {
    for (const key of [item.id, item.name, item.title]) {
      const norm = normalizeKey(key)
      if (norm && !map.has(norm)) map.set(norm, item)
    }
  }
  return map
}

export function resolvePersonalSkillItem(
  row: Pick<PersonalMarketplaceInstall, 'marketplace_id' | 'name'>,
  skillMap: ReadonlyMap<string, MarketplaceSkillItem>,
): MarketplaceSkillItem | undefined {
  return skillMap.get(normalizeKey(row.marketplace_id)) ?? skillMap.get(normalizeKey(row.name))
}

export function resolvePersonalMcpItem(
  row: Pick<PersonalMarketplaceInstall, 'marketplace_id' | 'name'>,
  mcpMap: ReadonlyMap<string, MarketplaceMCPItem>,
): MarketplaceMCPItem | undefined {
  return mcpMap.get(normalizeKey(row.marketplace_id)) ?? mcpMap.get(normalizeKey(row.name))
}

export function resolvePersonalDisplayName(
  row: Pick<PersonalMarketplaceInstall, 'kind' | 'marketplace_id' | 'name'>,
  skillMap: ReadonlyMap<string, MarketplaceSkillItem>,
  mcpMap: ReadonlyMap<string, MarketplaceMCPItem>,
): string {
  if (row.kind === 'skill') {
    const item = resolvePersonalSkillItem(row, skillMap)
    if (item?.title?.trim()) return item.title.trim()
  } else {
    const item = resolvePersonalMcpItem(row, mcpMap)
    if (item?.title?.trim()) return item.title.trim()
  }
  return row.name
}

export function resolvePersonalIconDataUrl(
  row: Pick<PersonalMarketplaceInstall, 'kind' | 'marketplace_id' | 'name'>,
  skillMap: ReadonlyMap<string, MarketplaceSkillItem>,
  mcpMap: ReadonlyMap<string, MarketplaceMCPItem>,
): string | undefined {
  if (row.kind === 'skill') {
    return resolvePersonalSkillItem(row, skillMap)?.icon_data_url
  }
  return resolvePersonalMcpItem(row, mcpMap)?.icon_data_url
}
