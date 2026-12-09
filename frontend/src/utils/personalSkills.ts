import type { SkillInfo } from '@/api/skill'
import type { MentionItem } from '@/types/mention'

type SkillConfig = { id: string; config?: { platform_managed?: boolean } }
export type SkillMentionMode = 'all' | 'selected' | 'none'

/** Missing binding inherits the platform runtime; explicit custom/Lite targets stay unchanged. */
export function personalSkillRuntime(hostOnly: boolean, configId: string | undefined, configs: SkillConfig[]): boolean {
  if (hostOnly) return false
  const id = configId?.trim() || ''
  return !id || configs.some(row => row.id === id && row.config?.platform_managed === true)
}

/** Mirrors the server's deriveSkillScope: inherit is not an opt-out. */
export function skillMentionMode(mode: string | undefined, configId: string | undefined, hostOnly: boolean): SkillMentionMode {
  if (mode === 'all' || mode === 'selected' || mode === 'none') return mode
  if ((!mode || mode === 'inherit') && !hostOnly && (!configId || mode === 'inherit')) return 'all'
  return 'none'
}

export function resolveSkillDisplayName(
  skillName: string,
  displayNames?: ReadonlyMap<string, string>,
): string {
  if (!displayNames || !skillName) return skillName
  const key = skillName.trim().toLowerCase()
  return displayNames.get(key) || displayNames.get(skillName) || skillName
}

/** Only consume the authenticated executable-skill response, never the marketplace/catalog. */
export function skillMentionItems(
  skills: SkillInfo[],
  available: boolean,
  mode: SkillMentionMode,
  selected: string[],
  query: string,
  displayNames?: ReadonlyMap<string, string>,
): MentionItem[] {
  if (!available || mode === 'none') return []
  const keyword = query.toLowerCase()
  return skills
    .filter(skill => mode !== 'selected' || selected.includes(skill.name))
    .map(skill => ({
      skill,
      displayName: resolveSkillDisplayName(skill.name, displayNames),
    }))
    .filter(({ skill, displayName }) =>
      !keyword
      || displayName.toLowerCase().includes(keyword)
      || skill.name.toLowerCase().includes(keyword)
      || skill.description?.toLowerCase().includes(keyword))
    .map(({ skill, displayName }) => ({
      id: skill.name,
      name: displayName,
      type: 'skill',
      skillName: skill.name,
      description: skill.description || '',
    }))
}
