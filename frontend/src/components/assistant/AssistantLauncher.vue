<template>
  <div v-if="assistant.entry === 'launcher' && !assistant.visible" class="assistant-stage" :style="actorStyle">
    <t-tooltip :content="tooltipText" placement="left">
      <button
        type="button"
        class="assistant-launcher"
        data-guide="assistant-entry"
        data-assistant-ignore
        :aria-label="name"
        @mouseenter="hovered = true"
        @mouseleave="hovered = false"
        @focus="hovered = true"
        @blur="hovered = false"
        @click="handleOpen"
      >
        <AssistantMascotAvatar
          ref="avatarRef"
          :size="68"
          :mood="avatarMood"
          :running="runningDir"
          :gaze-hint="gazeHint"
        />
      </button>
    </t-tooltip>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAssistantStore } from '@/stores/assistant'
import AssistantMascotAvatar, { type AssistantMascotMood } from './AssistantMascotAvatar.vue'

type LauncherPose = 'peek-corner' | 'peek-bottom' | 'roam' | 'greeting'

const { t } = useI18n()
const assistant = useAssistantStore()
const hovered = ref(false)
const avatarRef = shallowRef<InstanceType<typeof AssistantMascotAvatar> | null>(null)
const name = computed(() => assistant.displayName || t('assistant.title'))

const stagePose = ref<LauncherPose>('peek-corner')
const stageX = ref(18)
const stageY = ref(4)
const stageTilt = ref(-10)
const stageDurationMs = ref(680)
const stageCurve = ref('cubic-bezier(0.22, 1, 0.36, 1)')
const runningDir = ref<'left' | 'right' | null>(null)
const gazeHint = ref<'left' | 'right' | null>(null)
const autoMood = ref<AssistantMascotMood>('idle')
const reducedMotion = ref(false)

let roamTimer: number | null = null
let returnTimer: number | null = null
let roamToken = 0
let sceneIndex = 0
let mediaQuery: MediaQueryList | null = null
const subTimers = new Set<number>()

const avatarMood = computed<AssistantMascotMood>(() => (hovered.value ? 'happy' : autoMood.value))

const tooltipText = computed(() => name.value)

const actorStyle = computed(() => ({
  transform: `translate3d(${stageX.value}px, ${stageY.value}px, 0) rotate(${stageTilt.value}deg)`,
  transitionDuration: `${stageDurationMs.value}ms`,
  transitionTimingFunction: stageCurve.value,
}))

function clearSubTimers() {
  for (const id of subTimers) window.clearTimeout(id)
  subTimers.clear()
}

function stopRoamCycle() {
  roamToken += 1
  if (roamTimer !== null) {
    window.clearTimeout(roamTimer)
    roamTimer = null
  }
  clearSubTimers()
  runningDir.value = null
  gazeHint.value = null
}

function cancelReturnTimer() {
  if (returnTimer !== null) {
    window.clearTimeout(returnTimer)
    returnTimer = null
  }
}

function waitMs(ms: number, token: number): Promise<boolean> {
  return new Promise(resolve => {
    const id = window.setTimeout(() => {
      subTimers.delete(id)
      resolve(token === roamToken)
    }, ms)
    subTimers.add(id)
  })
}

function moveStage(
  x: number,
  y: number,
  tilt: number,
  durationMs: number,
  pose: LauncherPose,
  dir: 'left' | 'right' | null = null,
  curve = 'cubic-bezier(0.22, 1, 0.36, 1)',
) {
  stagePose.value = pose
  stageDurationMs.value = durationMs
  stageCurve.value = curve
  runningDir.value = dir
  stageX.value = x
  stageY.value = y
  stageTilt.value = tilt
}

function settleToPeekCorner(durationMs = 760) {
  autoMood.value = 'idle'
  gazeHint.value = null
  if (reducedMotion.value) {
    moveStage(-12, -4, 0, 200, 'roam', null)
    return
  }
  moveStage(18, 4, -10, durationMs, 'peek-corner', null, 'cubic-bezier(0.32, 0.08, 0.24, 1)')
}

async function glideToDest(destX: number, destY: number, token: number): Promise<boolean> {
  autoMood.value = 'idle'
  gazeHint.value = 'left'
  if (!(await waitMs(240, token))) return false
  gazeHint.value = null
  const glideMs = Math.max(860, Math.min(1260, Math.round(Math.abs(stageX.value - destX) * 5.2 + 520)))
  moveStage(destX, destY, 0, glideMs, 'roam', 'left', 'cubic-bezier(0.22, 1, 0.36, 1)')
  if (!(await waitMs(glideMs, token))) return false
  runningDir.value = null
  avatarRef.value?.triggerSettle('left', 380)
  return waitMs(280, token)
}

async function glideBackHome(token: number): Promise<boolean> {
  autoMood.value = 'idle'
  gazeHint.value = 'right'
  if (!(await waitMs(200, token))) return false
  gazeHint.value = null
  const backMs = Math.max(880, Math.min(1220, Math.round(Math.abs(stageX.value - 18) * 5.0 + 540)))
  moveStage(18, 4, -10, backMs, 'peek-corner', 'right', 'cubic-bezier(0.32, 0.08, 0.24, 1)')
  if (!(await waitMs(backMs, token))) return false
  runningDir.value = null
  avatarRef.value?.triggerSettle('right', 380)
  return true
}

function popOutForInteraction() {
  const targetX = stagePose.value === 'peek-bottom' ? stageX.value : -12
  const clampedX = Math.max(-152, Math.min(-12, targetX))
  autoMood.value = 'happy'
  moveStage(clampedX, -4, 0, 420, 'greeting', null, 'cubic-bezier(0.22, 1, 0.36, 1)')
}

function scheduleNextRoam(delayOverride?: number) {
  if (roamTimer !== null) {
    window.clearTimeout(roamTimer)
    roamTimer = null
  }
  if (reducedMotion.value || assistant.visible || assistant.entry !== 'launcher' || hovered.value) {
    return
  }
  const delay = delayOverride ?? 12000 + Math.random() * 8000
  roamTimer = window.setTimeout(() => {
    roamTimer = null
    if (document.visibilityState !== 'visible') {
      scheduleNextRoam(8000)
      return
    }
    void runResearchScene()
  }, delay)
}

async function runResearchScene() {
  if (reducedMotion.value || assistant.visible || assistant.entry !== 'launcher' || hovered.value) {
    return
  }
  const token = ++roamToken
  const sequence: Array<'lab' | 'field' | 'study' | 'analyze' | 'scan'> = ['lab', 'study', 'analyze', 'field', 'scan']
  const pick = sequence[sceneIndex % sequence.length]
  sceneIndex += 1

  if (pick === 'lab') {
    const destX = -(74 + Math.round(Math.random() * 52))
    if (!(await glideToDest(destX, -2, token))) return
    autoMood.value = 'lab'
    if (!(await waitMs(3600, token))) return
    avatarRef.value?.triggerSuccessSpark(1600)
    if (!(await waitMs(1800, token))) return
    if (!(await glideBackHome(token))) return
  } else if (pick === 'field') {
    const destX = -(88 + Math.round(Math.random() * 56))
    if (!(await glideToDest(destX, -2, token))) return
    autoMood.value = 'field'
    if (!(await waitMs(3800, token))) return
    avatarRef.value?.triggerSuccessSpark(1550)
    if (!(await waitMs(1600, token))) return
    if (!(await glideBackHome(token))) return
  } else if (pick === 'study') {
    const stayInCorner = Math.random() < 0.65
    if (stayInCorner) {
      gazeHint.value = 'left'
      moveStage(10, 0, -8, 420, 'peek-corner', null)
      if (!(await waitMs(380, token))) return
      gazeHint.value = null
      autoMood.value = 'study'
      if (!(await waitMs(5600, token))) return
      autoMood.value = 'idle'
      moveStage(18, 4, -10, 560, 'peek-corner', null)
      if (!(await waitMs(560, token))) return
    } else {
      const destX = -(42 + Math.round(Math.random() * 52))
      if (!(await glideToDest(destX, 14, token))) return
      autoMood.value = 'study'
      if (!(await waitMs(5200, token))) return
      if (!(await glideBackHome(token))) return
    }
  } else if (pick === 'analyze') {
    const destX = -(82 + Math.round(Math.random() * 50))
    if (!(await glideToDest(destX, -2, token))) return
    autoMood.value = 'analyze'
    if (!(await waitMs(4200, token))) return
    avatarRef.value?.triggerSuccessSpark(1600)
    if (!(await waitMs(1700, token))) return
    if (!(await glideBackHome(token))) return
  } else {
    const destX = -(52 + Math.round(Math.random() * 64))
    if (!(await glideToDest(destX, -8, token))) return
    autoMood.value = 'scan'
    if (!(await waitMs(4200, token))) return
    autoMood.value = 'thinking'
    if (!(await waitMs(2200, token))) return
    if (!(await glideBackHome(token))) return
  }

  scheduleNextRoam()
}

function handleOpen() {
  stopRoamCycle()
  cancelReturnTimer()
  avatarRef.value?.triggerJump()
  assistant.open()
}

watch(hovered, next => {
  if (next) {
    stopRoamCycle()
    cancelReturnTimer()
    popOutForInteraction()
  } else if (!assistant.visible && assistant.entry === 'launcher') {
    cancelReturnTimer()
    returnTimer = window.setTimeout(() => {
      returnTimer = null
      if (!hovered.value && !assistant.visible && assistant.entry === 'launcher') {
        settleToPeekCorner(780)
        scheduleNextRoam()
      }
    }, 1800)
  }
})

watch(() => assistant.visible, visible => {
  if (visible) {
    stopRoamCycle()
    cancelReturnTimer()
  } else if (assistant.entry === 'launcher' && !hovered.value) {
    settleToPeekCorner(520)
    scheduleNextRoam(9000)
  }
})

function handleReducedMotionChange(event: MediaQueryListEvent) {
  reducedMotion.value = event.matches
  if (reducedMotion.value) {
    stopRoamCycle()
    cancelReturnTimer()
    settleToPeekCorner(200)
  } else if (!assistant.visible && assistant.entry === 'launcher' && !hovered.value) {
    settleToPeekCorner(480)
    scheduleNextRoam(7000)
  }
}

onMounted(() => {
  if (typeof window === 'undefined') return
  mediaQuery = window.matchMedia('(prefers-reduced-motion: reduce)')
  reducedMotion.value = mediaQuery.matches
  mediaQuery.addEventListener('change', handleReducedMotionChange)
  settleToPeekCorner(460)
  scheduleNextRoam(3800)
})

onBeforeUnmount(() => {
  stopRoamCycle()
  cancelReturnTimer()
  mediaQuery?.removeEventListener('change', handleReducedMotionChange)
})
</script>

<style lang="less" scoped>
.assistant-stage {
  position: fixed;
  right: 0;
  bottom: 2px;
  z-index: 1400;
  transform-origin: center bottom;
  transition-property: transform;
  will-change: transform;
}

.assistant-launcher {
  --wails-draggable: no-drag;
  position: relative;
  display: inline-flex;
  align-items: flex-end;
  justify-content: center;
  width: 68px;
  height: 68px;
  padding: 0;
  overflow: visible;
  box-sizing: border-box;
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 0;
  box-shadow: none;
  transition: transform 200ms cubic-bezier(0.34, 1.42, 0.64, 1);

  &::after {
    position: absolute;
    inset: -6px -18px -12px 0;
    content: '';
  }

  &:active:not(:disabled) {
    transform: scale(0.94);
  }

  &:focus-visible {
    outline: 2px solid rgb(43 166 156 / 52%);
    outline-offset: -4px;
    border-radius: 9999px;
  }
}

@media (hover: hover) and (pointer: fine) {
  .assistant-launcher:hover:not(:disabled) {
    transform: scale(1.06);
  }
}

@media (prefers-reduced-motion: reduce) {
  .assistant-stage,
  .assistant-launcher {
    transition: none;
  }
}
</style>
