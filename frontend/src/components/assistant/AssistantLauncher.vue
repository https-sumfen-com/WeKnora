<template>
  <div
    v-if="assistant.entry === 'launcher' && !assistant.visible"
    class="assistant-stage"
    :class="{ 'is-dragging': isDragging }"
    :style="stageStyle"
  >
    <t-tooltip :content="tooltipText" :placement="tooltipPlacement" :disabled="isDragging">
      <button
        type="button"
        class="assistant-launcher"
        :class="{ 'is-dragging': isDragging }"
        data-guide="assistant-entry"
        data-assistant-ignore
        :aria-label="name"
        @mouseenter="hovered = true"
        @mouseleave="hovered = false"
        @focus="hovered = true"
        @blur="hovered = false"
        @pointerdown="handlePointerDown"
        @pointermove="handlePointerMove"
        @pointerup="finishDrag"
        @pointercancel="finishDrag"
        @click="handleOpen"
      >
        <AssistantMascotAvatar
          ref="avatarRef"
          :size="68"
          :mood="avatarMood"
          :running="runningDir"
          :gaze-hint="gazeHint"
          :dragging="isDragging"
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

type LauncherPose = 'peek-corner' | 'peek-bottom' | 'roam' | 'greeting' | 'dragging'

const POS_STORAGE_KEY = 'weknora:assistant-launcher-pos:v1'
const LAUNCHER_SIZE = 68
const SNAP_CORNER_THRESHOLD = 32
const VIEWPORT_PAD = 8
const DRAG_THRESHOLD = 6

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
const hasCustomPos = ref(false)
const anchorRight = ref(0)
const anchorBottom = ref(2)
const isDragging = ref(false)
const viewportW = ref(typeof window !== 'undefined' ? window.innerWidth : 1440)
const viewportH = ref(typeof window !== 'undefined' ? window.innerHeight : 900)

let roamTimer: number | null = null
let returnTimer: number | null = null
let roamToken = 0
let sceneIndex = 0
let mediaQuery: MediaQueryList | null = null
let activePointerId: number | null = null
let dragStartX = 0
let dragStartY = 0
let dragStartRight = 0
let dragStartBottom = 0
let lastPointerX = 0
let dragTilt = 0
let dragDecayRaf: number | null = null
let suppressClick = false
const subTimers = new Set<number>()

const avatarMood = computed<AssistantMascotMood>(() => (hovered.value ? 'happy' : autoMood.value))

const tooltipText = computed(() => name.value)

const tooltipPlacement = computed(() =>
  hasCustomPos.value && anchorRight.value > viewportW.value * 0.55 ? 'right' : 'left',
)

const stageStyle = computed(() => ({
  right: `${anchorRight.value}px`,
  bottom: `${anchorBottom.value}px`,
  transform: `translate3d(${stageX.value}px, ${stageY.value}px, 0) rotate(${stageTilt.value}deg)`,
  transitionProperty: isDragging.value ? 'none' : 'transform, right, bottom',
  transitionDuration: isDragging.value ? '0ms' : `${stageDurationMs.value}ms`,
  transitionTimingFunction: stageCurve.value,
}))

function clampAnchor(right: number, bottom: number) {
  const maxRight = Math.max(0, viewportW.value - LAUNCHER_SIZE - VIEWPORT_PAD)
  const maxBottom = Math.max(VIEWPORT_PAD, viewportH.value - LAUNCHER_SIZE - VIEWPORT_PAD)
  return {
    right: Math.max(0, Math.min(maxRight, Math.round(right))),
    bottom: Math.max(VIEWPORT_PAD, Math.min(maxBottom, Math.round(bottom))),
  }
}

function loadSavedPos() {
  if (typeof window === 'undefined') return
  try {
    const raw = window.localStorage.getItem(POS_STORAGE_KEY)
    if (!raw) return
    const parsed = JSON.parse(raw) as { right?: number; bottom?: number; custom?: boolean }
    if (parsed.custom && typeof parsed.right === 'number' && typeof parsed.bottom === 'number') {
      const clamped = clampAnchor(parsed.right, parsed.bottom)
      hasCustomPos.value = true
      anchorRight.value = clamped.right
      anchorBottom.value = clamped.bottom
    }
  } catch {
    // ignore corrupted storage
  }
}

function saveCustomPos(right: number, bottom: number) {
  try {
    window.localStorage.setItem(POS_STORAGE_KEY, JSON.stringify({ right, bottom, custom: true }))
  } catch {
    // ignore quota errors
  }
}

function clearCustomPos() {
  hasCustomPos.value = false
  anchorRight.value = 0
  anchorBottom.value = 2
  try {
    window.localStorage.removeItem(POS_STORAGE_KEY)
  } catch {
    // ignore storage errors
  }
}

function stopDragDecay() {
  if (dragDecayRaf !== null) {
    window.cancelAnimationFrame(dragDecayRaf)
    dragDecayRaf = null
  }
}

function tickDragDecay() {
  if (!isDragging.value) {
    dragDecayRaf = null
    return
  }
  dragTilt *= 0.84
  if (Math.abs(dragTilt) < 0.15) dragTilt = 0
  avatarRef.value?.setDragTilt(dragTilt)
  dragDecayRaf = dragTilt !== 0 ? window.requestAnimationFrame(tickDragDecay) : null
}

function handleViewportResize() {
  viewportW.value = window.innerWidth
  viewportH.value = window.innerHeight
  if (hasCustomPos.value) {
    const clamped = clampAnchor(anchorRight.value, anchorBottom.value)
    anchorRight.value = clamped.right
    anchorBottom.value = clamped.bottom
  }
}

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
  if (hasCustomPos.value) {
    moveStage(0, 0, 0, durationMs, 'roam', null, 'cubic-bezier(0.22, 1, 0.36, 1)')
    return
  }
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
  autoMood.value = 'happy'
  if (hasCustomPos.value) {
    moveStage(0, -4, 0, 320, 'greeting', null, 'cubic-bezier(0.22, 1, 0.36, 1)')
    return
  }
  const targetX = stagePose.value === 'peek-bottom' ? stageX.value : -12
  const clampedX = Math.max(-152, Math.min(-12, targetX))
  moveStage(clampedX, -4, 0, 420, 'greeting', null, 'cubic-bezier(0.22, 1, 0.36, 1)')
}

function scheduleNextRoam(delayOverride?: number) {
  if (roamTimer !== null) {
    window.clearTimeout(roamTimer)
    roamTimer = null
  }
  if (
    isDragging.value ||
    reducedMotion.value ||
    assistant.visible ||
    assistant.entry !== 'launcher' ||
    hovered.value
  ) {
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
  if (
    isDragging.value ||
    reducedMotion.value ||
    assistant.visible ||
    assistant.entry !== 'launcher' ||
    hovered.value
  ) {
    return
  }
  const token = ++roamToken
  const sequence: Array<'lab' | 'field' | 'study' | 'analyze' | 'scan'> = ['lab', 'study', 'analyze', 'field', 'scan']
  const pick = sequence[sceneIndex % sequence.length]
  sceneIndex += 1

  if (hasCustomPos.value) {
    moveStage(0, -3, 0, 360, 'roam', null, 'cubic-bezier(0.22, 1, 0.36, 1)')
    if (!(await waitMs(300, token))) return
    autoMood.value = pick
    const holdMs = pick === 'study' ? 5000 : 3800
    if (!(await waitMs(holdMs, token))) return
    if (pick === 'lab' || pick === 'field' || pick === 'analyze') {
      avatarRef.value?.triggerSuccessSpark(1550)
      if (!(await waitMs(1600, token))) return
    } else if (pick === 'scan') {
      autoMood.value = 'thinking'
      if (!(await waitMs(2000, token))) return
    }
    autoMood.value = 'idle'
    moveStage(0, 0, 0, 420, 'roam', null, 'cubic-bezier(0.22, 1, 0.36, 1)')
    scheduleNextRoam()
    return
  }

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

function handlePointerDown(event: PointerEvent) {
  if (event.button !== 0) return
  const target = event.currentTarget as HTMLElement | null
  activePointerId = event.pointerId
  dragStartX = event.clientX
  dragStartY = event.clientY
  lastPointerX = event.clientX
  dragStartRight = anchorRight.value - stageX.value
  dragStartBottom = anchorBottom.value - stageY.value
  suppressClick = false
  target?.setPointerCapture?.(event.pointerId)
}

function handlePointerMove(event: PointerEvent) {
  if (activePointerId !== event.pointerId) return
  const dx = event.clientX - dragStartX
  const dy = event.clientY - dragStartY
  if (!isDragging.value) {
    if (Math.hypot(dx, dy) < DRAG_THRESHOLD) return
    isDragging.value = true
    suppressClick = true
    stopRoamCycle()
    cancelReturnTimer()
    autoMood.value = 'idle'
    hasCustomPos.value = true
    moveStage(0, 0, 0, 0, 'dragging', null)
  }
  const next = clampAnchor(dragStartRight - dx, dragStartBottom - dy)
  anchorRight.value = next.right
  anchorBottom.value = next.bottom
  const vx = event.clientX - lastPointerX
  lastPointerX = event.clientX
  dragTilt = Math.max(-18, Math.min(18, dragTilt * 0.45 + vx * 0.72))
  avatarRef.value?.setDragTilt(dragTilt)
  if (dragDecayRaf === null) {
    dragDecayRaf = window.requestAnimationFrame(tickDragDecay)
  }
}

function finishDrag(event: PointerEvent) {
  if (activePointerId !== event.pointerId) return
  const target = event.currentTarget as HTMLElement | null
  if (target?.hasPointerCapture?.(event.pointerId)) {
    target.releasePointerCapture(event.pointerId)
  }
  activePointerId = null
  if (!isDragging.value) return

  stopDragDecay()
  dragTilt = 0
  isDragging.value = false
  avatarRef.value?.triggerDropBounce(420)

  if (anchorRight.value < SNAP_CORNER_THRESHOLD && anchorBottom.value < SNAP_CORNER_THRESHOLD) {
    clearCustomPos()
    settleToPeekCorner(420)
  } else {
    const clamped = clampAnchor(anchorRight.value, anchorBottom.value)
    anchorRight.value = clamped.right
    anchorBottom.value = clamped.bottom
    saveCustomPos(clamped.right, clamped.bottom)
    moveStage(0, 0, 0, 320, 'roam', null, 'cubic-bezier(0.22, 1, 0.36, 1)')
  }
  scheduleNextRoam(6500)
  window.setTimeout(() => {
    suppressClick = false
  }, 0)
}

function handleOpen() {
  if (suppressClick) {
    suppressClick = false
    return
  }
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
  viewportW.value = window.innerWidth
  viewportH.value = window.innerHeight
  loadSavedPos()
  mediaQuery = window.matchMedia('(prefers-reduced-motion: reduce)')
  reducedMotion.value = mediaQuery.matches
  mediaQuery.addEventListener('change', handleReducedMotionChange)
  window.addEventListener('resize', handleViewportResize, { passive: true })
  settleToPeekCorner(460)
  scheduleNextRoam(3800)
})

onBeforeUnmount(() => {
  stopRoamCycle()
  cancelReturnTimer()
  stopDragDecay()
  window.removeEventListener('resize', handleViewportResize)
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

  &.is-dragging {
    z-index: 1450;
  }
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
  cursor: grab;
  touch-action: none;
  background: transparent;
  border: 0;
  border-radius: 0;
  box-shadow: none;
  transition: transform 200ms cubic-bezier(0.34, 1.42, 0.64, 1);

  &.is-dragging {
    cursor: grabbing;
  }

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
