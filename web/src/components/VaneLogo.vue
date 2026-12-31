<script setup lang="ts">
import { computed, useId } from "vue";
import { OC_DEFAULT_ACCENT, OC_PILL_A_PATH, OC_PILL_B_PATH } from "../logoColor";

const props = withDefaults(
  defineProps<{
    size?: number;
    color?: string;
    decorative?: boolean;
  }>(),
  {
    size: 24,
    decorative: true,
  },
);

const uid = useId();
const bgGradId = `oc-bg-${uid}`;
const clipAId = `oc-pill-a-${uid}`;
const clipBId = `oc-pill-b-${uid}`;

const accentStroke = computed(() => props.color || `var(--vane-logo-mark, ${OC_DEFAULT_ACCENT})`);
const radius = computed(() => `${Math.round(props.size * 0.24 * 10) / 10}px`);
</script>

<template>
  <span
    class="xc-vane-logo inline-block flex-none overflow-hidden select-none"
    :style="{ width: `${props.size}px`, height: `${props.size}px`, borderRadius: radius }"
    :aria-hidden="props.decorative ? 'true' : undefined"
    :role="props.decorative ? undefined : 'img'"
    :aria-label="props.decorative ? undefined : 'open-chat'"
  >
    <svg viewBox="6 6 116 116" fill="none" class="block w-full h-full">
      <defs>
        <linearGradient :id="bgGradId" x1="16" y1="12" x2="112" y2="116" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stop-color="#FFFFFF" />
          <stop offset="100%" stop-color="#F6F7FA" />
        </linearGradient>
        <clipPath :id="clipAId">
          <path :d="OC_PILL_A_PATH" />
        </clipPath>
        <clipPath :id="clipBId">
          <path :d="OC_PILL_B_PATH" />
        </clipPath>
      </defs>
      <rect x="6" y="6" width="116" height="116" rx="28" :fill="`url(#${bgGradId})`" stroke="#E4E7EE" stroke-width="1.5" />
      <path class="xc-vane-logo-mark" :d="OC_PILL_A_PATH" :stroke="accentStroke" stroke-width="2.4" :clip-path="`url(#${clipBId})`" opacity="0.88" />
      <path class="xc-vane-logo-mark" :d="OC_PILL_B_PATH" :stroke="accentStroke" stroke-width="2.4" :clip-path="`url(#${clipAId})`" opacity="0.88" />
      <path fill="#14161C" fill-rule="evenodd" clip-rule="evenodd" :d="`${OC_PILL_A_PATH} ${OC_PILL_B_PATH}`" />
    </svg>
  </span>
</template>

<style scoped>
.xc-vane-logo-mark {
  transition: stroke 0.28s var(--ease);
}
</style>
