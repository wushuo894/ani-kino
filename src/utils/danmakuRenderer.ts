import { createWebGLRenderer } from './danmakuWebGL'

export const danmakuRendererOptions = [
  { id: 'auto', label: '自动' },
  { id: 'webgl2', label: 'WebGL 2' },
  { id: 'canvas2d', label: 'Canvas 2D' },
] as const

export type DanmakuRendererMode = typeof danmakuRendererOptions[number]['id']
export type DanmakuBackend = Exclude<DanmakuRendererMode, 'auto'>

// 调度器只负责排版。两种渲染路径和截图共用同一帧的 CSS 像素坐标。
export interface DanmakuSprite {
  sprite: HTMLCanvasElement
  spriteW: number
  spriteH: number
  drawX: number
  drawY: number
}

export interface DanmakuRenderer {
  readonly kind: DanmakuBackend
  readonly canvas: HTMLCanvasElement
  draw(items: readonly DanmakuSprite[], opacity: number, dpr: number): void
  release(sprite: HTMLCanvasElement): void
  dispose(): void
}

// 只在回退或截图时逐条合成，滚动方向保留亚像素位置，避免高刷屏上连续几帧停在同一像素。
function paintSprites(ctx: CanvasRenderingContext2D, items: readonly DanmakuSprite[], opacity: number, dpr: number) {
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  ctx.clearRect(0, 0, ctx.canvas.width / dpr, ctx.canvas.height / dpr)
  ctx.globalAlpha = opacity
  for (const dm of items) {
    ctx.drawImage(dm.sprite, dm.drawX, dm.drawY, dm.spriteW, dm.spriteH)
  }
}

// 截图按屏幕上的最后一帧重绘，不依赖 WebGL 已被合成器清空的后缓冲。
export function captureDanmaku(
  canvas: HTMLCanvasElement, items: readonly DanmakuSprite[], opacity: number, dpr: number,
): string {
  const snapshot = document.createElement('canvas')
  snapshot.width = canvas.width
  snapshot.height = canvas.height
  try {
    const ctx = snapshot.getContext('2d')
    if (!ctx) return ''
    paintSprites(ctx, items, opacity, dpr)
    return snapshot.toDataURL('image/png')
  } finally {
    snapshot.width = snapshot.height = 0
  }
}

// 已获取 WebGL 上下文的画布无法改用 2D，回退时总是创建独立的透明画布。
export function createDanmakuRenderer(
  mode: DanmakuRendererMode, width: number, height: number, capacity: number, onLost: () => void,
): DanmakuRenderer | null {
  if (mode !== 'canvas2d') {
    try {
      // 自动模式跳过性能明显不足的实现，显式选择 WebGL 2 时允许软件实现。
      const gpu = createWebGLRenderer(width, height, capacity, mode === 'auto', onLost)
      if (gpu) return gpu
    } catch (error) {
      console.warn('无法启动 WebGL 2 弹幕，改用 Canvas 2D', error)
    }
  }
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const ctx = canvas.getContext('2d', { alpha: true, desynchronized: true }) || canvas.getContext('2d')
  if (!ctx) return null
  return {
    kind: 'canvas2d',
    canvas,
    // 所有文字已经预绘制到离屏画布。
    draw(items, opacity, dpr) {
      paintSprites(ctx, items, opacity, dpr)
    },
    // 2D 渲染器不单独持有文字缓存。
    release() {},
    // 归还主画布占用的像素缓冲。
    dispose() {
      canvas.width = canvas.height = 0
    },
  }
}
