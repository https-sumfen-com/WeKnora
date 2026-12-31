<script setup lang="ts">
import {
  computed,
  onBeforeUnmount,
  onMounted,
  ref,
  shallowRef,
  useId,
  watch,
} from 'vue'
import mascotImg from '@/assets/img/sono-mascot-b.webp'

export type AssistantMascotMood =
  | 'idle'
  | 'thinking'
  | 'jump'
  | 'happy'
  | 'lab'
  | 'field'
  | 'study'
  | 'scan'
  | 'analyze'

const props = withDefaults(
  defineProps<{
    size?: number
    pulse?: boolean
    mood?: AssistantMascotMood
    trackPointer?: boolean
    running?: 'left' | 'right' | null
    gazeHint?: 'left' | 'right' | null
    dragging?: boolean
    lookX?: number
    lookY?: number
    blinkNow?: boolean
  }>(),
  {
    size: 68,
    pulse: false,
    mood: 'idle',
    trackPointer: true,
    running: null,
    gazeHint: null,
    dragging: false,
    lookX: undefined,
    lookY: undefined,
    blinkNow: false,
  },
)

const rootEl = shallowRef<HTMLElement | null>(null)
const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const isBlinking = ref(false)
const localJump = ref(false)
const reducedMotion = ref(false)
const successSpark = ref(false)
const settleDir = ref<'left' | 'right' | null>(null)
const isDropping = ref(false)

const effectiveMood = computed<AssistantMascotMood>(() =>
  localJump.value ? 'jump' : props.mood,
)

const isEyesHappy = computed(
  () =>
    !props.dragging &&
    (effectiveMood.value === 'happy' ||
      effectiveMood.value === 'jump' ||
      (successSpark.value &&
        (effectiveMood.value === 'lab' ||
          effectiveMood.value === 'field' ||
          effectiveMood.value === 'analyze'))),
)

const isEyesClosed = computed(
  () => (props.blinkNow || isBlinking.value) && !isEyesHappy.value,
)

const ids = computed(() => ({
  visorClip: `wk-mb-clip-${uid}`,
  eyeGradL: `wk-mb-eyel-${uid}`,
  eyeGradR: `wk-mb-eyer-${uid}`,
  eyeGlow: `wk-mb-glow-${uid}`,
  bellyGlow: `wk-mb-bglow-${uid}`,
  flaskLiquid: `wk-mb-liq-${uid}`,
  flaskGlass: `wk-mb-gl-${uid}`,
  soilGrad: `wk-mb-soil-${uid}`,
  leafGrad: `wk-mb-leaf-${uid}`,
  scanBeam: `wk-mb-beam-${uid}`,
  bookGrad: `wk-mb-book-${uid}`,
  cardGrad: `wk-mb-card-${uid}`,
}))

let targetGx = 0
let targetGy = 0
let currentGx = 0
let currentGy = 0
let currentLean = 0
let pointerX = 0
let pointerY = 0
let lastPointerAt = 0
let hasPointer = false
let rafId: number | null = null
let animStartAt = 0
let blinkTimer: number | null = null
let blinkResetTimer: number | null = null
let doubleBlinkTimer: number | null = null
let jumpTimer: number | null = null
let sparkTimer: number | null = null
let settleTimer: number | null = null
let dropTimer: number | null = null
let mediaQuery: MediaQueryList | null = null

function applyMotionVars(gx: number, gy: number, lean: number) {
  const el = rootEl.value
  if (!el) return
  el.style.setProperty('--mb-gx', gx.toFixed(3))
  el.style.setProperty('--mb-gy', gy.toFixed(3))
  el.style.setProperty('--mb-lean', `${lean.toFixed(2)}deg`)
}

function stopRaf() {
  if (rafId !== null) {
    window.cancelAnimationFrame(rafId)
    rafId = null
  }
}

function computeStoryGaze(now: number): [number, number] | null {
  const t = (now - animStartAt) / 1000
  if (props.dragging) {
    const tilt = Number.parseFloat(rootEl.value?.style.getPropertyValue('--mb-drag-tilt') || '0')
    const gx = Math.max(-0.85, Math.min(0.85, tilt / 18))
    return [gx, -0.32 + Math.sin(t * 7) * 0.08]
  }
  if (props.gazeHint === 'left') {
    return [-0.82, -0.18]
  }
  if (props.gazeHint === 'right') {
    return [0.76, 0.08]
  }
  if (props.running === 'left') {
    return [-0.74, -0.06 + Math.sin(t * 4.5) * 0.06]
  }
  if (props.running === 'right') {
    return [0.68, 0.14 + Math.sin(t * 4.2) * 0.05]
  }
  if (effectiveMood.value === 'thinking') {
    return [0.42 + Math.sin(t * 1.4) * 0.14, -0.46 + Math.cos(t * 1.1) * 0.1]
  }
  if (effectiveMood.value === 'study') {
    const lineCycle = (t * 0.95) % 2.4
    const scanX =
      lineCycle < 1.8
        ? -0.78 + (lineCycle / 1.8) * 1.05
        : 0.27 - ((lineCycle - 1.8) / 0.6) * 1.05
    const lineY = Math.floor((t * 0.95) / 2.4) % 2 === 0 ? 0.56 : 0.78
    return [scanX, lineY]
  }
  if (effectiveMood.value === 'lab') {
    return [-0.52 + Math.sin(t * 3.1) * 0.22, 0.34 + Math.cos(t * 2.2) * 0.12]
  }
  if (effectiveMood.value === 'field') {
    return [-0.62 + Math.sin(t * 2.1) * 0.16, 0.55 + Math.cos(t * 1.7) * 0.12]
  }
  if (effectiveMood.value === 'scan') {
    return [Math.sin(t * 1.25) * 0.72, -0.58 + Math.cos(t * 1.5) * 0.14]
  }
  if (effectiveMood.value === 'analyze') {
    const sweep = (t * 0.72) % 2
    const progress = sweep <= 1 ? sweep : 2 - sweep
    return [-0.72 + progress * 0.56, 0.36 - progress * 0.42]
  }
  return null
}

function computePointerGaze(): [number, number] {
  if (!props.trackPointer || !hasPointer || reducedMotion.value || !rootEl.value) {
    return [0, 0]
  }
  const rect = rootEl.value.getBoundingClientRect()
  if (rect.width === 0 || rect.height === 0) return [0, 0]
  const cx = rect.left + rect.width * 0.4
  const cy = rect.top + rect.height * 0.36
  const dx = pointerX - cx
  const dy = pointerY - cy
  const dist = Math.hypot(dx, dy)
  if (dist < 1) return [0, 0]
  const strength = Math.tanh(dist / 165)
  return [(dx / dist) * strength, (dy / dist) * strength]
}

function tickFrame(now: number) {
  let activeLoop = false
  if (props.lookX !== undefined || props.lookY !== undefined) {
    targetGx = Math.max(-1, Math.min(1, props.lookX ?? 0))
    targetGy = Math.max(-1, Math.min(1, props.lookY ?? 0))
  } else {
    const pointerRecent = hasPointer && now - lastPointerAt < 1800
    const story = computeStoryGaze(now)
    if (story && !pointerRecent && !reducedMotion.value) {
      ;[targetGx, targetGy] = story
      activeLoop = true
    } else {
      ;[targetGx, targetGy] = computePointerGaze()
    }
  }

  const ease = reducedMotion.value ? 1 : 0.14
  currentGx += (targetGx - currentGx) * ease
  currentGy += (targetGy - currentGy) * ease
  const targetLean = reducedMotion.value ? 0 : currentGx * 3.4
  currentLean += (targetLean - currentLean) * ease

  if (Math.abs(targetGx - currentGx) < 0.004) currentGx = targetGx
  if (Math.abs(targetGy - currentGy) < 0.004) currentGy = targetGy
  if (Math.abs(targetLean - currentLean) < 0.01) currentLean = targetLean

  applyMotionVars(currentGx, currentGy, currentLean)

  if (activeLoop || currentGx !== targetGx || currentGy !== targetGy || currentLean !== targetLean) {
    rafId = window.requestAnimationFrame(tickFrame)
  } else {
    rafId = null
  }
}

function ensureRaf() {
  if (rafId === null) {
    rafId = window.requestAnimationFrame(tickFrame)
  }
}

function onPointerMove(event: PointerEvent) {
  pointerX = event.clientX
  pointerY = event.clientY
  lastPointerAt = performance.now()
  hasPointer = true
  ensureRaf()
}

function onPointerLeaveWindow() {
  hasPointer = false
  ensureRaf()
}

function onWindowScrollOrResize() {
  if (hasPointer) ensureRaf()
}

function clearBlinkTimers() {
  if (blinkTimer !== null) window.clearTimeout(blinkTimer)
  if (blinkResetTimer !== null) window.clearTimeout(blinkResetTimer)
  if (doubleBlinkTimer !== null) window.clearTimeout(doubleBlinkTimer)
  blinkTimer = null
  blinkResetTimer = null
  doubleBlinkTimer = null
}

function runSingleBlink(allowDouble: boolean) {
  if (reducedMotion.value) return
  isBlinking.value = true
  blinkResetTimer = window.setTimeout(() => {
    isBlinking.value = false
    if (allowDouble && Math.random() < 0.22) {
      doubleBlinkTimer = window.setTimeout(() => runSingleBlink(false), 110)
    }
  }, 125)
}

function scheduleNextBlink() {
  clearBlinkTimers()
  if (reducedMotion.value) {
    isBlinking.value = false
    return
  }
  const delay = 2600 + Math.random() * 2600
  blinkTimer = window.setTimeout(() => {
    if (document.visibilityState === 'visible' && !isEyesHappy.value) {
      runSingleBlink(true)
    }
    scheduleNextBlink()
  }, delay)
}

function triggerJump(durationMs = 740) {
  if (reducedMotion.value) return
  if (jumpTimer !== null) window.clearTimeout(jumpTimer)
  localJump.value = false
  void rootEl.value?.offsetWidth
  localJump.value = true
  jumpTimer = window.setTimeout(() => {
    localJump.value = false
    jumpTimer = null
  }, durationMs)
}

function triggerSuccessSpark(durationMs = 1350) {
  if (sparkTimer !== null) window.clearTimeout(sparkTimer)
  successSpark.value = true
  sparkTimer = window.setTimeout(() => {
    successSpark.value = false
    sparkTimer = null
  }, durationMs)
}

function triggerSettle(dir: 'left' | 'right' = 'left', durationMs = 380) {
  if (reducedMotion.value) return
  if (settleTimer !== null) window.clearTimeout(settleTimer)
  settleDir.value = null
  void rootEl.value?.offsetWidth
  settleDir.value = dir
  settleTimer = window.setTimeout(() => {
    settleDir.value = null
    settleTimer = null
  }, durationMs)
}

function setDragTilt(deg: number) {
  const el = rootEl.value
  if (!el) return
  const clamped = reducedMotion.value ? 0 : Math.max(-18, Math.min(18, deg))
  el.style.setProperty('--mb-drag-tilt', `${clamped.toFixed(2)}deg`)
}

function triggerDropBounce(durationMs = 420) {
  setDragTilt(0)
  if (reducedMotion.value) return
  if (dropTimer !== null) window.clearTimeout(dropTimer)
  isDropping.value = false
  void rootEl.value?.offsetWidth
  isDropping.value = true
  dropTimer = window.setTimeout(() => {
    isDropping.value = false
    dropTimer = null
  }, durationMs)
}

defineExpose({ triggerJump, triggerSuccessSpark, triggerSettle, setDragTilt, triggerDropBounce })

function handleReducedMotionChange(event: MediaQueryListEvent) {
  reducedMotion.value = event.matches
  if (reducedMotion.value) {
    clearBlinkTimers()
    isBlinking.value = false
    localJump.value = false
    successSpark.value = false
    settleDir.value = null
    isDropping.value = false
    setDragTilt(0)
  } else {
    scheduleNextBlink()
  }
  ensureRaf()
}

watch(
  [
    () => props.lookX,
    () => props.lookY,
    () => props.trackPointer,
    () => props.running,
    () => props.gazeHint,
    () => props.dragging,
    effectiveMood,
  ],
  () => {
    if (
      effectiveMood.value !== 'lab' &&
      effectiveMood.value !== 'field' &&
      effectiveMood.value !== 'analyze'
    ) {
      successSpark.value = false
    }
    ensureRaf()
  },
)

onMounted(() => {
  if (typeof window === 'undefined') return
  animStartAt = performance.now()
  mediaQuery = window.matchMedia('(prefers-reduced-motion: reduce)')
  reducedMotion.value = mediaQuery.matches
  mediaQuery.addEventListener('change', handleReducedMotionChange)
  window.addEventListener('pointermove', onPointerMove, { passive: true })
  document.addEventListener('pointerleave', onPointerLeaveWindow)
  window.addEventListener('resize', onWindowScrollOrResize, { passive: true })
  window.addEventListener('scroll', onWindowScrollOrResize, { passive: true, capture: true })
  ensureRaf()
  scheduleNextBlink()
})

onBeforeUnmount(() => {
  stopRaf()
  clearBlinkTimers()
  if (jumpTimer !== null) window.clearTimeout(jumpTimer)
  if (sparkTimer !== null) window.clearTimeout(sparkTimer)
  if (settleTimer !== null) window.clearTimeout(settleTimer)
  if (dropTimer !== null) window.clearTimeout(dropTimer)
  mediaQuery?.removeEventListener('change', handleReducedMotionChange)
  window.removeEventListener('pointermove', onPointerMove)
  document.removeEventListener('pointerleave', onPointerLeaveWindow)
  window.removeEventListener('resize', onWindowScrollOrResize)
  window.removeEventListener('scroll', onWindowScrollOrResize, true)
})
</script>

<template>
  <span
    ref="rootEl"
    class="wk-mb"
    :class="[
      `is-${effectiveMood}`,
      {
        'wk-mb--pulse': pulse,
        'is-blinking': isEyesClosed,
        'is-success': successSpark,
        'is-running-left': running === 'left',
        'is-running-right': running === 'right',
        'is-anticipate-left': !running && gazeHint === 'left',
        'is-anticipate-right': !running && gazeHint === 'right',
        'is-settle-left': settleDir === 'left',
        'is-settle-right': settleDir === 'right',
        'is-dragging': dragging,
        'is-dropping': isDropping,
      },
    ]"
    :style="{ width: `${size}px`, height: `${size}px` }"
    aria-hidden="true"
  >
    <span class="wk-mb__shadow" />

    <span
      v-if="(running || dragging) && !reducedMotion"
      class="wk-mb__trail"
      :class="dragging ? 'is-drag' : `is-${running}`"
    >
      <span class="wk-mb__trail-dot wk-mb__trail-dot--1" />
      <span class="wk-mb__trail-dot wk-mb__trail-dot--2" />
      <span class="wk-mb__trail-dot wk-mb__trail-dot--3" />
    </span>

    <span class="wk-mb__character">
      <img class="wk-mb__body-img" :src="mascotImg" alt="" draggable="false" :width="size" :height="size" />

      <svg class="wk-mb__overlay" viewBox="0 0 100 100" fill="none" xmlns="http://www.w3.org/2000/svg">
        <defs>
          <clipPath :id="ids.visorClip">
            <rect x="19" y="21" width="42.5" height="30.5" rx="13" />
          </clipPath>
          <linearGradient :id="ids.eyeGradL" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="#D4FFF9" />
            <stop offset="45%" stop-color="#6BF7EA" />
            <stop offset="100%" stop-color="#3AE2C9" />
          </linearGradient>
          <linearGradient :id="ids.eyeGradR" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="#D8FFF2" />
            <stop offset="45%" stop-color="#67FAD5" />
            <stop offset="100%" stop-color="#3CE0A4" />
          </linearGradient>
          <radialGradient :id="ids.eyeGlow" cx="50%" cy="50%" r="50%">
            <stop offset="0%" stop-color="#5CF7E4" stop-opacity="0.52" />
            <stop offset="100%" stop-color="#5CF7E4" stop-opacity="0" />
          </radialGradient>
          <radialGradient :id="ids.bellyGlow" cx="50%" cy="50%" r="50%">
            <stop offset="0%" stop-color="#6FFFEF" stop-opacity="0.9" />
            <stop offset="55%" stop-color="#48ECCE" stop-opacity="0.34" />
            <stop offset="100%" stop-color="#48ECCE" stop-opacity="0" />
          </radialGradient>
          <linearGradient :id="ids.flaskGlass" x1="0" y1="0" x2="1" y2="1">
            <stop offset="0%" stop-color="#FFFFFF" stop-opacity="0.92" />
            <stop offset="100%" stop-color="#D7F3F2" stop-opacity="0.72" />
          </linearGradient>
          <linearGradient :id="ids.flaskLiquid" x1="0" y1="0" x2="1" y2="1">
            <stop offset="0%" stop-color="#4CC0F4" />
            <stop offset="55%" stop-color="#31B89E" />
            <stop offset="100%" stop-color="#2BA664" />
          </linearGradient>
          <linearGradient :id="ids.soilGrad" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="#8A6B52" />
            <stop offset="100%" stop-color="#5E4533" />
          </linearGradient>
          <linearGradient :id="ids.leafGrad" x1="0" y1="0" x2="1" y2="1">
            <stop offset="0%" stop-color="#7AF0A8" />
            <stop offset="100%" stop-color="#2BA664" />
          </linearGradient>
          <linearGradient :id="ids.scanBeam" x1="0" y1="0" x2="1" y2="1">
            <stop offset="0%" stop-color="#4CC0F4" stop-opacity="0.58" />
            <stop offset="100%" stop-color="#31D8B8" stop-opacity="0" />
          </linearGradient>
          <linearGradient :id="ids.bookGrad" x1="0" y1="0" x2="1" y2="1">
            <stop offset="0%" stop-color="#FFFFFF" />
            <stop offset="100%" stop-color="#E3F5F2" />
          </linearGradient>
          <linearGradient :id="ids.cardGrad" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="#FFFFFF" />
            <stop offset="100%" stop-color="#EEF9F7" />
          </linearGradient>
        </defs>

        <circle class="wk-mb__belly-pulse" cx="38.65" cy="78.42" r="5" :fill="`url(#${ids.bellyGlow})`" />

        <g :clip-path="`url(#${ids.visorClip})`">
          <g class="wk-mb__face">
            <ellipse class="wk-mb__cheek" cx="23.5" cy="43.5" rx="3.8" ry="2" />
            <ellipse class="wk-mb__cheek" cx="53.5" cy="44.2" rx="4.2" ry="2.2" />

            <template v-if="isEyesHappy">
              <path
                d="M22.2 38.4 C24 32.8, 28.4 32.8, 30.8 38.6"
                :stroke="`url(#${ids.eyeGradL})`"
                stroke-width="2.9"
                stroke-linecap="round"
              />
              <path
                d="M46.2 39.2 C48.4 32.8, 53.6 33, 55.8 39.4"
                :stroke="`url(#${ids.eyeGradR})`"
                stroke-width="3.2"
                stroke-linecap="round"
              />
            </template>

            <template v-else>
              <circle cx="26.7" cy="36.3" r="8.2" :fill="`url(#${ids.eyeGlow})`" />
              <circle cx="50.9" cy="37.2" r="9.4" :fill="`url(#${ids.eyeGlow})`" />
              <g class="wk-mb__eye wk-mb__eye--left">
                <rect x="23.6" y="30.9" width="6.2" height="10.8" rx="3.1" :fill="`url(#${ids.eyeGradL})`" />
              </g>
              <g class="wk-mb__eye wk-mb__eye--right">
                <rect x="47.2" y="31.0" width="7.4" height="12.4" rx="3.7" :fill="`url(#${ids.eyeGradR})`" />
              </g>
            </template>

            <path
              v-if="isEyesHappy"
              d="M33.2 42.4 Q38.1 47.4 43.2 42.9"
              stroke="#9CFCEB"
              stroke-width="2.2"
              stroke-linecap="round"
            />
            <circle
              v-else-if="
                dragging ||
                effectiveMood === 'thinking' ||
                effectiveMood === 'lab' ||
                effectiveMood === 'scan'
              "
              cx="38.2"
              cy="43.8"
              r="1.9"
              stroke="#7BF7E4"
              stroke-width="1.9"
              fill="none"
            />
            <path
              v-else
              d="M34.2 42.9 Q38.1 46.2 42.2 43.4"
              stroke="#7EF8E6"
              stroke-width="2"
              stroke-linecap="round"
            />
          </g>

          <path d="M22 21 C26 30, 39 30, 46 21 Z" fill="#FFFFFF" fill-opacity="0.14" />
        </g>

        <g class="wk-mb__think-orbs">
          <g class="wk-mb__think-orb wk-mb__think-orb--1">
            <circle cx="81" cy="17.5" r="2.7" fill="#4CC0F4" />
            <circle cx="80.2" cy="16.7" r="0.9" fill="#FFFFFF" fill-opacity="0.86" />
          </g>
          <g class="wk-mb__think-orb wk-mb__think-orb--2">
            <circle cx="89" cy="10" r="3.9" fill="#31B89E" />
            <circle cx="87.8" cy="8.9" r="1.2" fill="#FFFFFF" fill-opacity="0.86" />
          </g>
          <g class="wk-mb__think-orb wk-mb__think-orb--3">
            <circle cx="97" cy="3.8" r="2.9" fill="#2BA664" />
            <circle cx="96.1" cy="2.9" r="0.95" fill="#FFFFFF" fill-opacity="0.84" />
          </g>
        </g>
      </svg>
    </span>

    <Transition name="wk-prop-pop">
      <svg
        v-if="effectiveMood === 'lab'"
        class="wk-mb__prop wk-mb__prop--lab"
        viewBox="0 0 46 52"
        fill="none"
        xmlns="http://www.w3.org/2000/svg"
      >
        <g class="wk-lab-flask">
          <circle class="wk-lab-bubble wk-lab-bubble--1" cx="21" cy="14" r="2.4" fill="#56E0F5" />
          <circle class="wk-lab-bubble wk-lab-bubble--2" cx="26" cy="8" r="3.2" fill="#3ED4A5" />
          <circle class="wk-lab-bubble wk-lab-bubble--3" cx="19" cy="4" r="2" fill="#7CF5C7" />
          <path
            d="M18 18 L18 28 L8 44 C6.5 46.6 8.3 49 11 49 L35 49 C37.7 49 39.5 46.6 38 44 L28 28 L28 18 Z"
            :fill="`url(#${ids.flaskGlass})`"
            stroke="#59B9BD"
            stroke-width="2"
            stroke-linejoin="round"
          />
          <path
            d="M13 36 C17 34 29 38 33 36 L36.6 43.5 C37.3 45.2 36.2 47 34.4 47 L11.6 47 C9.8 47 8.7 45.2 9.4 43.5 Z"
            :fill="`url(#${ids.flaskLiquid})`"
          />
          <rect x="15.5" y="16" width="15" height="3.6" rx="1.8" fill="#FFFFFF" stroke="#59B9BD" stroke-width="1.6" />
          <path d="M15 34 L12 42" stroke="#FFFFFF" stroke-opacity="0.78" stroke-width="2" stroke-linecap="round" />
        </g>
        <g v-if="successSpark" class="wk-prop-spark">
          <path
            d="M37 8 L38.6 12.2 L42.8 13.8 L38.6 15.4 L37 19.6 L35.4 15.4 L31.2 13.8 L35.4 12.2 Z"
            fill="#34D399"
          />
        </g>
      </svg>
    </Transition>

    <Transition name="wk-prop-pop">
      <svg
        v-if="effectiveMood === 'field'"
        class="wk-mb__prop wk-mb__prop--field"
        viewBox="0 0 64 58"
        fill="none"
        xmlns="http://www.w3.org/2000/svg"
      >
        <polygon class="wk-field-beam" points="60,28 8,40 28,48" :fill="`url(#${ids.scanBeam})`" />
        <ellipse cx="18" cy="48" rx="14" ry="5.5" :fill="`url(#${ids.soilGrad})`" />
        <ellipse cx="18" cy="45.8" rx="11" ry="3.2" fill="#4CC07A" fill-opacity="0.32" />
        <g class="wk-field-sprout">
          <path d="M18 46 C18 39 18 34 18 30" stroke="#2BA664" stroke-width="2.6" stroke-linecap="round" />
          <path d="M18 32 C18 25 10 21 6 24 C7 30 12 34 18 32 Z" :fill="`url(#${ids.leafGrad})`" />
          <path d="M18 30 C19 22 27 18 32 22 C30 28 24 32 18 30 Z" fill="#48C988" />
        </g>
        <rect class="wk-field-ring" x="5" y="40" width="26" height="10" rx="5" stroke="#46D6C7" stroke-width="1.6" />
        <g class="wk-field-chip">
          <rect x="28" y="8" width="22" height="14" rx="4.5" fill="#FFFFFF" stroke="#59C6BF" stroke-width="1.4" />
          <rect x="32" y="15" width="3" height="4" rx="1" fill="#4CC0F4" />
          <rect x="37" y="12" width="3" height="7" rx="1" fill="#31B89E" />
          <rect x="42" y="10.5" width="3" height="8.5" rx="1" fill="#2BA664" />
        </g>
        <g v-if="successSpark" class="wk-prop-spark">
          <circle cx="18" cy="14" r="6" fill="#2BA664" />
          <path
            d="M15 14.2 L17.1 16.3 L21.2 12"
            stroke="#FFFFFF"
            stroke-width="2"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </g>
      </svg>
    </Transition>

    <Transition name="wk-prop-pop">
      <svg
        v-if="effectiveMood === 'study'"
        class="wk-mb__prop wk-mb__prop--study"
        viewBox="0 0 54 44"
        fill="none"
        xmlns="http://www.w3.org/2000/svg"
      >
        <g class="wk-study-book">
          <path
            d="M5 14 C12 11 21 12 27 16 L27 38 C21 34 12 33 5 36 Z"
            :fill="`url(#${ids.bookGrad})`"
            stroke="#4CB6B2"
            stroke-width="1.8"
            stroke-linejoin="round"
          />
          <path
            d="M49 14 C42 11 33 12 27 16 L27 38 C33 34 42 33 49 36 Z"
            :fill="`url(#${ids.bookGrad})`"
            stroke="#36B281"
            stroke-width="1.8"
            stroke-linejoin="round"
          />
          <line x1="10" y1="20" x2="22" y2="21.5" stroke="#4CC0F4" stroke-width="2" stroke-linecap="round" />
          <line x1="10" y1="26" x2="20" y2="27.2" stroke="#8FDCD4" stroke-width="1.8" stroke-linecap="round" />
          <line x1="32" y1="21.5" x2="44" y2="20" stroke="#2BA664" stroke-width="2" stroke-linecap="round" />
          <line x1="32" y1="27.2" x2="42" y2="26" stroke="#8FDCD4" stroke-width="1.8" stroke-linecap="round" />
          <rect
            class="wk-study-cursor"
            x="10"
            y="19"
            width="12"
            height="3"
            rx="1.5"
            fill="#4CC0F4"
            fill-opacity="0.32"
          />
        </g>
        <g class="wk-study-idea">
          <circle cx="13" cy="6" r="3" fill="#4CC0F4" />
          <path d="M24 2 L25 5 L28 6 L25 7 L24 10 L23 7 L20 6 L23 5 Z" fill="#34D399" />
        </g>
      </svg>
    </Transition>

    <Transition name="wk-prop-pop">
      <svg
        v-if="effectiveMood === 'scan'"
        class="wk-mb__prop wk-mb__prop--scan"
        viewBox="0 0 44 36"
        fill="none"
        xmlns="http://www.w3.org/2000/svg"
      >
        <path class="wk-scan-wave wk-scan-wave--1" d="M14 26 A10 10 0 0 1 30 26" stroke="#2BA664" stroke-width="2.4" stroke-linecap="round" />
        <path class="wk-scan-wave wk-scan-wave--2" d="M9 21 A16 16 0 0 1 35 21" stroke="#31B89E" stroke-width="2.2" stroke-linecap="round" />
        <path class="wk-scan-wave wk-scan-wave--3" d="M4 16 A22 22 0 0 1 40 16" stroke="#4CC0F4" stroke-width="2" stroke-linecap="round" />
        <circle cx="22" cy="29" r="2.6" fill="#2BA664" />
      </svg>
    </Transition>

    <Transition name="wk-prop-pop">
      <svg
        v-if="effectiveMood === 'analyze'"
        class="wk-mb__prop wk-mb__prop--analyze"
        viewBox="0 0 56 46"
        fill="none"
        xmlns="http://www.w3.org/2000/svg"
      >
        <g class="wk-analyze-card">
          <rect
            x="3"
            y="6"
            width="44"
            height="35"
            rx="6"
            :fill="`url(#${ids.cardGrad})`"
            stroke="#4CB6B2"
            stroke-width="1.6"
          />
          <circle cx="10.5" cy="12" r="1.4" fill="#4CC0F4" />
          <circle cx="15" cy="12" r="1.4" fill="#31B89E" />
          <line x1="8" y1="16" x2="42" y2="16" stroke="#DDF0EE" stroke-width="1" />
          <line x1="8" y1="25" x2="42" y2="25" stroke="#E8F5F3" stroke-width="1" />
          <line x1="8" y1="34" x2="42" y2="34" stroke="#CFE7E4" stroke-width="1.2" />
          <rect
            class="wk-analyze-cursor"
            x="9"
            y="17"
            width="4.5"
            height="17"
            rx="1.5"
            fill="#4CC0F4"
            fill-opacity="0.16"
          />
          <rect class="wk-analyze-bar wk-analyze-bar--1" x="11" y="25" width="6" height="9" rx="1.8" fill="#4CC0F4" />
          <rect class="wk-analyze-bar wk-analyze-bar--2" x="21" y="20" width="6" height="14" rx="1.8" fill="#31B89E" />
          <rect class="wk-analyze-bar wk-analyze-bar--3" x="31" y="15" width="6" height="19" rx="1.8" fill="#2BA664" />
          <path
            class="wk-analyze-line"
            d="M11 26 L24 21 L34 14.5 L40.5 11.5"
            stroke="#139E8C"
            stroke-width="1.8"
            stroke-linecap="round"
            stroke-linejoin="round"
            stroke-dasharray="42"
          />
          <circle
            class="wk-analyze-dot"
            cx="40.5"
            cy="11.5"
            r="2.4"
            fill="#2BA664"
            stroke="#FFFFFF"
            stroke-width="1.2"
          />
        </g>
        <g v-if="successSpark" class="wk-prop-spark">
          <circle cx="45" cy="10" r="6.2" fill="#2BA664" stroke="#FFFFFF" stroke-width="1.4" />
          <path
            d="M42.3 12.2 L47.2 7.6 M44 7.6 L47.2 7.6 L47.2 10.8"
            stroke="#FFFFFF"
            stroke-width="1.7"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </g>
      </svg>
    </Transition>
  </span>
</template>

<style scoped>
.wk-mb {
  --mb-gx: 0;
  --mb-gy: 0;
  --mb-lean: 0deg;
  position: relative;
  display: inline-flex;
  flex-shrink: 0;
  align-items: flex-end;
  justify-content: center;
  overflow: visible;
  user-select: none;
}

.wk-mb__shadow {
  position: absolute;
  bottom: 0;
  left: 47%;
  width: 50%;
  height: 11%;
  pointer-events: none;
  background: radial-gradient(
    ellipse at center,
    rgb(16 74 68 / 22%) 0%,
    rgb(16 74 68 / 8%) 58%,
    transparent 100%
  );
  border-radius: 9999px;
  transform: translateX(-50%);
  animation: wk-mb-shadow 3.8s cubic-bezier(0.45, 0, 0.55, 1) infinite;
}

.wk-mb__character {
  position: relative;
  display: block;
  width: 100%;
  height: 100%;
  transform-origin: 48% 92%;
  filter: drop-shadow(0 6px 14px rgb(16 74 68 / 18%));
  transition: filter 220ms ease;
  animation: wk-mb-float 3.8s cubic-bezier(0.45, 0, 0.55, 1) infinite;
}

.wk-mb.is-happy .wk-mb__character,
.wk-mb.is-jump .wk-mb__character,
.wk-mb.is-success .wk-mb__character {
  filter: drop-shadow(0 10px 22px rgb(28 134 122 / 26%));
}

.wk-mb__body-img {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: contain;
  pointer-events: none;
}

.wk-mb__overlay {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  overflow: visible;
  pointer-events: none;
}

.wk-mb__face {
  transform: translate(calc(var(--mb-gx) * 3.8px), calc(var(--mb-gy) * 2.8px));
}

.wk-mb__eye {
  transition: transform 85ms cubic-bezier(0.22, 1, 0.36, 1);
}

.wk-mb__eye--left {
  transform-origin: 26.7px 36.3px;
}

.wk-mb__eye--right {
  transform-origin: 50.9px 37.2px;
}

.wk-mb.is-blinking .wk-mb__eye {
  transform: scaleY(0.1);
}

.wk-mb__cheek {
  fill: #ff8fb1;
  fill-opacity: 0;
  transition: fill-opacity 200ms ease;
}

.wk-mb.is-happy .wk-mb__cheek,
.wk-mb.is-jump .wk-mb__cheek,
.wk-mb.is-success .wk-mb__cheek {
  fill-opacity: 0.44;
}

.wk-mb__belly-pulse {
  opacity: 0.45;
  transform-origin: 38.65px 78.42px;
  animation: wk-mb-belly 2.8s ease-in-out infinite;
}

.wk-mb__think-orbs {
  opacity: 0;
  transition: opacity 200ms ease;
}

.wk-mb__prop {
  position: absolute;
  overflow: visible;
  pointer-events: none;
  filter: drop-shadow(0 4px 10px rgb(16 74 68 / 16%));
}

.wk-mb__prop--lab {
  bottom: 6px;
  left: -26px;
  width: 32px;
  height: 36px;
}

.wk-mb__prop--field {
  bottom: 0;
  left: -40px;
  width: 45px;
  height: 40px;
}

.wk-mb__prop--study {
  bottom: 8px;
  left: -26px;
  width: 38px;
  height: 31px;
}

.wk-mb__prop--scan {
  top: -15px;
  left: 5px;
  width: 30px;
  height: 25px;
}

.wk-mb__prop--analyze {
  bottom: 6px;
  left: -48px;
  width: 46px;
  height: 38px;
}

.wk-prop-pop-enter-active {
  transition:
    opacity 260ms cubic-bezier(0.22, 1, 0.36, 1),
    transform 340ms cubic-bezier(0.34, 1.48, 0.64, 1);
}

.wk-prop-pop-leave-active {
  transition:
    opacity 200ms ease-in,
    transform 200ms ease-in;
}

.wk-prop-pop-enter-from,
.wk-prop-pop-leave-to {
  opacity: 0;
  transform: translateY(8px) scale(0.72);
}

.wk-mb.is-thinking .wk-mb__character {
  animation: wk-mb-think 2.4s cubic-bezier(0.45, 0, 0.55, 1) infinite;
}

.wk-mb.is-thinking .wk-mb__belly-pulse,
.wk-mb.is-field .wk-mb__belly-pulse,
.wk-mb.is-scan .wk-mb__belly-pulse,
.wk-mb.is-analyze .wk-mb__belly-pulse,
.wk-mb.is-running-left .wk-mb__belly-pulse,
.wk-mb.is-running-right .wk-mb__belly-pulse,
.wk-mb.is-dragging .wk-mb__belly-pulse {
  opacity: 1;
  animation: wk-mb-belly-fast 1.05s ease-in-out infinite;
}

.wk-mb.is-thinking .wk-mb__think-orbs {
  opacity: 1;
}

.wk-mb.is-thinking .wk-mb__think-orb--1 {
  animation: wk-mb-orb 1.5s ease-in-out infinite;
}

.wk-mb.is-thinking .wk-mb__think-orb--2 {
  animation: wk-mb-orb 1.5s ease-in-out 0.25s infinite;
}

.wk-mb.is-thinking .wk-mb__think-orb--3 {
  animation: wk-mb-orb 1.5s ease-in-out 0.5s infinite;
}

.wk-mb.is-happy .wk-mb__character {
  animation: wk-mb-happy 1.05s cubic-bezier(0.45, 0, 0.55, 1) infinite;
}

.wk-mb.is-lab .wk-mb__character {
  animation: wk-mb-lab-sway 1.45s cubic-bezier(0.45, 0, 0.55, 1) infinite;
}

.wk-mb.is-field .wk-mb__character {
  animation: wk-mb-field-inspect 2.2s cubic-bezier(0.45, 0, 0.55, 1) infinite;
}

.wk-mb.is-study .wk-mb__character {
  animation: wk-mb-study-nod 2.8s cubic-bezier(0.45, 0, 0.55, 1) infinite;
}

.wk-mb.is-scan .wk-mb__character {
  animation: wk-mb-scan-hover 2.6s cubic-bezier(0.45, 0, 0.55, 1) infinite;
}

.wk-mb.is-analyze .wk-mb__character {
  animation: wk-mb-analyze-sway 2.4s cubic-bezier(0.45, 0, 0.55, 1) infinite;
}

.wk-mb__trail {
  position: absolute;
  bottom: 18px;
  left: 0;
  width: 100%;
  height: 24px;
  pointer-events: none;
}

.wk-mb__trail-dot {
  position: absolute;
  border-radius: 9999px;
  opacity: 0;
}

.wk-mb__trail.is-left .wk-mb__trail-dot {
  right: 4px;
  animation: wk-trail-right 720ms ease-out infinite;
}

.wk-mb__trail.is-right .wk-mb__trail-dot {
  left: 4px;
  animation: wk-trail-left 720ms ease-out infinite;
}

.wk-mb__trail-dot--1 {
  top: 4px;
  width: 5px;
  height: 5px;
  background: #4cc0f4;
  animation-delay: 0ms;
}

.wk-mb__trail-dot--2 {
  top: 12px;
  width: 4px;
  height: 4px;
  background: #31b89e;
  animation-delay: 190ms;
}

.wk-mb__trail-dot--3 {
  top: 7px;
  width: 3px;
  height: 3px;
  background: #6bf7ea;
  animation-delay: 390ms;
}

.wk-mb.is-anticipate-left .wk-mb__character {
  animation: wk-mb-anticipate-left 260ms cubic-bezier(0.22, 1, 0.36, 1) forwards;
}

.wk-mb.is-anticipate-right .wk-mb__character {
  animation: wk-mb-anticipate-right 260ms cubic-bezier(0.22, 1, 0.36, 1) forwards;
}

.wk-mb.is-running-left .wk-mb__character {
  animation: wk-mb-glide-left 880ms ease-in-out infinite;
}

.wk-mb.is-running-right .wk-mb__character {
  animation: wk-mb-glide-right 940ms ease-in-out infinite;
}

.wk-mb.is-running-left .wk-mb__shadow {
  animation: wk-mb-glide-shadow-left 880ms ease-in-out infinite;
}

.wk-mb.is-running-right .wk-mb__shadow {
  animation: wk-mb-glide-shadow-right 940ms ease-in-out infinite;
}

.wk-mb.is-settle-left .wk-mb__character {
  animation: wk-mb-settle-left 380ms cubic-bezier(0.22, 1, 0.36, 1) 1;
}

.wk-mb.is-settle-right .wk-mb__character {
  animation: wk-mb-settle-right 380ms cubic-bezier(0.22, 1, 0.36, 1) 1;
}

.wk-mb.is-dragging .wk-mb__character {
  filter: drop-shadow(0 16px 24px rgb(16 74 68 / 28%));
  transform: translateY(-10px) scale(1.06, 0.96) rotate(var(--mb-drag-tilt, 0deg));
  transition: transform 80ms ease-out, filter 160ms ease;
  animation: none;
}

.wk-mb.is-dragging .wk-mb__shadow {
  opacity: 0.24;
  transform: translateX(-50%) scaleX(0.58) translateY(8px);
  transition: transform 160ms ease, opacity 160ms ease;
  animation: none;
}

.wk-mb.is-dragging .wk-mb__eye {
  transform: scaleY(1.12);
}

.wk-mb.is-dragging .wk-mb__cheek {
  fill-opacity: 0.32;
}

.wk-mb__trail.is-drag .wk-mb__trail-dot {
  animation: wk-trail-lift 900ms ease-out infinite;
}

.wk-mb__trail.is-drag .wk-mb__trail-dot--1 {
  left: 8px;
}

.wk-mb__trail.is-drag .wk-mb__trail-dot--2 {
  right: 10px;
}

.wk-mb__trail.is-drag .wk-mb__trail-dot--3 {
  left: 28px;
}

.wk-mb.is-dropping .wk-mb__character {
  animation: wk-mb-drop-bounce 420ms cubic-bezier(0.22, 1, 0.36, 1) 1;
}

.wk-mb.is-dropping .wk-mb__shadow {
  animation: wk-mb-shadow-drop 420ms cubic-bezier(0.22, 1, 0.36, 1) 1;
}

.wk-mb.is-jump .wk-mb__character {
  animation: wk-mb-jump 740ms cubic-bezier(0.28, 0.84, 0.42, 1) 1;
}

.wk-mb.is-jump .wk-mb__shadow {
  animation: wk-mb-shadow-jump 740ms cubic-bezier(0.28, 0.84, 0.42, 1) 1;
}

.wk-lab-flask {
  transform-origin: 23px 46px;
  animation: wk-flask-swirl 1.45s cubic-bezier(0.45, 0, 0.55, 1) infinite;
}

.wk-lab-bubble--1 {
  animation: wk-bubble-rise 1.4s ease-out infinite;
}

.wk-lab-bubble--2 {
  animation: wk-bubble-rise 1.4s ease-out 0.45s infinite;
}

.wk-lab-bubble--3 {
  animation: wk-bubble-rise 1.4s ease-out 0.9s infinite;
}

.wk-field-sprout {
  transform-origin: 18px 46px;
  animation: wk-sprout-breeze 2.4s ease-in-out infinite;
}

.wk-field-beam {
  animation: wk-beam-sweep 1.8s ease-in-out infinite;
}

.wk-field-ring {
  transform-origin: 18px 45px;
  animation: wk-ring-pulse 1.5s ease-out infinite;
}

.wk-field-chip {
  animation: wk-chip-bob 1.8s ease-in-out infinite;
}

.wk-study-book {
  transform-origin: 27px 36px;
  animation: wk-book-float 2.8s ease-in-out infinite;
}

.wk-study-cursor {
  animation: wk-line-read 2.4s ease-in-out infinite;
}

.wk-study-idea {
  transform-origin: 20px 8px;
  animation: wk-idea-twinkle 1.6s ease-in-out infinite;
}

.wk-scan-wave--1 {
  animation: wk-wave-ping 1.8s ease-out infinite;
}

.wk-scan-wave--2 {
  animation: wk-wave-ping 1.8s ease-out 0.3s infinite;
}

.wk-scan-wave--3 {
  animation: wk-wave-ping 1.8s ease-out 0.6s infinite;
}

.wk-analyze-card {
  transform-origin: 25px 38px;
  animation: wk-card-float 2.6s ease-in-out infinite;
}

.wk-analyze-bar {
  transform-box: view-box;
}

.wk-analyze-bar--1 {
  transform-origin: 14px 34px;
  animation: wk-bar-pulse 1.8s ease-in-out infinite;
}

.wk-analyze-bar--2 {
  transform-origin: 24px 34px;
  animation: wk-bar-pulse 1.8s ease-in-out 0.25s infinite;
}

.wk-analyze-bar--3 {
  transform-origin: 34px 34px;
  animation: wk-bar-pulse 1.8s ease-in-out 0.5s infinite;
}

.wk-analyze-line {
  animation: wk-trend-draw 2.8s cubic-bezier(0.45, 0, 0.55, 1) infinite;
}

.wk-analyze-cursor {
  animation: wk-chart-scan 2.8s ease-in-out infinite;
}

.wk-analyze-dot {
  transform-box: view-box;
  transform-origin: 40.5px 11.5px;
  animation: wk-dot-ping 1.4s ease-in-out infinite;
}

.wk-prop-spark {
  transform-origin: center;
  animation: wk-spark-pop 520ms cubic-bezier(0.34, 1.56, 0.64, 1) both;
}

@keyframes wk-mb-float {
  0%,
  100% {
    transform: translateY(0) rotate(var(--mb-lean));
  }
  50% {
    transform: translateY(-4.5px) rotate(calc(var(--mb-lean) + 1.2deg));
  }
}

@keyframes wk-mb-shadow {
  0%,
  100% {
    opacity: 0.94;
    transform: translateX(-50%) scaleX(1);
  }
  50% {
    opacity: 0.56;
    transform: translateX(-50%) scaleX(0.82);
  }
}

@keyframes wk-mb-belly {
  0%,
  100% {
    opacity: 0.35;
    transform: scale(0.9);
  }
  50% {
    opacity: 0.72;
    transform: scale(1.14);
  }
}

@keyframes wk-mb-belly-fast {
  0%,
  100% {
    opacity: 0.55;
    transform: scale(0.9);
  }
  50% {
    opacity: 1;
    transform: scale(1.38);
  }
}

@keyframes wk-mb-think {
  0%,
  100% {
    transform: translateY(-1px) rotate(-4.5deg);
  }
  50% {
    transform: translateY(-4.5px) rotate(3.5deg);
  }
}

@keyframes wk-mb-happy {
  0%,
  100% {
    transform: translateY(0) rotate(-3deg) scale(1.02, 0.98);
  }
  50% {
    transform: translateY(-5.5px) rotate(3deg) scale(0.98, 1.03);
  }
}

@keyframes wk-mb-lab-sway {
  0%,
  100% {
    transform: translateY(-1px) rotate(-5deg) scale(1.02, 0.99);
  }
  50% {
    transform: translateY(-3.5px) rotate(2deg) scale(0.99, 1.02);
  }
}

@keyframes wk-mb-field-inspect {
  0%,
  100% {
    transform: translateY(0) rotate(-6deg);
  }
  50% {
    transform: translateY(-3px) rotate(-2deg);
  }
}

@keyframes wk-mb-study-nod {
  0%,
  100% {
    transform: translateY(0) rotate(-2deg);
  }
  50% {
    transform: translateY(-2.5px) rotate(1.5deg);
  }
}

@keyframes wk-mb-scan-hover {
  0%,
  100% {
    transform: translateY(-2px) rotate(-2deg);
  }
  50% {
    transform: translateY(-9px) rotate(2deg);
  }
}

@keyframes wk-mb-analyze-sway {
  0%,
  100% {
    transform: translateY(0) rotate(-3deg);
  }
  50% {
    transform: translateY(-2.5px) rotate(1deg);
  }
}

@keyframes wk-mb-anticipate-left {
  0% {
    transform: translateY(0) rotate(0deg) scale(1, 1);
  }
  100% {
    transform: translateY(1.5px) rotate(-6deg) scale(1.03, 0.97);
  }
}

@keyframes wk-mb-anticipate-right {
  0% {
    transform: translateY(0) rotate(0deg) scale(1, 1);
  }
  100% {
    transform: translateY(1.5px) rotate(5deg) scale(1.02, 0.98);
  }
}

@keyframes wk-mb-glide-left {
  0%,
  100% {
    transform: translateY(-7px) rotate(-9.5deg);
  }
  50% {
    transform: translateY(-13px) rotate(-6.5deg);
  }
}

@keyframes wk-mb-glide-right {
  0%,
  100% {
    transform: translateY(-5px) rotate(7deg);
  }
  50% {
    transform: translateY(-9px) rotate(10deg);
  }
}

@keyframes wk-mb-glide-shadow-left {
  0%,
  100% {
    opacity: 0.48;
    transform: translateX(-44%) scaleX(0.76);
  }
  50% {
    opacity: 0.34;
    transform: translateX(-42%) scaleX(0.66);
  }
}

@keyframes wk-mb-glide-shadow-right {
  0%,
  100% {
    opacity: 0.56;
    transform: translateX(-56%) scaleX(0.8);
  }
  50% {
    opacity: 0.42;
    transform: translateX(-58%) scaleX(0.72);
  }
}

@keyframes wk-mb-settle-left {
  0% {
    transform: translateY(-6px) rotate(-8deg);
  }
  42% {
    transform: translateY(1.5px) rotate(2.6deg) scale(1.03, 0.97);
  }
  74% {
    transform: translateY(-1px) rotate(-0.9deg) scale(0.99, 1.01);
  }
  100% {
    transform: translateY(0) rotate(0deg) scale(1, 1);
  }
}

@keyframes wk-mb-settle-right {
  0% {
    transform: translateY(-4px) rotate(7deg);
  }
  42% {
    transform: translateY(1px) rotate(-2.2deg) scale(1.02, 0.98);
  }
  74% {
    transform: translateY(-0.5px) rotate(0.8deg);
  }
  100% {
    transform: translateY(0) rotate(0deg) scale(1, 1);
  }
}

@keyframes wk-trail-right {
  0% {
    opacity: 0;
    transform: translate(0, 0) scale(0.7);
  }
  25% {
    opacity: 0.72;
    transform: translate(5px, -1px) scale(1);
  }
  100% {
    opacity: 0;
    transform: translate(22px, 3px) scale(0.35);
  }
}

@keyframes wk-trail-left {
  0% {
    opacity: 0;
    transform: translate(0, 0) scale(0.7);
  }
  25% {
    opacity: 0.64;
    transform: translate(-5px, -1px) scale(1);
  }
  100% {
    opacity: 0;
    transform: translate(-20px, 3px) scale(0.35);
  }
}

@keyframes wk-mb-orb {
  0%,
  100% {
    opacity: 0.36;
    transform: translateY(2px) scale(0.82);
  }
  50% {
    opacity: 1;
    transform: translateY(-3px) scale(1.12);
  }
}

@keyframes wk-mb-jump {
  0% {
    transform: translateY(0) scale(1, 1);
  }
  22% {
    transform: translateY(1px) scale(1.05, 0.95);
  }
  52% {
    transform: translateY(-6px) scale(0.96, 1.04);
  }
  84% {
    transform: translateY(0.8px) scale(1.03, 0.97);
  }
  100% {
    transform: translateY(0) scale(1, 1);
  }
}

@keyframes wk-mb-shadow-jump {
  0%,
  100% {
    opacity: 0.95;
    transform: translateX(-50%) scale(1);
  }
  52% {
    opacity: 0.62;
    transform: translateX(-50%) scale(0.8);
  }
}

@keyframes wk-flask-swirl {
  0%,
  100% {
    transform: rotate(-10deg) translateY(0);
  }
  50% {
    transform: rotate(7deg) translateY(-2px);
  }
}

@keyframes wk-bubble-rise {
  0% {
    opacity: 0;
    transform: translateY(8px) scale(0.6);
  }
  35% {
    opacity: 1;
  }
  100% {
    opacity: 0;
    transform: translateY(-10px) scale(1.12);
  }
}

@keyframes wk-sprout-breeze {
  0%,
  100% {
    transform: rotate(-4deg);
  }
  50% {
    transform: rotate(5deg);
  }
}

@keyframes wk-beam-sweep {
  0%,
  100% {
    opacity: 0.34;
  }
  50% {
    opacity: 0.78;
  }
}

@keyframes wk-ring-pulse {
  0% {
    opacity: 0.85;
    transform: scale(0.65);
  }
  100% {
    opacity: 0;
    transform: scale(1.22);
  }
}

@keyframes wk-chip-bob {
  0%,
  100% {
    transform: translateY(0);
  }
  50% {
    transform: translateY(-3px);
  }
}

@keyframes wk-book-float {
  0%,
  100% {
    transform: translateY(0) rotate(-3deg);
  }
  50% {
    transform: translateY(-2.5px) rotate(1deg);
  }
}

@keyframes wk-line-read {
  0%,
  100% {
    opacity: 0.25;
    transform: translateY(0);
  }
  45% {
    opacity: 0.65;
    transform: translateY(0);
  }
  55% {
    opacity: 0.25;
    transform: translateY(6px);
  }
  90% {
    opacity: 0.65;
    transform: translateY(6px);
  }
}

@keyframes wk-idea-twinkle {
  0%,
  100% {
    opacity: 0.45;
    transform: translateY(1px) scale(0.86);
  }
  50% {
    opacity: 1;
    transform: translateY(-2.5px) scale(1.14);
  }
}

@keyframes wk-wave-ping {
  0% {
    opacity: 0.16;
  }
  45% {
    opacity: 0.96;
  }
  100% {
    opacity: 0.16;
  }
}

@keyframes wk-card-float {
  0%,
  100% {
    transform: translateY(0);
  }
  50% {
    transform: translateY(-2px);
  }
}

@keyframes wk-bar-pulse {
  0%,
  100% {
    transform: scaleY(0.76);
  }
  50% {
    transform: scaleY(1.06);
  }
}

@keyframes wk-trend-draw {
  0% {
    stroke-dashoffset: 42;
    opacity: 0.35;
  }
  45%,
  80% {
    stroke-dashoffset: 0;
    opacity: 1;
  }
  100% {
    stroke-dashoffset: 0;
    opacity: 0.35;
  }
}

@keyframes wk-chart-scan {
  0%,
  100% {
    transform: translateX(0);
    opacity: 0.18;
  }
  50% {
    transform: translateX(27px);
    opacity: 0.34;
  }
}

@keyframes wk-dot-ping {
  0%,
  100% {
    transform: scale(0.9);
    opacity: 0.8;
  }
  50% {
    transform: scale(1.26);
    opacity: 1;
  }
}

@keyframes wk-spark-pop {
  0% {
    opacity: 0;
    transform: scale(0.35) rotate(-18deg);
  }
  100% {
    opacity: 1;
    transform: scale(1) rotate(0deg);
  }
}

@keyframes wk-trail-lift {
  0% {
    opacity: 0;
    transform: translateY(-4px) scale(0.6);
  }
  30% {
    opacity: 0.78;
    transform: translateY(4px) scale(1);
  }
  100% {
    opacity: 0;
    transform: translateY(18px) scale(0.35);
  }
}

@keyframes wk-mb-drop-bounce {
  0% {
    transform: translateY(-10px) scale(0.96, 1.05);
  }
  38% {
    transform: translateY(2px) scale(1.08, 0.92);
  }
  68% {
    transform: translateY(-2.5px) scale(0.98, 1.02);
  }
  100% {
    transform: translateY(0) scale(1, 1);
  }
}

@keyframes wk-mb-shadow-drop {
  0% {
    opacity: 0.28;
    transform: translateX(-50%) scaleX(0.64);
  }
  38% {
    opacity: 1;
    transform: translateX(-50%) scaleX(1.1);
  }
  68% {
    opacity: 0.84;
    transform: translateX(-50%) scaleX(0.94);
  }
  100% {
    opacity: 0.94;
    transform: translateX(-50%) scaleX(1);
  }
}

@media (prefers-reduced-motion: reduce) {
  .wk-mb__character,
  .wk-mb__shadow,
  .wk-mb__belly-pulse,
  .wk-mb__think-orb,
  .wk-lab-flask,
  .wk-lab-bubble,
  .wk-field-sprout,
  .wk-field-beam,
  .wk-field-ring,
  .wk-field-chip,
  .wk-study-book,
  .wk-study-cursor,
  .wk-study-idea,
  .wk-scan-wave,
  .wk-analyze-card,
  .wk-analyze-bar,
  .wk-analyze-line,
  .wk-analyze-cursor,
  .wk-analyze-dot,
  .wk-mb__trail-dot,
  .wk-prop-spark {
    animation: none;
  }

  .wk-mb__face {
    transform: none;
  }
}
</style>
