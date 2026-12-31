<script setup lang="ts">
import { OC_DEFAULT_ACCENT, OC_PILL_A_PATH, OC_PILL_B_PATH } from "../logoColor";
</script>

<template>
  <div class="xc-splash" aria-hidden="true">
    <svg class="xc-splash-logo" viewBox="0 0 128 128" fill="none">
      <defs>
        <linearGradient id="ocSplashTile" x1="16" y1="12" x2="112" y2="116" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stop-color="#FFFFFF" />
          <stop offset="100%" stop-color="#F6F7FA" />
        </linearGradient>
        <linearGradient id="ocSplashSheen" x1="0" y1="0" x2="1" y2="0">
          <stop offset="0%" stop-color="#FFFFFF" stop-opacity="0" />
          <stop offset="50%" stop-color="#FFFFFF" stop-opacity="0.6" />
          <stop offset="100%" stop-color="#FFFFFF" stop-opacity="0" />
        </linearGradient>
        <clipPath id="ocSplashTileClip">
          <rect x="6" y="6" width="116" height="116" rx="28" />
        </clipPath>
        <clipPath id="ocSplashPillA">
          <path :d="OC_PILL_A_PATH" />
        </clipPath>
        <clipPath id="ocSplashPillB">
          <path :d="OC_PILL_B_PATH" />
        </clipPath>
      </defs>
      <g class="xc-splash-tile">
        <rect x="6" y="6" width="116" height="116" rx="28" fill="url(#ocSplashTile)" stroke="#E4E7EE" stroke-width="1.5" />
      </g>
      <g class="xc-splash-mark">
        <path
          :d="OC_PILL_A_PATH"
          :stroke="`var(--vane-logo-mark, ${OC_DEFAULT_ACCENT})`"
          stroke-width="2.4"
          clip-path="url(#ocSplashPillB)"
          opacity="0.88"
        />
        <path
          :d="OC_PILL_B_PATH"
          :stroke="`var(--vane-logo-mark, ${OC_DEFAULT_ACCENT})`"
          stroke-width="2.4"
          clip-path="url(#ocSplashPillA)"
          opacity="0.88"
        />
        <path
          fill="#14161C"
          fill-rule="evenodd"
          clip-rule="evenodd"
          :d="`${OC_PILL_A_PATH} ${OC_PILL_B_PATH}`"
        />
      </g>
      <g clip-path="url(#ocSplashTileClip)">
        <rect class="xc-splash-sheen" x="-20" y="0" width="34" height="128" fill="url(#ocSplashSheen)" />
      </g>
    </svg>
  </div>
</template>

<style scoped>
.xc-splash {
  width: 72px;
  height: 72px;
  border-radius: 20px;
}
.xc-splash-logo {
  display: block;
  width: 100%;
  height: 100%;
  overflow: visible;
}
.xc-splash-tile {
  transform-origin: 64px 64px;
  animation: xc-splash-pop 0.5s var(--ease) both;
}
.xc-splash-mark {
  transform-origin: 64px 64px;
  animation: xc-splash-mark-in 0.72s var(--ease) 0.22s both;
}
.xc-splash-sheen {
  transform: translateX(160px) skewX(-18deg);
  animation: xc-splash-sheen 4.6s cubic-bezier(0.45, 0, 0.25, 1) 1.4s infinite;
}
@keyframes xc-splash-pop {
  from { opacity: 0; transform: scale(0.84); }
  to { opacity: 1; transform: none; }
}
@keyframes xc-splash-mark-in {
  from { opacity: 0; transform: scale(0.9) translateY(3px); }
  to { opacity: 1; transform: none; }
}
@keyframes xc-splash-sheen {
  0% { transform: translateX(-40px) skewX(-18deg); }
  34% { transform: translateX(160px) skewX(-18deg); }
  100% { transform: translateX(160px) skewX(-18deg); }
}
</style>
