import assert from 'node:assert/strict'
import test from 'node:test'
import { personalSkillRuntime, skillMentionMode, skillMentionItems } from './personalSkills'

test('platform defaults and managed generations use personal installation, never a shared image install', () => {
  const configs = [
    { id: 'platform', config: { platform_managed: true } },
    { id: 'custom', config: {} },
  ]
  assert.equal(personalSkillRuntime(false, '', configs), true)
  assert.equal(personalSkillRuntime(false, 'platform', configs), true)
  assert.equal(personalSkillRuntime(false, 'custom', configs), false)
  assert.equal(personalSkillRuntime(false, 'missing', configs), false)
  assert.equal(personalSkillRuntime(false, '-', configs), false)
  assert.equal(personalSkillRuntime(true, '', configs), false)
})

test('inherited skill mentions follow execution policy without enabling none or unknown modes', () => {
  assert.equal(skillMentionMode('inherit', '', false), 'all')
  assert.equal(skillMentionMode(undefined, '', false), 'all')
  assert.equal(skillMentionMode('inherit', 'platform', false), 'all')
  assert.equal(skillMentionMode('', 'custom', false), 'none')
  assert.equal(skillMentionMode('inherit', '', true), 'none')
  assert.equal(skillMentionMode('none', '', false), 'none')
  assert.equal(skillMentionMode('unknown', '', false), 'none')
  assert.equal(skillMentionMode('selected', '', false), 'selected')
})

test('@ offers only executable installed skills and preserves the canonical name in the outgoing mention', () => {
  const installed = [
    { name: 'crop-calendar-planner', description: '农事日历' },
    { name: 'farming-cost-profit-analyzer', description: '成本分析' },
  ]
  const mentions = skillMentionItems(installed, true, 'all', [], '农事')
  assert.deepEqual(mentions, [{ id: 'crop-calendar-planner', name: 'crop-calendar-planner',
    type: 'skill', skillName: 'crop-calendar-planner', description: '农事日历' }])
  assert.deepEqual(skillMentionItems(installed, true, 'selected', ['farming-cost-profit-analyzer'], '').map(x => x.id), ['farming-cost-profit-analyzer'])
  assert.deepEqual(skillMentionItems(installed, true, 'selected', [], ''), [])
  assert.deepEqual(skillMentionItems(installed, true, 'none', [], ''), [])
  assert.deepEqual(skillMentionItems(installed, false, 'all', [], ''), [])
  assert.deepEqual(skillMentionItems([], true, 'all', [], ''), [])
})

test('@ displays localized Chinese skill names while keeping canonical slugs and supporting Chinese search', () => {
  const installed = [
    { name: 'crop-disease-diagnosis', description: '鉴别真菌、细菌、病毒及虫害类型' },
    { name: 'custom-local-skill', description: '自定义技能' },
  ]
  const displayNames = new Map([['crop-disease-diagnosis', '作物病虫害智能诊断']])
  const byZh = skillMentionItems(installed, true, 'all', [], '病虫害', displayNames)
  assert.deepEqual(byZh, [{
    id: 'crop-disease-diagnosis',
    name: '作物病虫害智能诊断',
    type: 'skill',
    skillName: 'crop-disease-diagnosis',
    description: '鉴别真菌、细菌、病毒及虫害类型',
  }])
  const bySlug = skillMentionItems(installed, true, 'all', [], 'crop-disease', displayNames)
  assert.equal(bySlug.length, 1)
  assert.equal(bySlug[0]?.name, '作物病虫害智能诊断')
  assert.equal(bySlug[0]?.skillName, 'crop-disease-diagnosis')
  const fallback = skillMentionItems(installed, true, 'all', [], 'custom-local', displayNames)
  assert.equal(fallback[0]?.name, 'custom-local-skill')
})
