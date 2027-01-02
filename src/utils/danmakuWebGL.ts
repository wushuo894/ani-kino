import type { DanmakuRenderer } from './danmakuRenderer'

// 每条弹幕传入屏幕矩形和图集矩形，四个顶点由顶点编号生成，整个画面只提交一次绘制。
const vertexShader = `#version 300 es
layout(location = 0) in vec4 screenRect;
layout(location = 1) in vec4 atlasRect;
uniform vec2 viewport;
uniform vec2 atlasSize;
out vec2 uv;
void main() {
  vec2 corner = vec2(gl_VertexID & 1, gl_VertexID >> 1);
  vec2 pos = (screenRect.xy + corner * screenRect.zw) / viewport;
  gl_Position = vec4(pos.x * 2.0 - 1.0, 1.0 - pos.y * 2.0, 0.0, 1.0);
  uv = (atlasRect.xy + corner * atlasRect.zw) / atlasSize;
}`

// Canvas 上传时已预乘 Alpha，透明度同时作用于颜色和 Alpha，避免描边出现黑边。
const fragmentShader = `#version 300 es
precision highp float;
uniform sampler2D atlas;
uniform float opacity;
in vec2 uv;
out vec4 color;
void main() {
  color = texture(atlas, uv) * opacity;
}`

interface Slot {
  x: number
  y: number
  width: number
}

// 同一批弹幕的字号和 DPR 一致，所有位图等高。逐行复用空隙，避免按弹幕总数增长显存。
export class DanmakuAtlas {
  private rows: Slot[][] = []
  private rowHeight = 0
  private width: number
  private height: number

  // 保存图集的物理尺寸，实际纹理由 WebGL 渲染器持有。
  constructor(width: number, height: number) {
    this.width = width
    this.height = height
  }

  // 位图本身带透明描边留白，线性采样不会跨到相邻文字。
  allocate(width: number, height: number): Slot | null {
    if (width <= 0 || height <= 0 || width > this.width || height > this.height) return null
    if (!this.rowHeight) this.rowHeight = height
    if (height !== this.rowHeight) return null
    for (let i = 0; (i + 1) * height <= this.height; i++) {
      const row = this.rows[i] ??= []
      let x = 0
      let index = 0
      for (const used of row) {
        if (x + width <= used.x) break
        x = used.x + used.width
        index++
      }
      if (x + width > this.width) continue
      const slot = { x, y: i * height, width }
      row.splice(index, 0, slot)
      return slot
    }
    return null
  }

  // 弹幕离屏时立即释放，邻接空隙会在下次查找时自然合并。
  release(slot: Slot) {
    const row = this.rows[slot.y / this.rowHeight]
    const index = row?.indexOf(slot) ?? -1
    if (index >= 0) row.splice(index, 1)
  }

  // 全部弹幕离屏或重排时，允许下批位图使用新的行高。
  reset() {
    this.rows = []
    this.rowHeight = 0
  }
}

// 着色器附加后即可标记删除，程序释放时连同编译资源一起回收。
function attachShader(gl: WebGL2RenderingContext, program: WebGLProgram, type: number, source: string) {
  const shader = gl.createShader(type)
  if (!shader) throw new Error('无法创建弹幕着色器')
  gl.shaderSource(shader, source)
  gl.compileShader(shader)
  gl.attachShader(program, shader)
  gl.deleteShader(shader)
}

// 独立 WebGL 画布不与播放器共用上下文。创建、上传或绘制失败时由组件接管当前帧。
export function createWebGLRenderer(
  width: number, height: number, capacity: number, auto: boolean, onLost: () => void,
): DanmakuRenderer | null {
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const gl = canvas.getContext('webgl2', {
    alpha: true, premultipliedAlpha: true, depth: false, stencil: false, antialias: false,
    preserveDrawingBuffer: false, failIfMajorPerformanceCaveat: auto,
  })
  if (!gl) return null

  const program = gl.createProgram()
  const texture = gl.createTexture()
  const buffer = gl.createBuffer()
  const slots = new Map<HTMLCanvasElement, Slot>()
  // 用户切换渲染器或离开播放页时也释放上下文，避免多次切换触及浏览器的数量上限。
  const dispose = () => {
    canvas.removeEventListener('webglcontextlost', onLost)
    slots.clear()
    gl.deleteBuffer(buffer)
    gl.deleteTexture(texture)
    gl.deleteProgram(program)
    if (!gl.isContextLost()) gl.getExtension('WEBGL_lose_context')?.loseContext()
    canvas.width = canvas.height = 0
  }

  try {
    if (!program || !texture || !buffer) throw new Error('无法分配弹幕绘制资源')
    attachShader(gl, program, gl.VERTEX_SHADER, vertexShader)
    attachShader(gl, program, gl.FRAGMENT_SHADER, fragmentShader)
    gl.linkProgram(program)
    if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
      throw new Error(gl.getProgramInfoLog(program) || '弹幕着色器链接失败')
    }
    gl.useProgram(program)
    const viewport = gl.getUniformLocation(program, 'viewport')
    const alpha = gl.getUniformLocation(program, 'opacity')
    // 普通窗口分配 16 MiB，大屏最多 32 MiB；容量不足时完整回退，保留所有在屏弹幕。
    const maxSize = gl.getParameter(gl.MAX_TEXTURE_SIZE) as number
    const atlasWidth = Math.min(maxSize, width > 2048 ? 4096 : 2048)
    const atlasHeight = Math.min(maxSize, 2048)
    const atlas = new DanmakuAtlas(atlasWidth, atlasHeight)
    gl.uniform2f(gl.getUniformLocation(program, 'atlasSize'), atlasWidth, atlasHeight)
    gl.bindTexture(gl.TEXTURE_2D, texture)
    gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, atlasWidth, atlasHeight)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
    gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, true)
    gl.enable(gl.BLEND)
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)

    // 实例缓冲按最大弹幕量一次分配，后续只更新实际在屏的部分。
    const data = new Float32Array(capacity * 8)
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
    gl.bufferData(gl.ARRAY_BUFFER, data.byteLength, gl.DYNAMIC_DRAW)
    for (let i = 0; i < 2; i++) {
      gl.enableVertexAttribArray(i)
      gl.vertexAttribPointer(i, 4, gl.FLOAT, false, 32, i * 16)
      gl.vertexAttribDivisor(i, 1)
    }
    if (gl.getError() !== gl.NO_ERROR) throw new Error('弹幕纹理或实例缓冲初始化失败')
    canvas.addEventListener('webglcontextlost', onLost)
    return {
      canvas, kind: 'webgl2', dispose,
      // 只在弹幕入屏时上传位图；滚动中重复使用图集坐标。
      draw(items, opacity, dpr) {
        if (gl.isContextLost()) throw new Error('弹幕图形上下文已丢失')
        gl.viewport(0, 0, canvas.width, canvas.height)
        gl.clear(gl.COLOR_BUFFER_BIT)
        if (!items.length) return
        gl.uniform2f(viewport, canvas.width / dpr, canvas.height / dpr)
        gl.uniform1f(alpha, opacity)
        let offset = 0
        for (const dm of items) {
          const image = dm.sprite
          let slot = slots.get(image)
          if (!slot) {
            const free = atlas.allocate(image.width, image.height)
            if (!free) throw new Error('弹幕超过图集容量')
            slot = free
            gl.texSubImage2D(gl.TEXTURE_2D, 0, slot.x, slot.y, gl.RGBA, gl.UNSIGNED_BYTE, image)
            slots.set(image, slot)
          }
          data[offset++] = dm.drawX
          data[offset++] = dm.drawY
          data[offset++] = dm.spriteW
          data[offset++] = dm.spriteH
          data[offset++] = slot.x
          data[offset++] = slot.y
          data[offset++] = image.width
          data[offset++] = image.height
        }
        gl.bufferSubData(gl.ARRAY_BUFFER, 0, data, 0, offset)
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, items.length)
      },
      // 画布会回到对象池并被改写，必须同步使旧纹理失效。
      release(sprite) {
        const slot = slots.get(sprite)
        if (!slot) return
        slots.delete(sprite)
        atlas.release(slot)
        if (!slots.size) atlas.reset()
      },
    }
  } catch (error) {
    dispose()
    throw error
  }
}
