<script setup lang="ts">
// 像素猫脸的外缘，与 favicon.svg 使用相同的坐标。
const logoContour = 'M368 344H656V272H692V236H764V272H800V452H836V632H800V704H764V740H728V776H656V812H368V776H296V740H260V704H224V632H188V452H224V272H260V236H332V272H368Z'
</script>

<template>
  <span class="loading-logo" aria-hidden="true">
    <!-- 浅色轮廓首帧可见，高亮线沿同一路径绘制。 -->
    <svg class="loading-contour" viewBox="0 0 1024 1024">
      <g transform="translate(512 512) scale(0.86) translate(-512 -524)">
        <path class="loading-guide" :d="logoContour" />
        <path class="loading-outline" pathLength="1" :d="logoContour" />
      </g>
    </svg>
    <span class="loading-art loading-cat-art"></span>
  </span>
</template>

<style scoped>
.loading-logo {
  position: relative;
  width: var(--loading-logo-size, 112px);
  height: var(--loading-logo-size, 112px);
  display: block;
}

.loading-contour,
.loading-art {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
}

.loading-contour {
  display: none;
  fill: none;
  stroke: var(--loading-logo-ink, var(--loading-cat-ink, var(--ink-primary)));
  stroke-width: 22;
  stroke-linejoin: round;
}

.loading-guide {
  opacity: 0.3;
}

.loading-outline {
  stroke-dasharray: 1;
}

@media (prefers-reduced-motion: no-preference) {
  /* 描边 700ms，停顿 80ms，填色 160ms，最后停留 2 秒。 */
  .loading-logo {
    --logo-cycle: 2940ms;
  }

  .loading-contour {
    display: block;
    animation: loading-logo-contour var(--logo-cycle) ease-out infinite;
  }

  .loading-outline {
    animation: loading-logo-draw var(--logo-cycle) linear infinite;
  }

  .loading-art {
    animation: loading-logo-color var(--logo-cycle) ease-out infinite;
  }

  :is(.loading-contour, .loading-outline, .loading-art) {
    animation-play-state: var(--loading-logo-play-state, running);
  }
}

@keyframes loading-logo-draw {
  0% {
    stroke-dashoffset: 0.88;
  }

  23.80952%,
  100% {
    stroke-dashoffset: 0;
  }
}

@keyframes loading-logo-contour {
  0%,
  26.53061% {
    opacity: 1;
  }

  31.97279%,
  100% {
    opacity: 0;
  }
}

@keyframes loading-logo-color {
  0%,
  26.53061% {
    opacity: 0;
  }

  31.97279%,
  100% {
    opacity: 1;
  }
}
</style>
