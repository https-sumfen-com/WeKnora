import assert from 'node:assert/strict'
import test from 'node:test'
import {
  clearAssistantHostBridge,
  configureAssistantHostBridge,
  getAssistantOverlayTarget,
  getHostCallerHeaders,
  isEmbeddedAssistantHost,
} from './assistantHostBridge.ts'

test('assistantHostBridge relays only the 6 allowlisted headers and resets cleanly', () => {
  clearAssistantHostBridge()
  assert.equal(isEmbeddedAssistantHost(), false)
  assert.equal(getAssistantOverlayTarget(), 'body')
  assert.deepEqual(getHostCallerHeaders(), {})

  configureAssistantHostBridge({
    embeddedHostMode: true,
    assistantOverlayTarget: '#weknora-assistant-overlays',
    getHostHeaders: () => ({
      token: ' tok ',
      cid: 'c1',
      'entity-id': 'e1',
      'entity-info-id': 'ei1',
      'terminal-id': 't1',
      'terminal-type': 'SaaS',
      'x-unexpected': 'should-drop',
    }),
  })

  assert.equal(isEmbeddedAssistantHost(), true)
  assert.equal(getAssistantOverlayTarget(), '#weknora-assistant-overlays')
  assert.deepEqual(getHostCallerHeaders(), {
    token: 'tok',
    cid: 'c1',
    'entity-id': 'e1',
    'entity-info-id': 'ei1',
    'terminal-id': 't1',
    'terminal-type': 'SaaS',
  })
  clearAssistantHostBridge()
})
