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
