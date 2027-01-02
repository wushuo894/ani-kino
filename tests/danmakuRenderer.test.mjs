import test from 'node:test'
import assert from 'node:assert/strict'
import { DanmakuAtlas } from '../src/utils/danmakuWebGL.ts'

// 模拟多行弹幕陆续离屏，验证碎片合并和图集满载时的回退信号。
test('图集按行复用空隙，释放相邻位置后可容纳更宽的弹幕', () => {
  const atlas = new DanmakuAtlas(100, 40)
  const left = atlas.allocate(30, 20)
  const middle = atlas.allocate(40, 20)
  const right = atlas.allocate(30, 20)
  assert.deepEqual([left.x, middle.x, right.x], [0, 30, 70])
  const second = atlas.allocate(100, 20)
  assert.equal(second.y, 20)
  assert.equal(atlas.allocate(1, 20), null)
  atlas.release(middle)
  assert.equal(atlas.allocate(41, 20), null)
  atlas.release(left)
  assert.deepEqual(atlas.allocate(70, 20), { x: 0, y: 0, width: 70 })
  assert.equal(atlas.allocate(101, 20), null)
  atlas.reset()
  assert.deepEqual(atlas.allocate(100, 40), { x: 0, y: 0, width: 100 })
})

// 重复发射和释放不同宽度的弹幕，确保不会写入仍在使用的图集区域。
test('长时间滚动时仍在屏幕上的纹理互不覆盖', () => {
  const atlas = new DanmakuAtlas(512, 240)
  const active = []
  for (let i = 0; i < 5000; i++) {
    if (active.length >= 24) atlas.release(active.splice((i * 13) % active.length, 1)[0])
    const slot = atlas.allocate(20 + (i * 53) % 120, 24)
    assert.ok(slot && slot.x + slot.width <= 512 && slot.y + 24 <= 240)
    for (const other of active) {
      assert.ok(slot.y !== other.y || slot.x >= other.x + other.width || other.x >= slot.x + slot.width)
    }
    active.push(slot)
  }
})
