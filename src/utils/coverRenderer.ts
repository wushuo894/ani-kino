import { imageURL } from './imageURL'

// 将「我的媒体」12 款艺术封面样式高清渲染到 16:9 Canvas，用于直接上传替换 Emby / Jellyfin 媒体库封面。

export interface CoverStyleOption {
  id: string
  label: string
}

export const MY_MEDIA_COVER_STYLES: CoverStyleOption[] = [
  { id: 'wall', label: '倾斜海报墙' },
  { id: 'slant', label: '经典斜墙' },
  { id: 'fan', label: '扇形层叠' },
  { id: 'strips', label: '斜切切片' },
  { id: 'coverflow', label: '3D 画廊' },
  { id: 'filmstrip', label: '电影胶片' },
  { id: 'bento', label: '杂志拼贴' },
  { id: 'polaroid', label: '拍立得' },
  { id: 'vinyl', label: '黑胶唱片' },
  { id: 'mosaic', label: '六宫格' },
  { id: 'spotlight', label: '聚光卡叠' },
  { id: 'ticket', label: '影院票根' },
  { id: 'minimal', label: '极简图文' },
]

export interface RenderCoverOptions {
  style: string
  title: string
  subtitle?: string
  count: number
  posters: string[]
  ambient?: string
  showTitle?: boolean
  showCount?: boolean
}

const CANVAS_W = 1280
const CANVAS_H = 720
const FONT_FAMILY =
  '-apple-system, BlinkMacSystemFont, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Segoe UI", sans-serif'

// 内存缓存已解码图片，避免切换样式时重复加载同一批海报
const imageCache = new Map<string, Promise<HTMLImageElement | null>>()

function loadImage(url: string): Promise<HTMLImageElement | null> {
  const clean = imageURL(url)
  if (!clean) return Promise.resolve(null)
  const cached = imageCache.get(clean)
  if (cached) return cached

  const promise = new Promise<HTMLImageElement | null>((resolve) => {
    const img = new Image()
    img.crossOrigin = 'anonymous'
    img.onload = () => resolve(img)
    img.onerror = () => {
      imageCache.delete(clean)
      resolve(null)
    }
    img.src = clean
  })
  if (imageCache.size > 80) {
    const firstKey = imageCache.keys().next().value
    if (firstKey) imageCache.delete(firstKey)
  }
  imageCache.set(clean, promise)
  return promise
}

function roundedRectPath(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  r: number,
) {
  const radius = Math.min(r, w / 2, h / 2)
  ctx.beginPath()
  ctx.moveTo(x + radius, y)
  ctx.arcTo(x + w, y, x + w, y + h, radius)
  ctx.arcTo(x + w, y + h, x, y + h, radius)
  ctx.arcTo(x, y + h, x, y, radius)
  ctx.arcTo(x, y, x + w, y, radius)
  ctx.closePath()
}

// 模拟 object-fit: cover 绘制图片，支持圆角与顶部对齐偏移（posYRatio: 0=顶部, 0.5=居中）
function drawCoverImage(
  ctx: CanvasRenderingContext2D,
  img: HTMLImageElement | null,
  x: number,
  y: number,
  w: number,
  h: number,
  radius = 0,
  posYRatio = 0.2,
  fallbackColor = '#1a2033',
) {
  ctx.save()
  if (radius > 0) {
    roundedRectPath(ctx, x, y, w, h, radius)
    ctx.clip()
  } else {
    ctx.beginPath()
    ctx.rect(x, y, w, h)
    ctx.clip()
  }

  if (img && img.naturalWidth > 0 && img.naturalHeight > 0) {
    const iw = img.naturalWidth
    const ih = img.naturalHeight
    const scale = Math.max(w / iw, h / ih)
    const dw = iw * scale
    const dh = ih * scale
    const dx = x + (w - dw) / 2
    const dy = y + (h - dh) * posYRatio
    ctx.drawImage(img, dx, dy, dw, dh)
  } else {
    ctx.fillStyle = fallbackColor
    ctx.fillRect(x, y, w, h)
  }
  ctx.restore()
}

function drawCardWithShadow(
  ctx: CanvasRenderingContext2D,
  img: HTMLImageElement | null,
  x: number,
  y: number,
  w: number,
  h: number,
  radius: number,
  shadowBlur = 32,
  brightness = 1,
) {
  ctx.save()
  ctx.shadowColor = 'rgba(0, 0, 0, 0.52)'
  ctx.shadowBlur = shadowBlur
  ctx.shadowOffsetY = Math.round(shadowBlur * 0.35)
  roundedRectPath(ctx, x, y, w, h, radius)
  ctx.fillStyle = '#121726'
  ctx.fill()
  ctx.restore()

  drawCoverImage(ctx, img, x, y, w, h, radius, 0.25)

  // 用半透明遮罩替代 ctx.filter brightness，确保 macOS WKWebView 也能稳定压暗后景卡片
  if (brightness < 1) {
    ctx.save()
    roundedRectPath(ctx, x, y, w, h, radius)
    ctx.clip()
    ctx.fillStyle = `rgba(6, 9, 16, ${Math.min(0.85, Math.max(0, 1 - brightness))})`
    ctx.fillRect(x, y, w, h)
    ctx.restore()
  }
}

// 纯像素级离屏降采样 + 分离盒式模糊 + 莫奈提色（不依赖 ctx.filter，兼容 macOS WKWebView）
function drawAmbientBg(ctx: CanvasRenderingContext2D, img: HTMLImageElement | null, w: number, h: number) {
  const baseGrad = ctx.createLinearGradient(0, 0, w, h)
  baseGrad.addColorStop(0, '#1b2238')
  baseGrad.addColorStop(1, '#0d111d')
  ctx.fillStyle = baseGrad
  ctx.fillRect(0, 0, w, h)

  if (!img || img.naturalWidth === 0 || img.naturalHeight === 0) return

  const sw = 64
  const sh = 36
  const off = document.createElement('canvas')
  off.width = sw
  off.height = sh
  const octx = off.getContext('2d')
  if (!octx) return

  octx.imageSmoothingEnabled = true
  octx.imageSmoothingQuality = 'high'
  drawCoverImage(octx, img, 0, 0, sw, sh, 0, 0.5)

  try {
    const imgData = octx.getImageData(0, 0, sw, sh)
    const src = imgData.data
    const tmp = new Uint8ClampedArray(src.length)
    const radius = 4

    // 两趟水平 + 垂直分离盒式模糊，逼近高斯模糊效果
    for (let pass = 0; pass < 2; pass++) {
      // 水平方向
      for (let y = 0; y < sh; y++) {
        for (let x = 0; x < sw; x++) {
          let r = 0
          let g = 0
          let b = 0
          let cnt = 0
          const x0 = Math.max(0, x - radius)
          const x1 = Math.min(sw - 1, x + radius)
          for (let kx = x0; kx <= x1; kx++) {
            const idx = (y * sw + kx) * 4
            r += src[idx]
            g += src[idx + 1]
            b += src[idx + 2]
            cnt++
          }
          const outIdx = (y * sw + x) * 4
          tmp[outIdx] = r / cnt
          tmp[outIdx + 1] = g / cnt
          tmp[outIdx + 2] = b / cnt
          tmp[outIdx + 3] = 255
        }
      }
      // 垂直方向
      for (let x = 0; x < sw; x++) {
        for (let y = 0; y < sh; y++) {
          let r = 0
          let g = 0
          let b = 0
          let cnt = 0
          const y0 = Math.max(0, y - radius)
          const y1 = Math.min(sh - 1, y + radius)
          for (let ky = y0; ky <= y1; ky++) {
            const idx = (ky * sw + x) * 4
            r += tmp[idx]
            g += tmp[idx + 1]
            b += tmp[idx + 2]
            cnt++
          }
          const outIdx = (y * sw + x) * 4
          src[outIdx] = r / cnt
          src[outIdx + 1] = g / cnt
          src[outIdx + 2] = b / cnt
          src[outIdx + 3] = 255
        }
      }
    }

    // 同步提升饱和度（1.42x）并压低亮度（0.72x），营造莫奈氛围底色
    const sat = 1.42
    const bright = 0.72
    for (let i = 0; i < src.length; i += 4) {
      const r = src[i]
      const g = src[i + 1]
      const b = src[i + 2]
      const luma = 0.299 * r + 0.587 * g + 0.114 * b
      src[i] = Math.min(255, Math.max(0, (luma + (r - luma) * sat) * bright))
      src[i + 1] = Math.min(255, Math.max(0, (luma + (g - luma) * sat) * bright))
      src[i + 2] = Math.min(255, Math.max(0, (luma + (b - luma) * sat) * bright))
    }
    octx.putImageData(imgData, 0, 0)
  } catch {
    // 极端跨域兜底：即使无法读像素，降采样 64×36 放大本身也具备柔和模糊效果
  }

  ctx.save()
  ctx.imageSmoothingEnabled = true
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(off, -40, -40, w + 80, h + 80)
  ctx.restore()
}

function drawBottomScrim(ctx: CanvasRenderingContext2D, w: number, h: number, strong = true) {
  const rad = ctx.createRadialGradient(w * 0.18, h * 0.92, 0, w * 0.18, h * 0.92, w * 0.72)
  rad.addColorStop(0, strong ? 'rgba(9, 12, 22, 0.86)' : 'rgba(9, 12, 22, 0.52)')
  rad.addColorStop(0.55, strong ? 'rgba(9, 12, 22, 0.36)' : 'rgba(9, 12, 22, 0.16)')
  rad.addColorStop(1, 'rgba(9, 12, 22, 0.12)')
  ctx.fillStyle = rad
  ctx.fillRect(0, 0, w, h)

  const lin = ctx.createLinearGradient(0, 0, 0, h)
  lin.addColorStop(0, 'rgba(8, 11, 20, 0.06)')
  lin.addColorStop(1, strong ? 'rgba(8, 11, 20, 0.64)' : 'rgba(8, 11, 20, 0.32)')
  ctx.fillStyle = lin
  ctx.fillRect(0, 0, w, h)
}

function drawLeftScrim(ctx: CanvasRenderingContext2D, w: number, h: number) {
  const grad = ctx.createLinearGradient(0, 0, w, h * 0.25)
  grad.addColorStop(0, 'rgba(10, 14, 24, 0.84)')
  grad.addColorStop(0.52, 'rgba(10, 14, 24, 0.44)')
  grad.addColorStop(1, 'rgba(10, 14, 24, 0.18)')
  ctx.fillStyle = grad
  ctx.fillRect(0, 0, w, h)
}

function fitText(ctx: CanvasRenderingContext2D, text: string, maxWidth: number): string {
  if (ctx.measureText(text).width <= maxWidth) return text
  let out = text
  while (out.length > 1 && ctx.measureText(out + '…').width > maxWidth) {
    out = out.slice(0, -1)
  }
  return out + '…'
}

function drawTitleCopy(
  ctx: CanvasRenderingContext2D,
  title: string,
  count: number,
  showTitle: boolean,
  x: number,
  bottomY: number,
  maxWidth: number,
  titleSize = 78,
) {
  if (!showTitle) return
  ctx.save()
  ctx.textBaseline = 'bottom'
  ctx.fillStyle = '#ffffff'
  ctx.shadowColor = 'rgba(0, 0, 0, 0.65)'
  ctx.shadowBlur = 24
  ctx.shadowOffsetY = 6

  const hasCount = count > 0
  const countY = bottomY
  const titleY = hasCount ? bottomY - 48 : bottomY

  ctx.font = `800 ${titleSize}px ${FONT_FAMILY}`
  ctx.fillText(fitText(ctx, title || '媒体库', maxWidth), x, titleY)

  if (hasCount) {
    ctx.shadowBlur = 14
    ctx.fillStyle = 'rgba(255, 255, 255, 0.84)'
    ctx.font = `500 32px ${FONT_FAMILY}`
    ctx.fillText(`${count} 部作品`, x, countY)
  }
  ctx.restore()
}

export function inferCoverSubtitle(title: string): string {
  const t = (title || '').toLowerCase()
  if (t.includes('动画电影') || t.includes('剧场')) return 'ANIMATION'
  if (t.includes('电影') || t.includes('movie') || t.includes('film')) return 'MOVIE'
  if (t.includes('番') || t.includes('动漫') || t.includes('动画') || t.includes('anime')) return 'ANIME'
  if (t.includes('纪录') || t.includes('doc')) return 'DOCUMENTARY'
  if (t.includes('综艺') || t.includes('show')) return 'VARIETY'
  if (t.includes('剧') || t.includes('tv') || t.includes('series')) return 'SERIES'
  return 'LIBRARY'
}

function pickPaletteForMinimal(title: string): { c1: string; c2: string; sub: string } {
  const t = (title || '').toLowerCase()
  if (t.includes('电影') || t.includes('movie') || t.includes('ova') || t.includes('剧场')) {
    return { c1: '#ea580c', c2: '#db2777', sub: 'MOVIES' }
  }
  if (t.includes('番') || t.includes('动') || t.includes('anime')) {
    return { c1: '#5b4ef0', c2: '#9333ea', sub: 'ANIME' }
  }
  if (t.includes('剧') || t.includes('tv') || t.includes('series')) {
    return { c1: '#2563eb', c2: '#0891b2', sub: 'SERIES' }
  }
  return { c1: '#0d9488', c2: '#2563eb', sub: 'LIBRARY' }
}

/**
 * 将指定样式的媒体库封面绘制到目标 Canvas（固定高清 1280×720）。
 */
export async function renderLibraryCoverToCanvas(
  canvas: HTMLCanvasElement,
  options: RenderCoverOptions,
): Promise<void> {
  canvas.width = CANVAS_W
  canvas.height = CANVAS_H
  const ctx = canvas.getContext('2d')
  if (!ctx) return

  const showTitle = options.showTitle !== false
  const showCount = options.showCount !== false
  const displayCount = showCount ? Math.max(0, options.count || 0) : 0
  const style = options.style || 'wall'
  const w = CANVAS_W
  const h = CANVAS_H

  // 补齐 9 张海报 URL（不足时循环复用，满足 3×3 经典斜墙等高密度排布）
  const rawPosters = (options.posters || []).filter(Boolean)
  const posterUrls: string[] = []
  for (let i = 0; i < 9; i++) {
    posterUrls.push(rawPosters.length > 0 ? rawPosters[i % rawPosters.length] : '')
  }
  const ambientUrl = options.ambient || posterUrls[0] || ''

  const [imgs, ambientImg] = await Promise.all([
    Promise.all(posterUrls.map((u) => loadImage(u))),
    loadImage(ambientUrl),
  ])

  ctx.clearRect(0, 0, w, h)

  switch (style) {
    case 'wall': {
      ctx.fillStyle = '#0d111d'
      ctx.fillRect(0, 0, w, h)

      ctx.save()
      ctx.translate(w / 2, h / 2)
      ctx.rotate((-14 * Math.PI) / 180)
      ctx.scale(1.06, 1.06)
      ctx.filter = 'saturate(1.12) brightness(0.86)'

      const colW = 420
      const cardH = 620
      const gap = 28
      const totalW = colW * 3 + gap * 2
      const startX = -totalW / 2
      const colOffsets = [-46, 54, -92]
      const colIndices = [
        [0, 3],
        [1, 4],
        [2, 5],
      ]

      for (let c = 0; c < 3; c++) {
        const cx = startX + c * (colW + gap)
        const baseY = -cardH + colOffsets[c]
        drawCardWithShadow(ctx, imgs[colIndices[c][0]], cx, baseY, colW, cardH, 22, 24)
        drawCardWithShadow(ctx, imgs[colIndices[c][1]], cx, baseY + cardH + gap, colW, cardH, 22, 24)
      }
      ctx.restore()

      drawBottomScrim(ctx, w, h, showTitle)
      drawTitleCopy(ctx, options.title, displayCount, showTitle, 64, h - 54, w - 128, 84)
      break
    }

    case 'slant': {
      // 经典 Emby / MoviePilot 风格：柔和银灰渐变底 + 左侧留白标题与薄荷色竖条英文副标 + 右侧顺时针 16° 通透 3×3 海报墙
      const bgGrad = ctx.createLinearGradient(0, 0, w, h * 0.6)
      bgGrad.addColorStop(0, '#787b80')
      bgGrad.addColorStop(0.42, '#9fa2a7')
      bgGrad.addColorStop(1, '#84888e')
      ctx.fillStyle = bgGrad
      ctx.fillRect(0, 0, w, h)

      // 极轻的右上到左下漫反射高光，增加柔和高级感
      const sheen = ctx.createRadialGradient(w * 0.32, h * 0.28, 0, w * 0.32, h * 0.28, w * 0.65)
      sheen.addColorStop(0, 'rgba(255, 255, 255, 0.14)')
      sheen.addColorStop(1, 'rgba(255, 255, 255, 0)')
      ctx.fillStyle = sheen
      ctx.fillRect(0, 0, w, h)

      // 右侧顺时针倾斜 16° 的 3×3 清晰海报网格
      ctx.save()
      ctx.translate(w * 0.74, h * 0.5)
      ctx.rotate((16 * Math.PI) / 180)

      const colW = 248
      const cardH = 362
      const gap = 26
      const totalW = colW * 3 + gap * 2
      const startX = -totalW / 2
      const colOffsets = [-12, 34, -44]

      for (let col = 0; col < 3; col++) {
        const cx = startX + col * (colW + gap)
        const baseY = -cardH * 1.5 - gap + colOffsets[col]
        for (let row = 0; row < 3; row++) {
          const idx = (col * 3 + row) % imgs.length
          const cy = baseY + row * (cardH + gap)
          drawCardWithShadow(ctx, imgs[idx], cx, cy, colW, cardH, 24, 28, 1.0)
        }
      }
      ctx.restore()

      // 左侧垂直居中标题 + 薄荷青色竖条 + 宽字距大写英文副标
      if (showTitle) {
        const leftX = 76
        const titleY = h * 0.49
        ctx.save()
        ctx.textBaseline = 'middle'
        ctx.fillStyle = '#ffffff'
        ctx.shadowColor = 'rgba(0, 0, 0, 0.16)'
        ctx.shadowBlur = 14
        ctx.shadowOffsetY = 3
        ctx.font = `800 84px ${FONT_FAMILY}`
        ctx.fillText(fitText(ctx, options.title || '电影', 430), leftX, titleY)

        // 薄荷色竖条 + 宽字距英文副标（自定义为空字符串时隐藏副标行）
        const rawSub = options.subtitle !== undefined ? options.subtitle.trim() : inferCoverSubtitle(options.title)
        const subY = titleY + 78
        if (rawSub) {
          ctx.shadowColor = 'transparent'
          roundedRectPath(ctx, leftX + 2, subY - 16, 12, 32, 3)
          ctx.fillStyle = '#a3d5ce'
          ctx.fill()

          const subText = rawSub.toUpperCase().split('').join(' ')
          ctx.fillStyle = 'rgba(255, 255, 255, 0.78)'
          ctx.font = `300 28px ${FONT_FAMILY}`
          ctx.fillText(subText, leftX + 28, subY + 1)
        }

        if (displayCount > 0) {
          ctx.shadowColor = 'transparent'
          ctx.fillStyle = 'rgba(255, 255, 255, 0.64)'
          ctx.font = `500 24px ${FONT_FAMILY}`
          ctx.fillText(`${displayCount} 部作品`, leftX + 2, rawSub ? subY + 52 : subY)
        }
        ctx.restore()
      }
      break
    }

    case 'fan': {
      drawAmbientBg(ctx, ambientImg, w, h)
      drawLeftScrim(ctx, w, h)

      // 右侧 3 张斜向扇形层叠
      const cards = [
        { img: imgs[2], cx: w - 125, cy: h * 0.56, angle: 13, scale: 0.88, bright: 0.8 },
        { img: imgs[1], cx: w - 265, cy: h * 0.51, angle: 3, scale: 0.95, bright: 0.92 },
        { img: imgs[0], cx: w - 415, cy: h * 0.53, angle: -7, scale: 1.0, bright: 1.0 },
      ]
      for (const c of cards) {
        const cw = 320 * c.scale
        const ch = 480 * c.scale
        ctx.save()
        ctx.translate(c.cx, c.cy)
        ctx.rotate((c.angle * Math.PI) / 180)
        drawCardWithShadow(ctx, c.img, -cw / 2, -ch / 2, cw, ch, 26, 36, c.bright)
        ctx.restore()
      }

      drawTitleCopy(ctx, options.title, displayCount, showTitle, 68, h - 68, 540, 82)
      break
    }

    case 'strips': {
      ctx.fillStyle = '#0b0f1a'
      ctx.fillRect(0, 0, w, h)

      const count = 4
      const skewPx = 128
      const gap = 14
      const stripW = (w + skewPx - gap * (count - 1)) / count

      for (let i = 0; i < count; i++) {
        const xTop = i * (stripW + gap)
        const xBot = xTop - skewPx
        ctx.save()
        ctx.beginPath()
        ctx.moveTo(xTop, 0)
        ctx.lineTo(xTop + stripW, 0)
        ctx.lineTo(xBot + stripW, h)
        ctx.lineTo(xBot, h)
        ctx.closePath()
        ctx.clip()

        ctx.filter = 'saturate(1.1) brightness(0.88)'
        drawCoverImage(ctx, imgs[i], xBot - 16, 0, stripW + skewPx + 32, h, 0, 0.16)
        ctx.restore()
      }

      drawBottomScrim(ctx, w, h, showTitle)
      drawTitleCopy(ctx, options.title, displayCount, showTitle, 64, h - 54, w - 128, 84)
      break
    }

    case 'coverflow': {
      drawAmbientBg(ctx, ambientImg, w, h)

      // 左右两侧微微收窄的立体侧图 + 居中主海报
      const sideW = 290
      const sideH = 440
      const centerW = 365
      const centerH = 540

      // 左卡
      ctx.save()
      ctx.translate(w / 2 - 285, h / 2 + 12)
      ctx.transform(0.86, 0.08, 0, 0.94, 0, 0)
      drawCardWithShadow(ctx, imgs[1], -sideW / 2, -sideH / 2, sideW, sideH, 24, 34, 0.78)
      ctx.restore()

      // 右卡
      ctx.save()
      ctx.translate(w / 2 + 285, h / 2 + 12)
      ctx.transform(0.86, -0.08, 0, 0.94, 0, 0)
      drawCardWithShadow(ctx, imgs[2], -sideW / 2, -sideH / 2, sideW, sideH, 24, 34, 0.78)
      ctx.restore()

      // 中心主卡
      drawCardWithShadow(
        ctx,
        imgs[0],
        (w - centerW) / 2,
        (h - centerH) / 2 - 12,
        centerW,
        centerH,
        28,
        44,
        1.02,
      )

      drawBottomScrim(ctx, w, h, showTitle)
      drawTitleCopy(ctx, options.title, displayCount, showTitle, 64, h - 54, w - 128, 84)
      break
    }

    case 'filmstrip': {
      ctx.fillStyle = '#0a0c12'
      ctx.fillRect(0, 0, w, h)

      // 上下齿孔
      const bandH = 68
      ctx.fillStyle = 'rgba(255, 255, 255, 0.24)'
      for (let x = 26; x < w - 20; x += 92) {
        roundedRectPath(ctx, x, 20, 44, 28, 6)
        ctx.fill()
        roundedRectPath(ctx, x, h - bandH + 20, 44, 28, 6)
        ctx.fill()
      }

      // 3 格胶片帧
      const gap = 22
      const padX = 24
      const frameW = (w - padX * 2 - gap * 2) / 3
      const frameH = h - bandH * 2
      ctx.save()
      ctx.filter = 'saturate(1.06) brightness(0.88)'
      for (let i = 0; i < 3; i++) {
        drawCoverImage(ctx, imgs[i], padX + i * (frameW + gap), bandH, frameW, frameH, 12, 0.18)
      }
      ctx.restore()

      drawBottomScrim(ctx, w, h, showTitle)
      drawTitleCopy(ctx, options.title, displayCount, showTitle, 64, h - 54, w - 128, 84)
      break
    }

    case 'bento': {
      ctx.fillStyle = '#0c101b'
      ctx.fillRect(0, 0, w, h)

      const gap = 16
      const mainW = Math.round((w - gap) * 0.58)
      const sideW = w - gap - mainW
      const subH = (h - gap) / 2

      ctx.save()
      ctx.filter = 'saturate(1.08) brightness(0.9)'
      drawCoverImage(ctx, imgs[0], 0, 0, mainW, h, 0, 0.18)
      drawCoverImage(ctx, imgs[1], mainW + gap, 0, sideW, subH, 0, 0.18)
      drawCoverImage(ctx, imgs[2], mainW + gap, subH + gap, sideW, subH, 0, 0.18)
      ctx.restore()

      drawBottomScrim(ctx, w, h, showTitle)
      drawTitleCopy(ctx, options.title, displayCount, showTitle, 64, h - 54, w - 128, 84)
      break
    }

    case 'polaroid': {
      drawAmbientBg(ctx, ambientImg, w, h)

      const frames = [
        { img: imgs[2], cx: w * 0.25, cy: h * 0.52, angle: -15, scale: 0.9, bright: 0.86 },
        { img: imgs[1], cx: w * 0.77, cy: h * 0.5, angle: 11, scale: 0.95, bright: 0.93 },
        { img: imgs[0], cx: w * 0.5, cy: h * 0.48, angle: -4, scale: 1.0, bright: 1.0 },
      ]
      for (const f of frames) {
        const fw = 340 * f.scale
        const fh = 452 * f.scale
        const pad = 20 * f.scale
        const botPad = 66 * f.scale
        ctx.save()
        ctx.translate(f.cx, f.cy)
        ctx.rotate((f.angle * Math.PI) / 180)

        ctx.shadowColor = 'rgba(0, 0, 0, 0.48)'
        ctx.shadowBlur = 34
        ctx.shadowOffsetY = 14
        roundedRectPath(ctx, -fw / 2, -fh / 2, fw, fh, 12)
        ctx.fillStyle = '#f5f5f7'
        ctx.fill()

        ctx.shadowColor = 'transparent'
        ctx.filter = `brightness(${f.bright})`
        drawCoverImage(ctx, f.img, -fw / 2 + pad, -fh / 2 + pad, fw - pad * 2, fh - pad - botPad, 4, 0.22)
        ctx.restore()
      }

      drawBottomScrim(ctx, w, h, showTitle)
      drawTitleCopy(ctx, options.title, displayCount, showTitle, 64, h - 54, w - 128, 84)
      break
    }

    case 'vinyl': {
      drawAmbientBg(ctx, ambientImg, w, h)
      drawLeftScrim(ctx, w, h)

      // 右侧黑胶唱片 + 方形专辑封套
      const sleeveSize = 440
      const sleeveX = w - 630
      const sleeveY = (h - sleeveSize) / 2
      const discR = 204
      const discCx = sleeveX + sleeveSize + 58
      const discCy = h / 2

      // 黑胶本体
      ctx.save()
      ctx.shadowColor = 'rgba(0, 0, 0, 0.58)'
      ctx.shadowBlur = 36
      ctx.shadowOffsetY = 12
      ctx.beginPath()
      ctx.arc(discCx, discCy, discR, 0, Math.PI * 2)
      ctx.fillStyle = '#141720'
      ctx.fill()
      ctx.restore()

      // 同心音轨细纹
      ctx.save()
      ctx.strokeStyle = 'rgba(255, 255, 255, 0.08)'
      ctx.lineWidth = 2
      for (let r = discR - 14; r > discR * 0.44; r -= 11) {
        ctx.beginPath()
        ctx.arc(discCx, discCy, r, 0, Math.PI * 2)
        ctx.stroke()
      }
      // 碟心封面贴纸
      const labelR = discR * 0.39
      ctx.beginPath()
      ctx.arc(discCx, discCy, labelR, 0, Math.PI * 2)
      ctx.clip()
      drawCoverImage(ctx, imgs[1], discCx - labelR, discCy - labelR, labelR * 2, labelR * 2, 0, 0.3)
      ctx.restore()

      // 中心轴孔
      ctx.beginPath()
      ctx.arc(discCx, discCy, 18, 0, Math.PI * 2)
      ctx.fillStyle = '#0b0e17'
      ctx.fill()

      // 方形封套
      drawCardWithShadow(ctx, imgs[0], sleeveX, sleeveY, sleeveSize, sleeveSize, 22, 42, 1.0)

      drawTitleCopy(ctx, options.title, displayCount, showTitle, 68, h - 68, 520, 82)
      break
    }

    case 'mosaic': {
      ctx.fillStyle = '#0a0d16'
      ctx.fillRect(0, 0, w, h)

      const pad = 16
      const gap = 14
      const cellW = (w - pad * 2 - gap * 2) / 3
      const cellH = (h - pad * 2 - gap) / 2

      ctx.save()
      ctx.filter = 'saturate(1.08) brightness(0.88)'
      for (let row = 0; row < 2; row++) {
        for (let col = 0; col < 3; col++) {
          const idx = row * 3 + col
          const cx = pad + col * (cellW + gap)
          const cy = pad + row * (cellH + gap)
          drawCoverImage(ctx, imgs[idx], cx, cy, cellW, cellH, 16, 0.2)
        }
      }
      ctx.restore()

      drawBottomScrim(ctx, w, h, showTitle)
      drawTitleCopy(ctx, options.title, displayCount, showTitle, 64, h - 54, w - 128, 84)
      break
    }

    case 'spotlight': {
      drawAmbientBg(ctx, ambientImg, w, h)
      drawLeftScrim(ctx, w, h)

      // 右侧柔和聚光晕
      const glow = ctx.createRadialGradient(w * 0.74, h * 0.5, 0, w * 0.74, h * 0.5, w * 0.42)
      glow.addColorStop(0, 'rgba(255, 255, 255, 0.16)')
      glow.addColorStop(1, 'rgba(255, 255, 255, 0)')
      ctx.fillStyle = glow
      ctx.fillRect(0, 0, w, h)

      // 齐平立体卡叠（后 -> 前）
      const deck = [
        { img: imgs[2], scale: 0.8, right: 86, bright: 0.62 },
        { img: imgs[1], scale: 0.9, right: 162, bright: 0.8 },
        { img: imgs[0], scale: 1.0, right: 252, bright: 1.0 },
      ]
      const baseH = 540
      const baseW = 360
      for (const d of deck) {
        const dw = baseW * d.scale
        const dh = baseH * d.scale
        const dx = w - d.right - dw
        const dy = (h - dh) / 2
        drawCardWithShadow(ctx, d.img, dx, dy, dw, dh, 26, 38, d.bright)
      }

      drawTitleCopy(ctx, options.title, displayCount, showTitle, 68, h - 68, 540, 82)
      break
    }

    case 'ticket': {
      ctx.fillStyle = '#111522'
      ctx.fillRect(0, 0, w, h)

      const stubW = Math.round(w * 0.27)
      const mainW = w - stubW

      // 左侧双海报
      ctx.save()
      ctx.beginPath()
      ctx.rect(0, 0, mainW, h)
      ctx.clip()
      ctx.filter = 'saturate(1.1) brightness(0.88)'
      const halfW = (mainW - 10) / 2
      drawCoverImage(ctx, imgs[0], 0, 0, halfW, h, 0, 0.18)
      drawCoverImage(ctx, imgs[1], halfW + 10, 0, halfW, h, 0, 0.18)
      ctx.restore()

      drawBottomScrim(ctx, mainW, h, showTitle)
      if (showTitle) {
        drawTitleCopy(ctx, options.title, 0, true, 58, h - 54, mainW - 100, 80)
      }

      // 右侧副券
      const stubGrad = ctx.createLinearGradient(mainW, 0, w, h)
      stubGrad.addColorStop(0, '#1b2236')
      stubGrad.addColorStop(1, '#111624')
      ctx.fillStyle = stubGrad
      ctx.fillRect(mainW, 0, stubW, h)

      // 虚线撕裂线
      ctx.save()
      ctx.strokeStyle = 'rgba(255, 255, 255, 0.24)'
      ctx.lineWidth = 4
      ctx.setLineDash([14, 14])
      ctx.beginPath()
      ctx.moveTo(mainW, 34)
      ctx.lineTo(mainW, h - 34)
      ctx.stroke()
      ctx.restore()

      // 上下半圆票口缺口
      ctx.fillStyle = '#090c14'
      ctx.beginPath()
      ctx.arc(mainW, 0, 30, 0, Math.PI * 2)
      ctx.fill()
      ctx.beginPath()
      ctx.arc(mainW, h, 30, 0, Math.PI * 2)
      ctx.fill()

      // 副券文案与条形码
      const stubCx = mainW + stubW / 2
      ctx.save()
      ctx.textAlign = 'center'
      ctx.textBaseline = 'middle'
      if (showCount && displayCount > 0) {
        ctx.fillStyle = 'rgba(255, 255, 255, 0.56)'
        ctx.font = `700 26px ${FONT_FAMILY}`
        ctx.fillText('CINEMA', stubCx, h * 0.34)

        ctx.fillStyle = '#ffffff'
        ctx.font = `800 96px ${FONT_FAMILY}`
        ctx.fillText(String(displayCount), stubCx, h * 0.49)

        ctx.fillStyle = 'rgba(255, 255, 255, 0.5)'
        ctx.font = `600 22px ${FONT_FAMILY}`
        ctx.fillText('TITLES', stubCx, h * 0.61)
      } else {
        ctx.fillStyle = 'rgba(255, 255, 255, 0.56)'
        ctx.font = `700 24px ${FONT_FAMILY}`
        ctx.fillText('ADMIT ONE', stubCx, h * 0.36)

        ctx.fillStyle = '#ffffff'
        ctx.font = `800 50px ${FONT_FAMILY}`
        ctx.fillText('CINEMA', stubCx, h * 0.49)

        ctx.fillStyle = 'rgba(255, 255, 255, 0.46)'
        ctx.font = `600 20px ${FONT_FAMILY}`
        ctx.fillText('COLLECTION', stubCx, h * 0.6)
      }

      // 极简装饰条形码
      const bcW = stubW * 0.66
      const bcX = stubCx - bcW / 2
      const bcY = h * 0.7
      ctx.fillStyle = 'rgba(255, 255, 255, 0.36)'
      const pattern = [6, 4, 10, 4, 4, 8, 6, 4, 12, 6, 4, 6, 8, 4, 6, 10, 4, 6]
      let cursor = bcX
      let drawBar = true
      for (const step of pattern) {
        if (cursor + step > bcX + bcW) break
        if (drawBar) ctx.fillRect(cursor, bcY, step, 38)
        cursor += step
        drawBar = !drawBar
      }
      ctx.restore()
      break
    }

    case 'minimal':
    default: {
      const pal = pickPaletteForMinimal(options.title)
      const grad = ctx.createLinearGradient(0, 0, w, h)
      grad.addColorStop(0, pal.c1)
      grad.addColorStop(1, pal.c2)
      ctx.fillStyle = grad
      ctx.fillRect(0, 0, w, h)

      // 右上角柔光装饰圆
      const orb = ctx.createRadialGradient(w - 140, 120, 0, w - 140, 120, 440)
      orb.addColorStop(0, 'rgba(255, 255, 255, 0.28)')
      orb.addColorStop(1, 'rgba(255, 255, 255, 0)')
      ctx.fillStyle = orb
      ctx.fillRect(0, 0, w, h)

      // 装饰几何水印框
      ctx.save()
      ctx.translate(w - 230, 210)
      ctx.rotate((-8 * Math.PI) / 180)
      ctx.strokeStyle = 'rgba(255, 255, 255, 0.22)'
      ctx.lineWidth = 14
      roundedRectPath(ctx, -110, -82, 220, 164, 28)
      ctx.stroke()
      ctx.beginPath()
      ctx.moveTo(-24, -34)
      ctx.lineTo(44, 0)
      ctx.lineTo(-24, 34)
      ctx.closePath()
      ctx.fillStyle = 'rgba(255, 255, 255, 0.22)'
      ctx.fill()
      ctx.restore()

      if (showTitle) {
        const minSub = options.subtitle !== undefined ? options.subtitle.trim().toUpperCase() : pal.sub
        if (minSub) {
          ctx.save()
          ctx.textBaseline = 'bottom'
          ctx.fillStyle = 'rgba(255, 255, 255, 0.72)'
          ctx.font = `700 32px ${FONT_FAMILY}`
          ctx.fillText(minSub, 86, h - 196)
          ctx.restore()
        }

        drawTitleCopy(ctx, options.title, displayCount, true, 86, h - 78, w - 180, 96)
      }
      break
    }
  }
}

/**
 * 将已绘制完成的 Canvas 导出为高质量 JPEG DataURL，体积小且兼容 Emby / Jellyfin。
 */
export function exportCanvasDataURL(canvas: HTMLCanvasElement, quality = 0.92): string {
  return canvas.toDataURL('image/jpeg', quality)
}

